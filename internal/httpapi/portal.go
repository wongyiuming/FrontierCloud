package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/diagnostics"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/publicproxy"
)

const publicHome = "/api/v1/media"

var portalPaths = [...]string{"/auth", "/auth/register", "/auth/2fa", "/auth/recover", "/account"}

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
	if r.Method == http.MethodGet && r.URL.Path == "/account" {
		// Admission and session errors precede the page handler. Preserve
		// their status without exposing an unstyled API response.
		c.Set("portal_error", p)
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
	for _, route := range portalPaths {
		router.GET(route, p.portal)
	}
	router.GET("/media-access.js", func(c *gin.Context) {
		noStore(c)
		c.Header("Content-Security-Policy", "default-src 'none'; connect-src 'self' https:; script-src 'self'")
		p.staticFile(c, "js/media-access.js", false)
	})
	router.GET("/api/v1/media/festival-renderer", func(c *gin.Context) {
		noStore(c)
		c.Header(publicproxy.PortalProtocolHeader, publicproxy.PortalProtocol)
		s, pack := p.festivalStatus(c.Request.Context(), false)
		body := s.state()
		body["version"] = pack.Digest
		c.JSON(200, body)
	})
}

func (p *Public) portal(c *gin.Context) {
	noStore(c)
	c.Header("Referrer-Policy", "no-referrer")
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	target := publicHome
	if err != nil || len(q) > 1 || len(q) == 1 && len(q["return_to"]) != 1 {
		p.renderPortal(c, 400, publicHome, "返回地址无效，请从首页重新进入。")
		return
	}
	if len(q) > 0 {
		var ok bool
		target, ok = publicproxy.ReturnTarget(q.Get("return_to"))
		if !ok || target == "/account" && c.Request.URL.Path == "/account" {
			p.renderPortal(c, 400, publicHome, "返回地址无效，请从首页重新进入。")
			return
		}
	}
	p.renderPortal(c, http.StatusOK, target, "")
}

type portalCore struct {
	page, errorPage, style, script, spring, christmas, ice, courtyard, brand string
}

// A selected ingress can show an anonymous failure on upstream loss or an
// incompatible Master. No account services, control authority or credentials
// are wired into this restricted handler.
func NewPortalUnavailable(staticRoot string) (http.Handler, error) {
	root, err := os.OpenRoot(staticRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	core, err := loadPortalCore(root)
	if err != nil {
		return nil, err
	}
	p := &Public{portalCore: core}
	r := gin.New()
	for _, route := range portalPaths {
		r.GET(route, func(c *gin.Context) {
			c.Header("X-Content-Type-Options", "nosniff")
			c.Header("X-Frame-Options", "DENY")
			c.Header("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
			c.Header("Retry-After", "3")
			p.renderPortal(c, http.StatusServiceUnavailable, publicHome, "主站暂时不可用，连接恢复后请重试。")
		})
	}
	return r, nil
}

// Freeze the trusted first-paint inputs together at startup, before admitting
// traffic. Neither asset requests nor the optional manifest are dependencies.
func loadPortalCore(root *os.Root) (portalCore, error) {
	var core portalCore
	for file, dest := range map[string]*string{
		"media/portal.html": &core.page, "css/portal.css": &core.style, "js/portal-shell.js": &core.script,
	} {
		b, err := root.ReadFile(file)
		if err != nil || len(b) == 0 || len(b) > 256<<10 {
			return core, fmt.Errorf("missing or oversized portal source: %s", file)
		}
		*dest = string(b)
	}
	if strings.Contains(strings.ToLower(core.style), "</style") || strings.Contains(strings.ToLower(core.script), "</script") {
		return core, fmt.Errorf("unsafe inline portal source")
	}
	for _, tag := range []string{"PORTAL_MODE", "PORTAL_THEME_ATTR", "PORTAL_REVISION", "PORTAL_STYLE", "PORTAL_NONCE", "PORTAL_SHELL", "PORTAL_SPRING", "PORTAL_CHRISTMAS", "PORTAL_COURTYARD", "PORTAL_ICE", "PORTAL_BRAND"} {
		if !strings.Contains(core.page, "{{"+tag+"}}") {
			return core, fmt.Errorf("incompatible portal template: %s", tag)
		}
	}
	for _, poster := range []struct {
		file, digest string
		dest         *string
	}{
		{"media/portal-christmas.webp", "3506e3ad3e3429f8eaa34d733c2a27f85d4cc03b6f719f8913a8e51af83a0084", &core.christmas},
		{"media/portal-spring.webp", "ba28d6461861a0478552fbf4423da33bb82dd105d7e71ce36c248187c1668a9a", &core.spring},
		{"media/portal-ice.webp", "5ed4ad0c08d564e8379ff12e3cf21d775f46f5b1dec89696f7b76add4c7d773a", &core.ice},
		{"media/portal-courtyard.webp", "574a2980f35eee65dfd8302fa895bea4e6fda095bd6022ca06660fe891fe7dc6", &core.courtyard},
		{"brand/frontier-entertainment.webp", "0bc5524d71bd39f14ae472c4e139eb4bf60c7807efe47ca603d48f2b07099002", &core.brand},
	} {
		b, err := root.ReadFile(poster.file)
		if err != nil || digestHex(b) != poster.digest {
			return core, fmt.Errorf("invalid core poster: %s", poster.file)
		}
		*poster.dest = base64.StdEncoding.EncodeToString(b)
	}
	core.errorPage = core.page
	if before, link, found := strings.Cut(core.errorPage, `<link id="portal-music-style"`); found {
		_, after, _ := strings.Cut(link, ">")
		core.errorPage = before + after
	}
	for token, file := range map[string]string{
		"PORTAL_JS_URL": "js/portal.js", "MUSIC_PROGRESS_JS_URL": "js/music-progress.js", "MUSIC_RESUME_JS_URL": "js/music-resume.js",
	} {
		tag := `<script defer src="{{` + token + `}}"></script>`
		b, err := root.ReadFile(file)
		if err != nil || !strings.Contains(core.page, tag) {
			return core, fmt.Errorf("invalid portal dependency: %s", file)
		}
		sum := sha256.Sum256(b)
		sri := `<script defer integrity="sha256-` + base64.StdEncoding.EncodeToString(sum[:]) + `"`
		core.page = strings.Replace(core.page, tag, strings.Replace(tag, "<script defer", sri, 1), 1)
		core.errorPage = strings.Replace(core.errorPage, tag, "", 1)
	}
	before, middle, open := strings.Cut(core.errorPage, `<main id="portal"`)
	_, after, closeTag := strings.Cut(middle, "</main>")
	if !open || !closeTag {
		return core, fmt.Errorf("invalid portal panel")
	}
	core.errorPage = before + `<main id="portal-error"><section id="portal-panel" aria-labelledby="portal-title">
		<a class="brand" href="/api/v1/media"><img decoding="sync" src="data:image/webp;base64,{{PORTAL_BRAND}}" alt="前沿娱乐"></a>
		<h1 id="portal-title">暂时无法打开页面</h1><p role="alert">{{PORTAL_ERROR}}</p>
		<a href="">重试</a> · <a href="/api/v1/media">返回首页</a></section></main>` + after
	return core, nil
}

func (p *Public) renderPortal(c *gin.Context, status int, target, message string) {
	c.Set("portal_error", nil)
	c.Header(publicproxy.PortalProtocolHeader, publicproxy.PortalProtocol)
	c.Header("Referrer-Policy", "no-referrer")
	nonce, err := htmlNonce(c)
	if err != nil {
		internalError(c, err)
		return
	}
	// The first paint never waits for a manifest read or package hash.
	state, _ := p.readFestival(c.Request.Context(), false, true)
	mode, revision := "unknown", ""
	if state.Trusted {
		revision = strconv.FormatInt(state.Revision, 10)
		switch {
		case state.Preparing:
			mode = "preparing"
		case state.Enabled:
			mode = "on"
		default:
			mode = "off"
		}
	}
	theme := "spring"
	if time.Now().Month() == time.December {
		theme = "christmas"
	}
	attribute := ""
	if mode != "off" {
		attribute = `data-theme="` + theme + `"`
	}
	core := &p.portalCore
	brandURL := "data:image/webp;base64," + core.brand
	if p.brand != nil {
		// Larger custom uploads remain available through the ordinary logo
		// handler. Keep the anonymous HTML within the ingress response cap.
		if logo, err := p.brand.Effective("entertainment"); err == nil && logo.Custom && len(logo.Payload) <= 512<<10 {
			brandURL = "data:" + logo.ContentType + ";base64," + base64.StdEncoding.EncodeToString(logo.Payload)
		}
	}
	page := core.page
	if status != http.StatusOK {
		page = core.errorPage
	}
	c.Set("portal_shell", true)
	content := strings.NewReplacer(
		"data:image/webp;base64,{{PORTAL_BRAND}}", brandURL,
		"{{PORTAL_MODE}}", mode, "{{PORTAL_REVISION}}", revision, "{{PORTAL_THEME}}", theme,
		"{{PORTAL_THEME_ATTR}}", attribute, "{{PORTAL_NONCE}}", nonce, "{{PORTAL_STYLE}}", core.style,
		"{{PORTAL_SHELL}}", core.script, "{{PORTAL_SPRING}}", core.spring, "{{PORTAL_CHRISTMAS}}", core.christmas,
		"{{PORTAL_COURTYARD}}", core.courtyard, "{{PORTAL_ICE}}", core.ice,
		"{{PORTAL_JS_URL}}", p.assets["js/portal.js"], "{{MUSIC_PROGRESS_JS_URL}}", p.assets["js/music-progress.js"],
		"{{MUSIC_RESUME_JS_URL}}", p.assets["js/music-resume.js"], "{{MUSIC_RESUME_CSS_URL}}", p.assets["css/music-resume.css"],
		"{{PORTAL_RETURN_URL}}", html.EscapeString(target), "{{PORTAL_ERROR}}", html.EscapeString(message),
	).Replace(nonceTemplate(page, nonce))
	serveHTMLStatus(c, content, false, status)
}
