package httpapi

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type catalogAdmissionWriter struct {
	gin.ResponseWriter
	header http.Header
	body   bytes.Buffer
	status int
	size   int
	limit  int
	failed bool
}

func newCatalogAdmissionWriter(w gin.ResponseWriter) *catalogAdmissionWriter {
	return &catalogAdmissionWriter{ResponseWriter: w, header: w.Header().Clone(), status: http.StatusOK, size: -1, limit: maxLocalCatalogResponse}
}

func (w *catalogAdmissionWriter) Header() http.Header { return w.header }
func (w *catalogAdmissionWriter) Status() int         { return w.status }
func (w *catalogAdmissionWriter) Size() int           { return w.size }
func (w *catalogAdmissionWriter) Written() bool       { return w.size >= 0 }

func (w *catalogAdmissionWriter) WriteHeader(code int) {
	if w.Written() {
		return
	}
	if code < 200 || code > 599 {
		w.failed = true
		return
	}
	w.status = code
}

func (w *catalogAdmissionWriter) WriteHeaderNow() {
	if !w.Written() {
		w.size = 0
	}
}

func (w *catalogAdmissionWriter) Write(data []byte) (int, error) {
	w.WriteHeaderNow()
	if w.failed || len(data) > w.limit-w.body.Len() {
		w.failed = true
		return 0, errors.New("crypto admission response exceeds limit")
	}
	n, err := w.body.Write(data)
	w.size += n
	return n, err
}

func (w *catalogAdmissionWriter) WriteString(value string) (int, error) {
	return w.Write([]byte(value))
}

func (w *catalogAdmissionWriter) Flush() { w.WriteHeaderNow() }
func (w *catalogAdmissionWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.failed = true
	return nil, nil, errors.New("crypto admission cannot hijack connection")
}
func (w *catalogAdmissionWriter) Pusher() http.Pusher { return nil }

func (w *catalogAdmissionWriter) send() {
	header := w.ResponseWriter.Header()
	for name := range header {
		delete(header, name)
	}
	for name, values := range w.header {
		header[name] = append([]string(nil), values...)
	}
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(w.body.Bytes())
}

func servePublicWithIngressLease(c *gin.Context, ingress store.PublicIngress, lease store.PublicIngressLease, limit int) {
	defer lease.Release()
	originalRequest := c.Request
	ctx := c.Request.Context()
	ctx, err := store.BindIngressPrerequisite(ctx, lease)
	if err != nil {
		noStore(c)
		detail(c, http.StatusServiceUnavailable, "入口授权不可用")
		c.Abort()
		return
	}
	ctx, admission := network.WithPublicAdmission(ctx)
	defer admission.Abort()
	ctx, err = network.WithLocalPublicIngress(ctx, network.LocalPublicIngress{NodeID: ingress.NodeID, Generation: ingress.Generation, PublicOrigin: ingress.PublicOrigin})
	if err != nil {
		noStore(c)
		detail(c, http.StatusServiceUnavailable, "入口授权不可用")
		c.Abort()
		return
	}
	c.Request = c.Request.WithContext(ctx)
	originalWriter := c.Writer
	buffer := newCatalogAdmissionWriter(originalWriter)
	buffer.limit = limit
	c.Writer = buffer
	defer func() { c.Writer = originalWriter; c.Request = originalRequest }()
	c.Next()
	// The downstream handler may set a cache policy of its own. These
	// admission responses can contain session-bound resource handles.
	noStore(c)
	if buffer.status < 200 || buffer.status >= 300 {
		if admission.Abort() {
			buffer.failed = true
		}
		if !buffer.failed && ctx.Err() == nil && lease.Commit() == nil && ctx.Err() == nil {
			buffer.send()
			return
		}
		c.Writer = originalWriter
		noStore(c)
		detail(c, http.StatusServiceUnavailable, "入口授权不可用")
		c.Abort()
		return
	}
	if buffer.failed || ctx.Err() != nil || lease.Commit() != nil || ctx.Err() != nil || !admission.Commit() {
		c.Writer = originalWriter
		noStore(c)
		detail(c, http.StatusServiceUnavailable, "入口授权不可用")
		c.Abort()
		return
	}
	buffer.send()
}
