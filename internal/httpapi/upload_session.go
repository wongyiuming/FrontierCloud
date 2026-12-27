package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
)

var uploadDigest = regexp.MustCompile("^[0-9a-f]{64}$")

// All routes inherit the Admin transport, session and CSRF middleware.
func (a *Admin) registerPlainTransfers(protected *gin.RouterGroup) {
	uploads := protected.Group("/upload")
	uploads.PUT("/item", a.uploadItem)
	uploads.POST("/session", a.reserveUpload)
	uploads.PUT("/session/:upload/bytes", a.uploadBytes)
	uploads.POST("/session/:upload/finalize", a.finalizeUpload)
	uploads.POST("/session/:upload/cancel", a.cancelUpload)
	a.registerDownloads(protected)
}

func (a *Admin) plainMediaAccess(c *gin.Context) bool {
	noStore(c)
	ctx := c.Request.Context()
	if _, peer := network.AuthenticatedIngressFromContext(ctx); peer || !media.IsAdminResourceContext(ctx) {
		detail(c, 403, "请从管理站点访问")
		return false
	}
	if origin := a.settings.AdminOrigin; a.settings.TLSEnabled {
		origins := c.Request.Header.Values("Origin")
		writing := c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead
		if !a.directManagementOrigin(c) || (writing && !sameOriginPost(c, origin)) ||
			len(origins) > 1 || (len(origins) == 1 && origins[0] != origin) {
			detail(c, 403, "请求来源无效")
			return false
		}
	}
	role, err := a.public.media.BusinessRole(ctx)
	if err != nil {
		internalError(c, err)
		return false
	}
	if role != "Standalone" && role != "Master" {
		detail(c, 403, "请在主站管理媒体")
		return false
	}
	return true
}

func (a *Admin) storagePool(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	result, err := a.public.media.StoragePool(c.Request.Context())
	if err != nil {
		mediaAdminError(c, err)
		return
	}
	c.JSON(200, result)
}

func validUploadPath(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= 1024 &&
		!strings.ContainsAny(name, "\r\n") && name == strings.TrimSpace(name) && media.ValidAdminDeleteFilePath(name)
}

// The browser submits the member identity, never an origin or capability.
func (a *Admin) reserveUpload(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	var body struct {
		Path   string `json:"path"`
		Member string `json:"storage_member_id"`
		Size   int64  `json:"size_bytes"`
		SHA256 string `json:"sha256"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) ||
		!validUploadPath(body.Path) || strings.HasPrefix(body.Path, "lyrics/") ||
		!node.ValidIdentifier(body.Member) || !uploadDigest.MatchString(body.SHA256) || body.Size <= 0 {
		detail(c, 400, "请检查上传路径、目标节点、文件大小和校验值")
		return
	}
	if body.Size > a.settings.AdminMaxUploadBytes {
		uploadError(c, media.ErrUploadSize)
		return
	}
	ticket, err := a.public.media.ReserveSelectedMasterUpload(c.Request.Context(), path.Base(body.Path), "", body.Path,
		body.Member, body.Size, a.settings.AdminMaxFilenameLength, a.mutationAudit(c, "upload-reserved", []string{body.Path}), body.SHA256)
	if err != nil {
		uploadError(c, err)
		return
	}
	c.JSON(200, ticket)
}

func (a *Admin) uploadBytes(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	size := c.Request.ContentLength
	if size < 1 || size > a.settings.AdminMaxUploadBytes {
		uploadError(c, media.ErrUploadSize)
		return
	}
	defer limitUploadBody(c, size, a.settings.AdminUploadInactivity)()
	result, err := a.public.media.UploadMasterBody(c.Request.Context(), c.Param("upload"), c.Request.Body, size, a.mutationAudit(c, "upload-finalized", nil))
	if err != nil {
		uploadError(c, err)
		return
	}
	c.JSON(200, result)
}

func (a *Admin) finalizeUpload(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	result, err := a.public.media.FinalizeMasterUpload(c.Request.Context(), c.Param("upload"), a.mutationAudit(c, "upload-finalized", nil))
	if err != nil {
		uploadError(c, err)
		return
	}
	c.JSON(200, result)
}

func (a *Admin) cancelUpload(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	completed, err := a.public.media.CancelOrResolveMasterUpload(c.Request.Context(), c.Param("upload"), a.mutationAudit(c, "upload-cancelled", nil))
	if err != nil {
		uploadError(c, err)
		return
	}
	if completed != nil {
		c.JSON(200, gin.H{"status": "complete", "path": completed.Path, "media_id": completed.MediaID})
		return
	}
	c.JSON(200, gin.H{"status": "ok"})
}
