package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
)

// Keep potentially long selections out of URLs. The random handle is usable
// only by the same authenticated Admin session. No files or leases are held
// between requests, and the paths are validated again when streaming starts.
type downloadSelection struct {
	session  string
	paths    []string
	revision string
	expires  time.Time
}

func (a *Admin) registerDownloads(protected *gin.RouterGroup) {
	var mu sync.Mutex
	plans := make(map[string]downloadSelection)
	protected.POST("/download/plan", func(c *gin.Context) {
		if !a.plainMediaAccess(c) {
			return
		}
		var body struct {
			Paths []string `json:"paths"`
		}
		if !decodeAdmin(c, &body) {
			return
		}
		if len(body.Paths) == 0 || len(body.Paths) > a.settings.AdminMaxBatchFiles {
			detail(c, 400, "请选择要下载的文件或目录")
			return
		}
		for _, name := range body.Paths {
			if !media.ValidAdminDeleteFilePath(name) && !media.ValidAdminDeleteDirectoryPath(name) {
				detail(c, 400, "请选择有效的文件或子目录")
				return
			}
		}
		d, err := a.public.media.Download(c.Request.Context(), body.Paths)
		if err != nil {
			mediaAdminError(c, err)
			return
		}
		revision, err := d.SelectionRevision()
		d.Close()
		if err != nil {
			mediaAdminError(c, err)
			return
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			internalError(c, err)
			return
		}
		id := hex.EncodeToString(nonce[:])
		now := time.Now()
		mu.Lock()
		for key, p := range plans {
			if !now.Before(p.expires) {
				delete(plans, key)
			}
		}
		if len(plans) >= 32 {
			mu.Unlock()
			detail(c, 429, "下载任务过多，请稍后重试")
			return
		}
		plans[id] = downloadSelection{session: session(c).Hash, paths: body.Paths, revision: revision, expires: now.Add(2 * time.Minute)}
		mu.Unlock()
		c.JSON(200, gin.H{"plan": id})
	})
	serve := func(c *gin.Context) {
		if !a.plainMediaAccess(c) {
			return
		}
		id := c.Query("plan")
		mu.Lock()
		p, ok := plans[id]
		if !ok || p.session != session(c).Hash || !time.Now().Before(p.expires) {
			mu.Unlock()
			detail(c, 404, "下载任务无效或已过期")
			return
		}
		if c.Request.Method == http.MethodGet {
			delete(plans, id)
		}
		mu.Unlock()
		a.downloadBytes(c, p)
	}
	protected.GET("/download/bytes", serve)
	protected.HEAD("/download/bytes", serve)
}

// ServeContent handles conditional and range requests. Its body copy uses
// io.ReaderFrom, but does not return the copy error to the handler.
type selectionWriter struct {
	gin.ResponseWriter
	download *media.Download
	err      error
}

func (w *selectionWriter) ReadFrom(src io.Reader) (int64, error) {
	if w.Status() != http.StatusOK {
		n, err := io.Copy(w.ResponseWriter, src)
		w.err = err
		return n, err
	}
	w.err = w.download.CopyLocalSelection(w.ResponseWriter, src)
	return int64(max(0, w.Size())), w.err
}

func (a *Admin) downloadBytes(c *gin.Context, selection downloadSelection) {
	ctx := c.Request.Context()
	d, err := a.public.media.Download(ctx, selection.paths)
	if err != nil {
		mediaAdminError(c, err)
		return
	}
	defer d.Close()
	revision, err := d.SelectionRevision()
	if err != nil {
		mediaAdminError(c, err)
		return
	}
	if revision != selection.revision {
		detail(c, 409, "下载内容已更改，请重新选择")
		return
	}
	names := make([]string, 0, len(d.Items))
	for _, item := range d.Items {
		names = append(names, item.Path)
	}
	source, _ := json.Marshal(names)
	if len(source) > 8000 {
		source, _ = json.Marshal(gin.H{"first": names[0], "omitted": len(names) - 1})
	}
	// HEAD and conditional metadata responses never transfer the selection.
	// Record the server's outcome, including short writes and cancelled requests.
	if c.Request.Method == http.MethodGet {
		defer func() {
			status := c.Writer.Status()
			if status == http.StatusNotModified {
				return
			}
			result := "failed"
			if err == nil && ctx.Err() == nil && (status == http.StatusOK || status == http.StatusPartialContent) {
				if size := c.Writer.Header().Get("Content-Length"); size == "" || size == strconv.Itoa(c.Writer.Size()) {
					result = "success"
				}
			}
			audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if e := a.auth.Audit(audit, session(c).Hash, "download", string(source), result, "", len(names), a.info(c)); e != nil {
				slog.Error("download audit write failed", "result", result)
			}
		}()
	}
	filename := "media.zip"
	single := len(d.Items) == 1 && !d.Items[0].Directory
	if single {
		filename = media.DownloadFilename(d.Items[0].Path)
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	if !single {
		c.Header("Content-Type", "application/zip")
		if c.Request.Method == http.MethodHead {
			return
		}
		err = d.ZIP(c.Writer)
	} else if row, remote := d.RemoteSingle(); remote {
		c.Header("Content-Type", "application/octet-stream")
		c.Header("Content-Length", strconv.FormatInt(row.Bytes, 10))
		if c.Request.Method == http.MethodHead {
			return
		}
		err = d.StreamRemoteSingle(c.Writer)
	} else {
		f, info, openErr := d.Open(d.Items[0].Path)
		if openErr == nil {
			defer f.Close()
			c.Header("Content-Type", "application/octet-stream")
			body := &selectionWriter{ResponseWriter: c.Writer, download: d}
			http.ServeContent(body, c.Request, filename, info.ModTime(), f)
			err = body.err
		} else {
			err = openErr
		}
	}
	if err != nil {
		if c.Writer.Written() {
			panic(http.ErrAbortHandler)
		}
		for _, name := range []string{"Content-Disposition", "Content-Length", "Content-Type", "Last-Modified", "Accept-Ranges"} {
			c.Writer.Header().Del(name)
		}
		mediaAdminError(c, err)
	}
}
