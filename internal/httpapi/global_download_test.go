package httpapi

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/admin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
)

func TestAdminDownloadRedisRequiresSessionAndBoundPlan(t *testing.T) {
	redisURL := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("disposable Redis integration URL not configured")
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	defer client.Close()
	ctx := context.Background()
	router, db, dir, public := publicFixture(t, false)
	cfg := public.settings
	cfg.TLSEnabled = true
	cfg.AdminOrigin = "https://download-master.test"
	cfg.SecretsDirectory = filepath.Join(dir, "secrets")
	key := "download-admin-fixture-key"
	if err := os.WriteFile(filepath.Join(cfg.SecretsDirectory, "admin_key"), []byte(key), 0600); err != nil {
		t.Fatal(err)
	}
	identity, err := node.Initialize(ctx, db.Nodes(), cfg.SecretsDirectory)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := admin.New(cfg, admin.NewRedisCache(client), db.Admin())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RegisterAdmin(router, cfg, auth, public, identity); err != nil {
		t.Fatal(err)
	}
	cookies := []*http.Cookie{}
	perform := func(method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://download-master.test"+target, strings.NewReader(body))
		r.TLS = &tls.ConnectionState{}
		if body != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	const base = "/api/v1/media/admin"
	for _, route := range []struct{ method, path string }{
		{"POST", "/download/plan"},
		{"GET", "/download/bytes"},
		{"HEAD", "/download/bytes"},
	} {
		if w := perform(route.method, base+route.path, ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s: %d", route.method, route.path, w.Code)
		}
	}
	w := perform("POST", base+"/elevate", "token="+url.QueryEscape(key))
	if w.Code != http.StatusOK {
		t.Fatalf("elevate: %d", w.Code)
	}
	cookies = w.Result().Cookies()
	if w = perform("GET", base+"/download?paths=%5B%5D", ""); w.Code != http.StatusNotFound {
		t.Fatalf("retired download route returned %d", w.Code)
	}
	if w = perform("GET", base+"/download/bytes", ""); w.Code < 400 ||
		w.Header().Get("Content-Disposition") != "" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("download without a valid plan: %d", w.Code)
	}
}
