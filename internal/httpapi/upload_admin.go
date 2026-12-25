package httpapi

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
)

type uploadReader struct {
	reader     io.ReadCloser
	control    *http.ResponseController
	inactivity time.Duration
}

func (r *uploadReader) Close() error { return r.reader.Close() }

func (r *uploadReader) Read(buffer []byte) (int, error) {
	if err := r.control.SetReadDeadline(time.Now().Add(r.inactivity)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	return r.reader.Read(buffer)
}

func uploadError(c *gin.Context, err error) {
	var size *http.MaxBytesError
	var timeout net.Error
	switch {
	case errors.Is(err, media.ErrUploadSize), errors.As(err, &size):
		detail(c, 413, media.ErrUploadSize.Error())
	case errors.Is(err, os.ErrExist):
		c.JSON(409, gin.H{"code": "upload_name_occupied", "detail": "上传失败，目标位置已存在同名文件"})
	case errors.Is(err, media.ErrSignature), errors.Is(err, media.ErrChecksum):
		detail(c, 400, err.Error())
	case errors.Is(err, media.ErrLayout):
		detail(c, 409, err.Error())
	case errors.Is(err, io.ErrUnexpectedEOF):
		detail(c, 400, "上传未完成")
	case errors.As(err, &timeout) && timeout.Timeout():
		detail(c, 408, "上传超过无活动超时")
	default:
		mediaAdminError(c, err)
	}
}

func limitUploadBody(c *gin.Context, maximum int64, seconds int) func() {
	controller := http.NewResponseController(c.Writer)
	inactivity := time.Duration(min(seconds, 315360000)) * time.Second
	if inactivity <= 0 {
		inactivity = 120 * time.Second
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, &uploadReader{c.Request.Body, controller, inactivity}, maximum)
	return func() { _ = controller.SetReadDeadline(time.Time{}) }
}

// Standalone media and Master-owned lyrics are published on the current
// volume. Master audio and video must use the storage reservation endpoints.
func (a *Admin) uploadItem(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	name, member, digest := c.Query("path"), c.Query("storage_member_id"), c.Query("sha256")
	if !validUploadPath(name) || !uploadDigest.MatchString(digest) || len(c.Request.URL.Query()) != 3 {
		detail(c, 400, "请检查上传路径和校验值")
		return
	}
	identity, err := a.public.media.IdentityState(c.Request.Context())
	if err != nil {
		internalError(c, err)
		return
	}
	lyric := strings.HasPrefix(name, "lyrics/")
	if member == "" || member != identity.ID || (identity.Role != "Standalone" && !(identity.Role == "Master" && lyric)) {
		detail(c, 409, "目标节点不可用，请重新选择")
		return
	}
	maximum := a.settings.AdminMaxUploadBytes
	relative := name
	if lyric {
		maximum = media.MaxLyricUploadBytes
		relative = strings.TrimPrefix(name, "lyrics/")
	}
	if c.Request.ContentLength > maximum {
		uploadError(c, media.ErrUploadSize)
		return
	}
	defer limitUploadBody(c, maximum, a.settings.AdminUploadInactivity)()
	stage, err := a.public.media.Stage(c.Request.Context(), c.Request.Body, maximum)
	if err != nil {
		uploadError(c, err)
		return
	}
	defer stage.Close()
	if stage.Digest != digest {
		uploadError(c, media.ErrChecksum)
		return
	}
	published, err := a.public.media.Publish(c.Request.Context(), stage, path.Base(name), "", relative, lyric,
		a.settings.AdminMaxFilenameLength, a.mutationAudit(c, "upload_item", []string{name}))
	if err != nil {
		uploadError(c, err)
		return
	}
	c.JSON(200, gin.H{"path": published, "sha256": stage.Digest, "size_bytes": stage.Bytes, "site_type": "primary"})
}
