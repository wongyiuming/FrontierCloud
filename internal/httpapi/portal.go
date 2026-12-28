package httpapi

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/diagnostics"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/publicproxy"
)

const publicHome = "/api/v1/media"

func protectedBusiness(path string) bool {
	switch path {
	case publicHome, publicHome + "/", publicHome + "/refresh", publicHome + "/network-observation", publicHome + "/festival-renderer", publicHome + "/admin", publicHome + "/admin-handoff/authorize":
		return false
	case "/karaoke", "/karaoke/", "/account":
		return true
	}
	for _, prefix := range []string{publicHome + "/admin/", publicHome + "/brand/logo/", publicHome + "/master-direct/"} {
		if strings.HasPrefix(path, prefix) {
			return false
		}
	}
	if strings.HasPrefix(path, "/api/v1/karaoke/") {
		// Account endpoints have independent pre-session, formal and owner checks.
		return path != "/api/v1/karaoke/account" && !strings.HasPrefix(path, "/api/v1/karaoke/account/")
	}
	return strings.HasPrefix(path, publicHome+"/")
}

func navigationPath(path string) bool {
	switch path {
	case "/account", "/karaoke", "/karaoke/", publicHome + "/music", publicHome + "/video", publicHome + "/music/category", publicHome + "/video/category", publicHome + "/lyrics":
		return true
	}
	return false
}

// Run before handlers that can look up a title, open a file, check an ETag
// or issue a redirect. Administrative sessions are never read here.
func (p *Public) publicIdentity(c *gin.Context) {
	r := c.Request
	if r.URL.Path == publicHome+"/playback-continuity-diagnostics" && !diagnostics.Enabled(time.Now().Unix()) {
		// The retired endpoint always responds with 410 before parsing input.
		c.Next()
		return
	}
	if c.FullPath() == "" || r.Method == http.MethodOptions {
		c.Next()
		return
	}
	if r.Context().Err() != nil {
		noStore(c)
		c.Header("Retry-After", "2")
		c.AbortWithStatus(503)
		return
	}
	if !p.admitAccountEntry(c) {
		c.Abort()
		return
	}
	if !protectedBusiness(r.URL.Path) {
		c.Next()
		return
	}
	noStore(c)
	if !p.checkIdentity(c) {
		c.Abort()
		return
	}
	c.Next()
}

// Catalog and stream routes already hold their own ingress leases. Account
// and recording operations also need an admission point on the direct Master.
// A verified proxy has already committed this check in its request verifier.
func (p *Public) admitAccountEntry(c *gin.Context) bool {
	path := c.Request.URL.Path
	switch path {
	case "/account", "/karaoke", "/karaoke/", publicHome + "/cover", publicHome + "/playback", "/api/v1/karaoke/account":
	default:
		if !strings.HasPrefix(path, "/api/v1/karaoke/account/") {
			return true
		}
	}
	ctx := c.Request.Context()
	if _, peer := network.AuthenticatedIngressFromContext(ctx); peer {
		return true
	}
	noStore(c)
	if p.control == nil {
		detail(c, 503, "入口服务暂不可用")
		return false
	}
	id, err := p.control.IdentityState(ctx)
	if err != nil {
		detail(c, 503, "入口服务暂不可用")
		return false
	}
	if id.Role != "Master" {
		return true
	}
	current, lease, err := p.control.AcquireCurrentIngress(ctx)
	if lease != nil {
		defer lease.Release()
	}
	if err != nil || lease == nil {
		detail(c, 503, "入口服务暂不可用")
		return false
	}
	if id.ID != current.NodeID {
		detail(c, 403, "请从当前公共入口访问")
		return false
	}
	if lease.Commit() != nil || ctx.Err() != nil {
		detail(c, 503, "入口授权暂不可用")
		return false
	}
	return true
}

func (p *Public) checkIdentity(c *gin.Context) bool {
	r := c.Request
	a := p.accounts
	if a == nil || a.service == nil {
		c.Header("Retry-After", "5")
		detail(c, 503, "认证服务暂不可用，请稍后重试")
		return false
	}
	if p.settings.TLSEnabled && !secureKaraokeTransport(r, a.resolver) {
		detail(c, 426, "账号访问需要 HTTPS")
		return false
	}
	mutation := r.Method != "GET" && r.Method != "HEAD"
	navigation := r.Method == "GET" && navigationPath(r.URL.Path)
	name, _ := a.cookieNames()
	user, ok := a.current(c, mutation, navigation)
	if !ok {
		return false
	}
	if user == nil {
		if navigation {
			u := *r.URL
			if u.Path == "/karaoke" {
				u.Path = "/karaoke/"
			}
			c.Redirect(http.StatusSeeOther, publicproxy.LoginLocation(u.RequestURI()))
		} else {
			detail(c, 401, "请先登录")
		}
		return false
	}
	token, _ := c.Cookie(name)
	c.Set("public_scope", karaoke.SessionScope(token))
	return true
}

func (p *Public) registerPortal(router *gin.Engine) {
	for _, route := range []string{"/auth", "/auth/register", "/auth/2fa", "/auth/recover", "/account"} {
		router.GET(route, p.portal)
	}
	router.GET("/media-access.js", func(c *gin.Context) {
		noStore(c)
		c.Header("Content-Security-Policy", "default-src 'none'; connect-src 'self' https:; script-src 'self'")
		p.staticFile(c, "js/media-access.js", false)
	})
	router.GET("/api/v1/media/festival-renderer", func(c *gin.Context) {
		noStore(c)
		s, _ := p.festivalStatus(c.Request.Context(), false)
		c.JSON(200, gin.H{"enabled": s.Effective, "revision": s.Revision})
	})
}

func (p *Public) portal(c *gin.Context) {
	noStore(c)
	c.Header("Referrer-Policy", "no-referrer")
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	target := publicHome
	if err != nil || len(q) > 1 || len(q) == 1 && len(q["return_to"]) != 1 {
		detail(c, 400, "返回地址无效")
		return
	}
	if len(q) > 0 {
		var ok bool
		target, ok = publicproxy.ReturnTarget(q.Get("return_to"))
		if !ok || target == "/account" && c.Request.URL.Path == "/account" {
			detail(c, 400, "返回地址无效")
			return
		}
	}
	content, err := p.template(c, "portal.html")
	if err != nil {
		internalError(c, err)
		return
	}
	state, assets := p.festivalStatus(c.Request.Context(), false)
	scene := ""
	if state.Effective {
		nonce, err := htmlNonce(c)
		if err != nil {
			internalError(c, err)
			return
		}
		scene = fmt.Sprintf(`<script src="/static/festival/portal.js?v=%s" nonce="%s" defer data-revision="%d" data-version="%s"></script>`, assets.Files["portal.js"][:16], nonce, state.Revision, assets.Digest[:16])
		c.Set("festival_active", true)
	}
	content = strings.NewReplacer("{{PORTAL_SCENE}}", scene, "{{PORTAL_JS_URL}}", p.assets["js/portal.js"], "{{PORTAL_CSS_URL}}", p.assets["css/portal.css"], "{{PORTAL_RETURN_URL}}", html.EscapeString(target)).Replace(content)
	serveHTML(c, content, false)
}
