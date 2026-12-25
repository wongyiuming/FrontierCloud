package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// A browser preflight cannot carry the resource bearer. Only an authenticated,
// fresh Master heartbeat may supply its allowed origin; the subsequent read
// still needs the object-bound capability. No request header chooses an origin.
func nodeMediaPreflight(c *gin.Context, observed func(context.Context) (store.PublicIngress, store.Relationship, error)) {
	nodeMediaOriginPreflight(c, func(ctx context.Context, requested string) bool {
		ingress, _, err := observed(ctx)
		return err == nil && ingress.PublicOrigin == requested
	})
}

func nodeMediaOriginPreflight(c *gin.Context, allows func(context.Context, string) bool) {
	noStore(c)
	c.Header("Vary", "Origin, Access-Control-Request-Method, Access-Control-Request-Headers")
	origins := c.Request.Header.Values("Origin")
	if len(origins) != 1 || c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery || !masterRelayID.MatchString(c.Param("object")) || !validMasterDirectPreflight(c.Request) {
		detail(c, http.StatusForbidden, "Resource access unavailable")
		return
	}
	if !allows(c.Request.Context(), origins[0]) {
		detail(c, http.StatusForbidden, "Resource access unavailable")
		return
	}
	c.Header("Access-Control-Allow-Origin", origins[0])
	c.Header("Access-Control-Allow-Methods", "GET, HEAD")
	c.Header("Access-Control-Allow-Headers", "X-Media-Capability, Range, If-Range, If-None-Match, If-Modified-Since")
	c.Header("Access-Control-Max-Age", "60")
	c.Status(http.StatusNoContent)
}

func capabilityInput(c *gin.Context, header string) (string, bool) {
	query := c.Request.URL.Query()["token"]
	headers := c.Request.Header.Values(header)
	if len(query) > 1 || len(headers) > 1 {
		return "", false
	}
	token := ""
	if len(query) == 1 {
		token = query[0]
	}
	if len(headers) == 1 {
		if token != "" && token != headers[0] {
			return "", false
		}
		token = headers[0]
	}
	return token, token != ""
}

// A capability is verified against the active upstream before consulting
// any observation. A different browser origin requires a fresh observation
// from that same paired Master.
func mediaOriginAllowed(ctx context.Context, requested string, relation store.Relationship, observed func(context.Context) (store.PublicIngress, store.Relationship, error)) bool {
	if requested == "" {
		return false
	}
	if requested == relation.Endpoint {
		return true
	}
	ingress, current, err := observed(ctx)
	return err == nil && ingress.PublicOrigin == requested && current.ID == relation.ID && current.PeerID == relation.PeerID && current.Endpoint == relation.Endpoint && current.PublicKey == relation.PublicKey && current.Credential == relation.Credential && current.CreatedAt == relation.CreatedAt
}

// Only a signed public playback grant can opt into private reuse. Never
// extend a cached response beyond the original grant or the page budget.
func playbackCache(c *gin.Context, public bool, expires int64, now time.Time) {
	remaining := min(int64(300), expires-now.Unix()-1)
	if !public || remaining <= 0 {
		noStore(c)
		return
	}
	c.Writer.Header().Del("Pragma")
	c.Writer.Header().Del("Expires")
	c.Header("Cache-Control", "private, max-age="+strconv.FormatInt(remaining, 10)+", must-revalidate")
}

func RegisterNodeMedia(router *gin.Engine, settings config.Config, resolver *network.Resolver, control *node.Service, volume *media.Service) {
	serve := func(c *gin.Context) {
		if !nodeHTTPS(c, settings, resolver) {
			return
		}
		if c.Request.Method == http.MethodOptions && c.Request.Header.Get("Access-Control-Request-Method") != "" && c.Request.URL.RawQuery == "" && !c.Request.URL.ForceQuery {
			nodeMediaPreflight(c, control.ObservedPublicIngress)
			return
		}
		if challenges := c.Request.Header.Values("X-Fc-Plain-Probe"); len(challenges) != 0 {
			tokens := c.Request.Header.Values("X-Media-Capability")
			if c.Request.Method != http.MethodGet || c.Request.URL.Path != node.NativePlainMediaProbePath || c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery || c.Request.ContentLength > 0 || len(c.Request.TransferEncoding) != 0 || len(challenges) != 1 || !node.ValidIdentifier(challenges[0]) || len(tokens) != 1 || tokens[0] == "" || len(tokens[0]) > 4096 {
				detail(c, http.StatusBadRequest, "Invalid plain media probe")
				return
			}
			relation, err := control.Authenticate(c.Request.Context(), c.Request.Header, c.Request.Method, c.Request.URL.EscapedPath(), nil, false, false)
			if err != nil {
				detail(c, http.StatusUnauthorized, "Invalid relationship authentication")
				return
			}
			signed, err := control.VerifyOwnedPlainMediaProbe(c.Request.Context(), relation, challenges[0], tokens[0])
			if err != nil {
				detail(c, http.StatusServiceUnavailable, "Plain media probe unavailable")
				return
			}
			c.JSON(http.StatusOK, signed)
			return
		}
		token, ok := capabilityInput(c, "X-Media-Capability")
		if !ok {
			detail(c, 401, "Media capability invalid or expired")
			return
		}
		relation, payload, err := control.VerifyOwnedMedia(c.Request.Context(), token, c.Param("object"))
		if err != nil {
			if errors.Is(err, node.ErrCapability) {
				detail(c, 401, "Media capability invalid or expired")
			} else {
				internalError(c, err)
			}
			return
		}
		c.Header("Vary", "Origin")
		origins := c.Request.Header.Values("Origin")
		if len(origins) > 1 || len(origins) == 1 && !mediaOriginAllowed(c.Request.Context(), origins[0], relation, control.ObservedPublicIngress) {
			detail(c, 403, "Unpaired media origin")
			return
		}
		if len(origins) == 1 {
			c.Header("Access-Control-Allow-Origin", origins[0])
			c.Header("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Range, If-Range, If-None-Match, If-Modified-Since")
			c.Header("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, ETag, Last-Modified")
		}
		if c.Request.Method == "OPTIONS" {
			c.Status(200)
			return
		}
		stream, err := volume.OwnedStream(c.Request.Context(), c.Param("object"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, media.ErrPath) {
				detail(c, 404, "Resource not found")
			} else {
				internalError(c, err)
			}
			return
		}
		defer stream.File.Close()
		// The standalone HTTPS listener is also the public edge. Browser query
		// capabilities must not expose the metadata formerly hidden by Nginx.
		// Header-based server downloads retain placement proof for MediaRead.
		if settings.DeploymentMode != config.DeploymentStorage || c.GetHeader("X-Media-Capability") != "" {
			for header, key := range map[string]string{"X-Media-Resource-ID": "g", "X-Media-Owner-ID": "o", "X-Media-Parent-Request-ID": "request_id", "X-Audit-Trace-ID": "trace_id"} {
				v, _ := payload[key].(string)
				c.Header(header, v)
			}
			c.Header("X-Media-Object-ID", stream.ObjectID)
		} else {
			c.Header("X-Audit-Trace-ID", "")
		}
		contentType := mime.TypeByExtension(path.Ext(stream.Path))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		expiry, _ := payload["e"].(json.Number)
		expires, _ := expiry.Int64()
		playbackCache(c, payload["public_playback"] == true, expires, time.Now())
		c.Header("Content-Type", contentType)
		if settings.NginxMedia {
			prefix := "/_protected_media/"
			c.Header("X-Accel-Redirect", prefix+media.QuotePath(stream.Path))
			c.Status(200)
			return
		}
		http.ServeContent(c.Writer, c.Request, path.Base(stream.Path), stream.Info.ModTime(), stream.File)
	}
	router.GET("/internal/v1/media/:object", serve)
	router.HEAD("/internal/v1/media/:object", serve)
	router.OPTIONS("/internal/v1/media/:object", serve)
	router.POST(node.NativePlainProbePath, func(c *gin.Context) {
		noStore(c)
		if !nodeHTTPS(c, settings, resolver) {
			return
		}
		if c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery {
			detail(c, http.StatusBadRequest, "Invalid control message")
			return
		}
		body, ok := nodeBody(c)
		if !ok || len(body) > 4096 {
			if ok {
				detail(c, http.StatusBadRequest, "Invalid control message")
			}
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()
		relation, err := control.Authenticate(ctx, c.Request.Header, c.Request.Method, c.Request.URL.EscapedPath(), body, false, false)
		if err != nil {
			detail(c, http.StatusUnauthorized, "Invalid relationship authentication")
			return
		}
		var request struct {
			Challenge string `json:"challenge"`
			Token     string `json:"token"`
		}
		if controlJSON(body, &request) != nil || !node.ValidIdentifier(request.Challenge) || request.Token == "" || len(request.Token) > 4096 {
			detail(c, http.StatusBadRequest, "Invalid control message")
			return
		}
		signed, err := control.VerifyOwnedPlainProbe(ctx, relation, request.Challenge, request.Token)
		if err != nil {
			detail(c, http.StatusServiceUnavailable, "Plain reader probe unavailable")
			return
		}
		c.JSON(http.StatusOK, signed)
	})
	control.ConfigurePlainReadProbe(volume.ProbeVerifiedPlain)
}

var masterRelayID = regexp.MustCompile("^[a-f0-9]{64}$")

func validMasterDirectPreflight(r *http.Request) bool {
	methods, headers := r.Header.Values("Access-Control-Request-Method"), r.Header.Values("Access-Control-Request-Headers")
	if len(methods) != 1 || (methods[0] != "GET" && methods[0] != "HEAD") || len(headers) != 1 || len(headers[0]) > 256 {
		return false
	}
	seen, capability := map[string]bool{}, false
	for _, item := range strings.Split(headers[0], ",") {
		name := strings.ToLower(strings.TrimSpace(item))
		if seen[name] {
			return false
		}
		seen[name] = true
		switch name {
		case "x-media-capability":
			capability = true
		case "range", "if-range", "if-none-match", "if-modified-since":
		default:
			return false
		}
	}
	return capability
}
