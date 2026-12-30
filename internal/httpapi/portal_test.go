package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/admin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestPortalRejectsAnonymousAndPartialRequestsBeforeLookup(t *testing.T) {
	router, _, _, p := publicFixture(t, true)
	RegisterKaraokeMedia(router, p, p.accounts.resolver)
	for _, path := range []string{"/api/v1/media/music", "/api/v1/media/video/category?path=vido/director", "/api/v1/media/lyrics?track=music%2Fartist%2Fsong.mp3", "/karaoke/", "/karaoke?media=track", "/account"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/auth?return_to=") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(path, w.Code, w.Header())
		}
	}
	if w := request(router, "GET", "/karaoke?media=track", ""); w.Code != 303 || w.Header().Get("Location") != "/karaoke/?media=track" {
		t.Fatal("canonical karaoke navigation", w.Code)
	}
	for _, target := range []string{"//outside.test", "https://outside.test", "/api/v1/media/admin", "/auth", "/account?role=admin", "/api/v1/media/music?path=//x", "/api/v1/media/video?include_hidden=true&include_hidden=false"} {
		w := request(router, "GET", "/auth?return_to="+url.QueryEscape(target), "")
		if w.Code != 400 || w.Header().Get("Location") != "" {
			t.Fatal(target, w.Code)
		}
	}
	for _, path := range []string{"/static/media/index.html", "/static/media/audio-player.html", "/static/%6dedia/admin.html", "/static/media/portal.html", "/static/media/../media/karaoke.html"} {
		if w := request(router, "GET", path, ""); w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
	for _, target := range []string{"/api/v1/media/stream?file_path=music/artist/song.mp3", "/api/v1/media/stream?file_path=music/artist/missing.mp3", "/api/v1/media/cover", "/api/v1/media/metadata", "/api/v1/media/catalog/media", "/api/v1/media/catalog/categories", "/api/v1/media/catalog/artwork", "/api/v1/media/lyrics/content", "/api/v1/media/playback", "/api/v1/karaoke/context", "/api/v1/karaoke/lyrics", "/api/v1/karaoke/stream"} {
		methods := []string{"GET"}
		if strings.Contains(target, "/stream") {
			methods = append(methods, "HEAD")
		}
		if strings.HasSuffix(target, "/playback") {
			methods = []string{"POST"}
		}
		for _, method := range methods {
			for _, cookie := range []string{"", "karaoke_flow=" + strings.Repeat("p", 43), "admin_session=" + strings.Repeat("p", 43)} {
				r := httptest.NewRequest(method, target, nil)
				r.Header.Set("Cookie", cookie)
				r.Header.Set("Range", "bytes=0-1")
				r.Header.Set("If-None-Match", "*")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, r)
				if w.Code != 401 || strings.Contains(w.Body.String(), "song.mp3") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
					t.Fatal(target, w.Code, w.Body.String())
				}
				for _, header := range []string{"Location", "X-Accel-Redirect", "ETag", "Content-Range", "Last-Modified", "X-Media-Resource-ID", "X-Media-Object-ID", "X-Media-Owner-ID"} {
					if w.Header().Get(header) != "" {
						t.Fatal(target, header)
					}
				}
			}
		}
	}
}

func checkFestivalPage(t *testing.T, w *httptest.ResponseRecorder, mode string) {
	t.Helper()
	body := w.Body.String()
	csp := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || len(body) > 8<<20 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") ||
		!strings.Contains(body, `data-mode="`+mode+`"`) || strings.Contains(body, "{{PORTAL_") {
		t.Fatalf("expected no-store %s portal, got %d %.120s", mode, w.Code, body)
	}
	root, _, _ := strings.Cut(body, "<head>")
	if strings.Contains(root, `data-theme="`) != (mode != "off") ||
		!strings.Contains(csp, "style-src 'self' 'nonce-") || strings.Contains(csp, "'unsafe-inline'") ||
		!strings.Contains(csp, "script-src-attr 'none'") || !strings.Contains(csp, "img-src 'self' data:") ||
		!strings.Contains(body, `<style nonce="`) || strings.Count(body, "data:image/webp;base64,") < 2 {
		t.Fatalf("missing first paint protection or invalid policy for %s: %.150s %s", mode, root, csp)
	}
	if mode == "off" {
		for _, tag := range []string{`src="/static/festival/`, `href="/static/festival/`, "<canvas"} {
			if strings.Contains(body, tag) {
				t.Fatal("disabled page requested an optional resource", tag)
			}
		}
	}
}

func TestFestivalAuthorityAndRecovery(t *testing.T) {
	router, _, root, p, _ := clusterFixture(t, "https://master.test", &clusterHTTP{routers: map[string]*gin.Engine{}}, false)
	status := func(trusted, enabled any, revision any) {
		t.Helper()
		w := request(router, "GET", "/api/v1/media/festival-renderer", "")
		var s map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil || len(s) != 6 ||
			s["trusted"] != trusted || s["enabled"] != enabled || s["revision"] != revision ||
			len(w.Result().Cookies()) != 0 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Errorf("wrong public state: %v", s)
		}
	}
	// A standalone role cannot attest to either choice on the Master.
	status(false, nil, nil)
	t.Run("unknown", func(t *testing.T) {
		checkFestivalPage(t, request(router, "GET", "/auth", ""), "unknown")
	})
	if _, err := p.control.Promote(t.Context(), "Master", "https://master.test", 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	status(true, false, float64(0))
	t.Run("new install", func(t *testing.T) {
		checkFestivalPage(t, request(router, "GET", "/auth", ""), "off")
	})
	choice := festivalChoice{true, 1, time.Now().UTC().Format(time.RFC3339Nano)}
	if err := storeFestivalChoice(root, choice); err != nil {
		t.Fatal(err)
	}
	status(true, true, float64(1))
	for _, path := range []string{"/auth", "/auth/register", "/auth/2fa", "/auth/recover", "/account"} {
		t.Run(path, func(t *testing.T) {
			checkFestivalPage(t, request(router, "GET", path, ""), "on")
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	v, _ := p.festivalStatus(ctx, false)
	b, err := json.Marshal(v)
	if err != nil || !strings.Contains(string(b), `"trusted":false`) || !strings.Contains(string(b), `"enabled":null`) {
		t.Error("cancelled read did not preserve uncertainty", string(b), err)
	}
	if !p.festival.lock(t.Context()) {
		t.Fatal("failed to simulate busy configuration")
	}
	deadline, stop := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer stop()
	v, _ = p.festivalStatus(deadline, false)
	p.festival.unlock()
	if deadline.Err() == nil || v.Trusted || v.Effective || v.Reason == "" {
		t.Fatal("expired read returned a usable setting", v)
	}
	for _, damaged := range []string{"", "{}", `{"enabled":false,"revision":0,"updated_at":""}`, `{"enabled":true,"enabled":false,"revision":1,"updated_at":"2026-01-01T00:00:00Z"}`} {
		if err := os.WriteFile(filepath.Join(root, festivalStateFile), []byte(damaged), 0600); err != nil {
			t.Fatal(err)
		}
		status(false, nil, nil)
	}
	if err := os.Remove(filepath.Join(root, festivalStateFile)); err != nil {
		t.Fatal(err)
	}
	status(false, nil, nil)
	fresh := &Public{settings: p.settings, control: p.control, static: p.static}
	if v, _ := fresh.festivalStatus(t.Context(), true); v.Reason == "" || v.Effective {
		t.Error("lost configuration reset after restart", v)
	}
	if err := storeFestivalChoice(root, choice); err != nil {
		t.Fatal(err)
	}
	status(true, true, float64(1))
	if err := storeFestivalChoice(root, festivalChoice{}); err != nil {
		t.Fatal(err)
	}
	status(false, nil, nil)
}

func TestFestivalAnonymousErrorPages(t *testing.T) {
	router, _, _, p := publicFixture(t, false)
	fallback, err := NewPortalUnavailable(p.settings.StaticRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range portalPaths {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://entry.test"+route, nil)
		r.Header.Set("Cookie", "__Host-karaoke_session=private")
		fallback.ServeHTTP(w, r)
		if w.Code != 503 || !strings.Contains(w.Body.String(), `data-mode="unknown"`) ||
			!strings.Contains(w.Body.String(), `id="portal-error"`) || strings.Contains(w.Body.String(), `/static/js/portal.js`) ||
			len(w.Result().Cookies()) != 0 || strings.Contains(w.Body.String(), "karaoke_session") || w.Header().Get("X-Fc-Portal") != "2" {
			t.Fatal("unsafe anonymous recovery page", route, w.Code)
		}
	}
	w := request(router, "GET", "/auth?return_to=https%3A%2F%2Funtrusted.test", "")
	if w.Code != 400 || strings.Contains(w.Body.String(), "untrusted.test") || !strings.Contains(w.Body.String(), `id="portal-error"`) {
		t.Fatal("invalid navigation exposed untrusted data")
	}
	p.accounts = nil
	w = request(router, "GET", "/account", "")
	if w.Code != 503 || !strings.Contains(w.Body.String(), `id="portal-error"`) || strings.Contains(w.Body.String(), `/static/js/portal.js`) {
		t.Fatal("missing account service error page", w.Code)
	}
}

func TestFestivalAdminAndFallback(t *testing.T) {
	testFestivalAdminAndFallback(t, &adminHTTPTestCache{sessions: map[string]map[string]string{}, attempts: map[string]int64{}})
}

func TestFestivalAdminAndFallbackRealRedis(t *testing.T) {
	addr := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if addr == "" {
		t.Skip("disposable Redis required")
	}
	opts, err := redis.ParseURL(addr)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	defer client.Close()
	testFestivalAdminAndFallback(t, admin.NewRedisCache(client))
}

func testFestivalAdminAndFallback(t *testing.T, cache admin.Cache) {
	router, db, root, p, _ := clusterFixture(t, "https://master.test", &clusterHTTP{routers: map[string]*gin.Engine{}}, false)
	p.settings.TLSEnabled = true
	cfg := p.settings
	secret := rand.Text()
	if err := os.WriteFile(filepath.Join(cfg.SecretsDirectory, "admin_key"), []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	auth, err := admin.New(cfg, cache, db.Admin())
	if err != nil {
		t.Fatal(err)
	}
	identity, err := node.Initialize(t.Context(), db.Nodes(), cfg.SecretsDirectory)
	if err != nil {
		t.Fatal(err)
	}
	gui, err := RegisterAdmin(router, cfg, auth, p, identity)
	if err != nil {
		t.Fatal(err)
	}
	RegisterSiteAdmin(router, gui, nil)
	// Separate asset root so package damage cannot affect concurrent browsers.
	temp := t.TempDir()
	if err = os.MkdirAll(filepath.Join(temp, "media"), 0700); err != nil {
		t.Fatal(err)
	}
	b, err := p.static.ReadFile("media/portal.html")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(temp, "media/portal.html"), b, 0600); err != nil {
		t.Fatal(err)
	}
	alternate, err := os.OpenRoot(temp)
	if err != nil {
		t.Fatal(err)
	}
	p.static.Close()
	p.static = alternate
	const host = "https://master.test"
	const setting = "/api/v1/media/admin/site/festival-renderer"
	const enable = `{"enabled":true,"revision":0}`
	const disable = `{"enabled":false,"revision":1}`
	cookies := []*http.Cookie{}
	call := func(method, path, body string, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, host+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(body, "token=") {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, v := range cookies {
			r.AddCookie(v)
			if csrf && v.Name == cfg.CSRFCookieName() {
				r.Header.Set("X-CSRF-Token", v.Value)
			}
		}
		out := httptest.NewRecorder()
		router.ServeHTTP(out, r)
		return out
	}
	expect := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("got %d, want %d", w.Code, status)
		}
	}
	portal := func(mode string, version string) {
		t.Helper()
		w := call("GET", "/auth", "", false)
		expect(w, 200)
		checkFestivalPage(t, w, mode)
		w = call("GET", "/api/v1/media/festival-renderer", "", false)
		var status map[string]any
		if json.Unmarshal(w.Body.Bytes(), &status) != nil || len(status) != 6 ||
			status["trusted"] != (mode != "unknown") || status["preparing"] != (mode == "preparing") ||
			mode == "unknown" && (status["enabled"] != nil || status["revision"] != nil) ||
			mode != "unknown" && status["enabled"] != (mode == "on") ||
			status["version"] != version || status["assets_ready"] != (version != "") || len(w.Result().Cookies()) != 0 {
			t.Fatal("unsafe public setting", status)
		}
	}
	portal("unknown", "")
	expect(call("POST", setting, enable, false), 401)
	login := call("POST", "/api/v1/media/admin/elevate", "token="+url.QueryEscape(secret), false)
	expect(login, 200)
	cookies = login.Result().Cookies()
	expect(call("POST", setting, enable, true), 403)
	if _, err = p.control.Promote(t.Context(), "Master", host, 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	expect(call("POST", setting, enable, false), 403)
	expect(call("POST", setting, enable, true), 409)
	portal("off", "")
	for _, bad := range []string{"{}", `{"enabled":1,"revision":0}`, `{"enabled":true,"revision":0,"admin":true}`} {
		expect(call("POST", setting, bad, true), 400)
	}
	folder := filepath.Join(temp, "festival")
	if err = os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(folder, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pack := festivalManifest{Version: 2, Files: map[string]string{}}
	for name := range festivalTypes {
		write(name, []byte(name))
		pack.Files[name] = digestHex([]byte(name))
	}
	manifest, _ := json.Marshal(pack)
	write("manifest.json", manifest)
	asset := "/static/festival/spring.wasm?v=" + pack.Files["spring.wasm"][:16]
	expect(call("GET", asset, "", false), 404)
	results := make(chan int, 2)
	start := time.Now()
	for range 2 {
		go func() { results <- call("POST", setting, enable, true).Code }()
	}
	for time.Since(start) < 2*time.Second {
		w := call("GET", setting, "", false)
		if strings.Contains(w.Body.String(), `"preparing":true`) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	portal("preparing", "")
	expect(call("GET", asset, "", false), 404)
	statuses := []int{<-results, <-results}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{200, 409}) {
		t.Fatal("concurrent save", statuses)
	}
	if time.Since(start) < festivalPreparation {
		t.Fatal("enabled before the previous off lease expired")
	}
	portal("on", digestHex(manifest))
	expect(call("POST", setting, `{"enabled":true,"revision":1}`, true), 200)
	for _, theme := range []string{"christmas", "ice", "spring", "courtyard"} {
		for ext, mime := range map[string]string{".wasm": "application/wasm", ".webp": "image/webp"} {
			file := theme + ext
			hash := pack.Files[file]
			if len(hash) != 64 {
				t.Fatal("missing scene asset", file)
			}
			path := "/static/festival/" + file + "?v=" + hash[:16]
			w := call("GET", path, "", false)
			if w.Code != 200 || w.Header().Get("Content-Type") != mime || w.Body.String() != file {
				t.Fatal("unexpected scene asset", file, w.Code)
			}
			expect(call("GET", path+"0", "", false), 404)
		}
	}
	// Simulate opening a pre-upgrade data root with an acknowledged choice,
	// its matching SQLite audit and no checkpoint yet.
	legacyChoice, err := os.ReadFile(filepath.Join(root, festivalStateFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, festivalCheckpoint)); err != nil {
		t.Fatal(err)
	}
	fresh := &Public{settings: cfg, control: p.control, static: p.static}
	if v, _ := fresh.festivalStatus(t.Context(), true); !v.Effective || v.Revision != 1 {
		t.Fatal("restart", v)
	}
	if b, err := os.ReadFile(filepath.Join(root, festivalStateFile)); err != nil || !slices.Equal(b, legacyChoice) {
		t.Fatal("legacy choice was modified", err)
	}
	write("christmas.wasm", []byte("damaged"))
	portal("on", "")
	expect(call("GET", asset, "", false), 404)
	if v, _ := p.festivalStatus(t.Context(), true); !v.Enabled || v.AssetsReady || v.Reason == "" {
		t.Fatal(v)
	}
	write("christmas.wasm", []byte("christmas.wasm"))
	portal("on", digestHex(manifest))
	legacy := pack
	legacy.Version = 1
	oldPack, _ := json.Marshal(legacy)
	write("manifest.json", oldPack)
	portal("on", "")
	expect(call("GET", asset, "", false), 404)
	write("manifest.json", []byte("{}"))
	expect(call("POST", setting, disable, true), 200)
	portal("off", "")
	if err = os.WriteFile(filepath.Join(root, festivalStateFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	portal("unknown", "")
	expect(call("POST", setting, enable, true), 503)
	var pending, succeeded, failed int
	err = db.Database().QueryRow(`SELECT sum(result='pending'), sum(result='success'), sum(result='failed')
		FROM admin_audit_log WHERE action='festival_renderer_change' AND length(session_id_hash)>0`).Scan(&pending, &succeeded, &failed)
	if err != nil || succeeded != 3 || failed != 3 || pending != succeeded+failed {
		t.Fatal("missing actor or unpaired renderer audit events", pending, succeeded, failed, err)
	}
	for _, file := range []string{festivalStateFile, festivalCheckpoint} {
		if err := os.Remove(filepath.Join(root, file)); err != nil {
			t.Fatal(err)
		}
	}
	afterLoss := &Public{settings: cfg, control: p.control, static: p.static}
	if v, _ := afterLoss.festivalStatus(t.Context(), true); v.Trusted || v.Effective {
		t.Fatal("missing legacy settings mistaken for a new installation", v)
	}
	expect(call("POST", "/api/v1/media/admin/logout", "", true), 200)
	expect(call("POST", setting, enable, true), 401)
	cookies = []*http.Cookie{{Name: "__Host-karaoke_session", Value: strings.Repeat("p", 43)}, {Name: "__Host-karaoke_csrf", Value: strings.Repeat("q", 32)}}
	expect(call("POST", setting, enable, true), 401)
	if err = storeFestivalChoice(filepath.Join(root, "absent"), festivalChoice{true, 1, time.Now().UTC().Format(time.RFC3339Nano)}); err == nil {
		t.Fatal("reported success for absent dir")
	}
}
