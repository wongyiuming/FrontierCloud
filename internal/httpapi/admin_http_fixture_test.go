package httpapi

import (
	"context"
	"crypto/tls"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/admin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	sqlitestore "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Only the transient cache is in memory. Login, CSRF, node authority, audit,
// reservations, checksums and source identities use the real Gin/SQL services.
type adminHTTPTestCache struct {
	mu       sync.Mutex
	sessions map[string]map[string]string
	attempts map[string]int64
}

func (c *adminHTTPTestCache) ReserveAttempt(_ context.Context, key string, _ int) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.attempts[key]++
	return c.attempts[key], nil
}
func (c *adminHTTPTestCache) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, key)
	delete(c.attempts, key)
	return nil
}
func (c *adminHTTPTestCache) TakeTemporary(context.Context, string) (string, error) { return "", nil }
func (c *adminHTTPTestCache) PutTemporary(context.Context, string, string, string, string, int) (bool, error) {
	return false, errors.New("unsupported test operation")
}
func (c *adminHTTPTestCache) SaveSession(_ context.Context, key string, value map[string]string, _ int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions[key] = value
	return nil
}
func (c *adminHTTPTestCache) Session(_ context.Context, key string) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := map[string]string{}
	for k, v := range c.sessions[key] {
		result[k] = v
	}
	return result, nil
}
func (c *adminHTTPTestCache) Refresh(_ context.Context, key string, _ int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessions[key] != nil, nil
}
func (c *adminHTTPTestCache) RotationLock(context.Context, string, int) (bool, error) {
	return false, errors.New("unsupported test operation")
}
func (c *adminHTTPTestCache) RotationUnlock(context.Context, string) error {
	return errors.New("unsupported test operation")
}
func (c *adminHTTPTestCache) ReplaceSessions(context.Context, string, string, string, int) error {
	return errors.New("unsupported test operation")
}

type adminHTTPFixture struct {
	router  *gin.Engine
	db      *sqlitestore.Store
	public  *Public
	admin   *Admin
	cookies map[string]*http.Cookie
}

func newAdminHTTP(t *testing.T, role string) *adminHTTPFixture {
	t.Helper()
	router, db, dir, p := publicFixture(t, false)
	cfg := p.settings
	cfg.TLSEnabled = true
	cfg.PublicOrigin = "https://master.example"
	cfg.AdminOrigin = cfg.PublicOrigin
	cfg.SecretsDirectory = filepath.Join(dir, "secrets")
	p.settings = cfg
	if err := p.control.ConfigurePublicOrigin(cfg.PublicOrigin); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if role == "Master" {
		if _, err := db.Nodes().PromoteIdentity(ctx, store.NodePromotion{Role: "Master", Endpoint: cfg.PublicOrigin, Allocation: 20 * store.GiB, PhysicalFree: 20 * store.GiB}, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
	}
	if role == "Follower" {
		if _, err := db.Database().Exec("UPDATE node_identity SET role='Follower' WHERE singleton=1"); err != nil {
			t.Fatal(err)
		}
	}
	p.media.ConfigureCluster(db.Nodes(), db.Pool(), nil)
	if err := os.WriteFile(filepath.Join(cfg.SecretsDirectory, "admin_key"), []byte("admin-http-test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	identity, err := node.OpenExisting(ctx, db.Nodes(), cfg.SecretsDirectory)
	if err != nil {
		t.Fatal(err)
	}
	cache := &adminHTTPTestCache{sessions: map[string]map[string]string{}, attempts: map[string]int64{}}
	auth, err := admin.New(cfg, cache, db.Admin())
	if err != nil {
		t.Fatal(err)
	}
	a, err := RegisterAdmin(router, cfg, auth, p, identity)
	if err != nil {
		t.Fatal(err)
	}
	f := &adminHTTPFixture{router: router, db: db, public: p, admin: a, cookies: map[string]*http.Cookie{}}
	w := f.call("POST", "/api/v1/media/admin/elevate", "token=admin-http-test-key", true, false, true)
	if w.Code != 200 {
		t.Fatal("actual Admin login", w.Code, w.Body.String())
	}
	return f
}
func (f *adminHTTPFixture) call(method, target, body string, authenticated, csrf, secure bool) *httptest.ResponseRecorder {
	return f.callWithHeaders(method, target, body, authenticated, csrf, secure, nil)
}

func (f *adminHTTPFixture) callWithHeaders(method, target, body string, authenticated, csrf, secure bool, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://master.example"+target, strings.NewReader(body))
	for name, values := range headers {
		r.Header[name] = values
	}
	r.RemoteAddr = "198.51.100.20:12345"
	if secure {
		r.TLS = &tls.ConnectionState{}
	} else {
		r.TLS = nil
		r.URL.Scheme = "http"
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if strings.HasSuffix(target, "/elevate") {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	r.Header.Set("Origin", "https://master.example")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if authenticated {
		for _, cookie := range f.cookies {
			r.AddCookie(cookie)
		}
	}
	if csrf && f.cookies[f.admin.settings.CSRFCookieName()] != nil {
		r.Header.Set("X-CSRF-Token", f.cookies[f.admin.settings.CSRFCookieName()].Value)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	for _, cookie := range w.Result().Cookies() {
		f.cookies[cookie.Name] = cookie
	}
	return w
}
