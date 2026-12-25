package httpapi

import (
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
)

func (p *Public) registerMasterDirect(router *gin.Engine) error {
	origin := p.settings.MasterResourceOrigin
	if err := node.ValidateMasterResourceOrigin(origin); err != nil {
		return err
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return err
	}
	resolver, err := network.New(p.settings.TrustedProxyNetworks)
	if err != nil {
		return err
	}
	serve := func(c *gin.Context) {
		noStore(c)
		if !nodeHTTPS(c, p.settings, resolver) {
			return
		}
		reject := func() { detail(c, 401, "Resource authorization invalid or expired") }
		if !strings.EqualFold(c.Request.Host, parsed.Host) {
			reject()
			return
		}
		query, err := url.ParseQuery(c.Request.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["token"]) != 1 {
			reject()
			return
		}
		stream, claim, err := p.media.OpenMasterDirect(c.Request.Context(), query.Get("token"), origin, c.Param("resource"))
		if err != nil {
			reject()
			return
		}
		defer stream.File.Close()
		c.Header("Vary", "Origin")
		origins := c.Request.Header.Values("Origin")
		if len(origins) > 1 || len(origins) == 1 && origins[0] != claim.PublicOrigin {
			detail(c, 403, "Unpaired media origin")
			return
		}
		if len(origins) == 1 {
			c.Header("Access-Control-Allow-Origin", claim.PublicOrigin)
			c.Header("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Range, If-Range, If-None-Match, If-Modified-Since")
			c.Header("Access-Control-Expose-Headers", "Content-Range, Accept-Ranges, Content-Length, ETag, Last-Modified")
		}
		if c.Request.Method == http.MethodOptions {
			c.Status(http.StatusOK)
			return
		}
		playbackCache(c, claim.PublicPlayback, claim.ExpiresAt, time.Now())
		c.Header("ETag", "\""+claim.Revision+"\"")
		c.Header("Referrer-Policy", "no-referrer")
		if contentType := mime.TypeByExtension(path.Ext(stream.Path)); contentType != "" {
			c.Header("Content-Type", contentType)
		}
		http.ServeContent(c.Writer, c.Request, path.Base(stream.Path), stream.Info.ModTime(), stream.File)
	}
	const route = "/api/v1/media/master-direct/:resource"
	router.GET(route, serve)
	router.HEAD(route, serve)
	router.OPTIONS(route, serve)
	return nil
}
