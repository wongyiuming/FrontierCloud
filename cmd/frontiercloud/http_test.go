package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/recording"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/security"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	sqlitestore "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	contracts "github.com/wongyiuming/FrontierCloud-Gin-Plain/protocol"
)

func nativeHTTPFixture(t *testing.T) *gin.Engine {
	return nativeHTTPFixtureMode(t, config.DeploymentBusiness)
}
func nativeHTTPFixtureMode(t *testing.T, mode string) *gin.Engine {
	router, _ := nativeHTTPFixtureModeAndControl(t, mode)
	return router
}

func nativeHTTPFixtureModeAndControl(t *testing.T, mode string) (*gin.Engine, *node.Service) {
	router, control, _, _ := nativeHTTPFixtureServices(t, mode)
	return router, control
}

func nativeHTTPFixtureServices(t *testing.T, mode string) (*gin.Engine, *node.Service, *sqlitestore.Store, *node.Identity) {
	t.Helper()
	return nativeHTTPFixtureTransport(t, mode, mode == config.DeploymentStorage)
}

func nativeHTTPFixtureTransport(t *testing.T, mode string, tlsEnabled bool) (*gin.Engine, *node.Service, *sqlitestore.Store, *node.Identity) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	settings, err := config.LoadFrom(func(key string) string {
		switch key {
		case "DATA_ROOT":
			return dir
		case "STATIC_ROOT":
			p, _ := filepath.Abs("../../static")
			return p
		case "SECRETS_DIR":
			return filepath.Join(dir, "secrets")
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	settings.NginxMedia = false
	settings.DeploymentMode = mode
	settings.TLSEnabled = tlsEnabled
	if tlsEnabled && mode == config.DeploymentBusiness {
		settings.MasterResourceOrigin = "https://resource.test"
	}
	for _, name := range []string{"media/music/artist", "media/vido", "media/lyrics", "recordings", "secrets"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, contents := range map[string]string{"secrets/admin_key": "native-fixture-key", "secrets/metrics_token": "metrics-fixture-key", "media/music/artist/test.mp3": "native-media-bytes"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sqlitestore.Open(filepath.Join(dir, "native.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	identity, err := node.Initialize(ctx, db.Nodes(), settings.SecretsDirectory)
	if err != nil {
		t.Fatal(err)
	}
	mediaService, err := media.New(filepath.Join(dir, "media"), db.Media(), identity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mediaService.Close() })
	transport := node.NewTransport()
	t.Cleanup(func() { transport.Close() })
	control := node.NewService(db.Nodes(), identity, transport)
	root, err := os.OpenRoot(filepath.Join(dir, "recordings"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	control.ConfigureVolumes(db.Pool(), mediaService, root)
	mediaService.ConfigureCluster(db.Nodes(), db.Pool(), control)
	storage, err := recording.New(root, db.Recordings(), db.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	manager := recording.NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), control, storage)
	policy, err := security.New(settings, db.Security())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { policy.Close() })
	if err = policy.Publish(ctx, true); err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	t.Cleanup(func() { cache.Close() })
	resolver, err := network.New(settings.TrustedProxyNetworks)
	if err != nil {
		t.Fatal(err)
	}
	router, closeHTTP, err := newRuntimeHTTP(settings, runtimeHTTP{Database: db, Identity: identity, Media: mediaService, Control: control, Recordings: storage, Manager: manager, Security: policy, Redis: cache, Resolver: resolver})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closeHTTP(); err != nil {
			t.Error(err)
		}
	})
	return router, control, db, identity
}

var namedPathParameter = regexp.MustCompile(`\{[^{}]+\}`)

func TestPublicHTTPSRouteMissesDoNotBan(t *testing.T) {
	router, _, db, _ := nativeHTTPFixtureTransport(t, config.DeploymentBusiness, true)
	const client = "198.51.100.23"
	const catalog = "/api/v1/media/catalog/categories?media_type=music"
	const stream = "/api/v1/media/stream?file_path=music/artist/test.mp3"
	edge := &net.UnixAddr{Net: "unix", Name: network.BuiltinEdgeSocket}
	ctx := context.WithValue(context.Background(), http.LocalAddrContextKey, edge)
	request := func(method, path string, want int) string {
		t.Helper()
		// The TLS edge forwards plaintext to Web.
		r := httptest.NewRequestWithContext(ctx, method, "http://example.org"+path, nil)
		r.RemoteAddr = "@"
		r.Header.Set("X-Real-IP", client)
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d, want %d", method, path, w.Code, want)
		}
		return w.Body.String()
	}
	request("POST", "/api/v1/media/retired", 404)
	for range 5 {
		request("GET", "/missing", 404)
	}
	if strings.Contains(request("GET", catalog, 401), `"entries"`) {
		t.Fatal("unexpected anonymous catalog")
	}
	for range 8 {
		request("POST", catalog, 405)
	}
	if request("GET", stream, 401) == "native-media-bytes" {
		t.Fatal("anonymous media served after route misses")
	}
	request("GET", "/docs", 401)
	var strikes int
	if err := db.Database().QueryRow("SELECT COUNT(*) FROM ip_security_audit_log WHERE ip_address=?", client).Scan(&strikes); err != nil || strikes != 0 {
		t.Fatalf("route misses recorded as violations: %d, %v", strikes, err)
	}
	if _, err := db.Security().SetIPPolicy(context.Background(), client, "reban", "manual", store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	request("GET", catalog, 403)
	request("GET", stream, 403)
	request("GET", "/missing", 403)
}

func TestProductionHTTPHasNoOnlineUpgradeRoutes(t *testing.T) {
	router := nativeHTTPFixture(t)
	for _, route := range router.Routes() {
		if strings.HasPrefix(route.Path, "/api/v1/media/admin/nodes/release") || strings.HasPrefix(route.Path, "/internal/v1/cluster-update") {
			t.Fatal("retired online upgrade route registered", route)
		}
	}
	client := 1
	for _, endpoint := range []string{"/api/v1/media/admin/nodes/release", "/api/v1/media/admin/nodes/release/history", "/api/v1/media/admin/nodes/release/upgrade", "/api/v1/media/admin/nodes/release/rollback", "/internal/v1/cluster-update/start", "/internal/v1/cluster-update/status"} {
		for _, method := range []string{"GET", "POST"} {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(method, endpoint, strings.NewReader(`{}`))
			// Independent clients avoid the real repeated-404 scanner defense;
			// this test verifies route removal without disabling that defense.
			request.RemoteAddr = fmt.Sprintf("192.0.2.%d:12345", client)
			client++
			router.ServeHTTP(response, request)
			if response.Code != 404 {
				t.Fatal("retired online upgrade route reachable", method, endpoint, response.Code)
			}
		}
	}
}

func TestRuntimeDoesNotRegisterRetiredNodeOperations(t *testing.T) {
	for _, mode := range []string{config.DeploymentBusiness, config.DeploymentStorage} {
		t.Run(mode, func(t *testing.T) {
			router := nativeHTTPFixtureMode(t, mode)
			for _, route := range router.Routes() {
				for _, prefix := range []string{"/api/v1/media/admin/nodes/migration", "/internal/v1/resource-migration", "/internal/v1/backup/"} {
					if strings.HasPrefix(route.Path, prefix) {
						t.Fatal("retired operation route registered", route)
					}
				}
			}
		})
	}
}

func pathShape(path string) string {
	parts := strings.Split(path, "/")
	for i, v := range parts {
		if strings.HasPrefix(v, ":") || strings.HasPrefix(v, "*") {
			parts[i] = "{}"
		}
	}
	return namedPathParameter.ReplaceAllString(strings.Join(parts, "/"), "{}")
}
func TestProductionHTTPRegistrationCoversEffectiveReferenceInventory(t *testing.T) {
	router := nativeHTTPFixture(t)
	available := map[string]bool{}
	for _, r := range router.Routes() {
		available[r.Method+" "+pathShape(r.Path)] = true
	}
	if available["POST /internal/v1/certificate"] {
		t.Fatal("storage certificate endpoint exposed on business deployment")
	}
	storageRouter := nativeHTTPFixtureMode(t, config.DeploymentStorage)
	storageCertificate := false
	for _, r := range storageRouter.Routes() {
		available[r.Method+" "+pathShape(r.Path)] = true
		if r.Method == "POST" && r.Path == "/internal/v1/certificate" {
			storageCertificate = true
		}
	}
	if !storageCertificate {
		t.Fatal("native storage certificate endpoint missing")
	}
	b, err := os.ReadFile("../../protocol/v2/http-routes.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Path    string
		Methods []string
	}
	if err = json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	tls, _, _, _ := nativeHTTPFixtureTransport(t, config.DeploymentBusiness, true)
	for _, r := range tls.Routes() {
		available[r.Method+" "+pathShape(r.Path)] = true
	}
	inventory := map[string]bool{}
	for _, r := range rows {
		for _, method := range r.Methods {
			inventory[method+" "+pathShape(r.Path)] = true
			if !available[method+" "+pathShape(r.Path)] {
				t.Errorf("missing effective route: %s %s", method, r.Path)
			}
		}
	}
	for route := range available {
		if !inventory[route] {
			t.Errorf("unlisted: %s", route)
		}
	}
	var schema struct{ Paths map[string]map[string]any }
	if err = json.Unmarshal(contracts.OpenAPI, &schema); err != nil {
		t.Fatal(err)
	}
	for path, operations := range schema.Paths {
		for method := range operations {
			if !available[strings.ToUpper(method)+" "+pathShape(path)] {
				t.Errorf("published schema has no native implementation: %s %s", method, path)
			}
		}
	}
	// New Admin operations must be discoverable as well as implemented;
	// contract-to-router coverage alone misses undocumented live endpoints.
	for _, method := range []string{"GET", "POST"} {
		path := "/api/v1/media/admin/priority-order"
		if !available[method+" "+path] || !inventory[method+" "+path] || schema.Paths[path][strings.ToLower(method)] == nil {
			t.Fatal("priority operation missing from router or published contracts", method)
		}
	}
}

func TestProductionHTTPWiringEnforcesPublicAndOperationalAuthentication(t *testing.T) {
	router := nativeHTTPFixture(t)
	for _, tc := range []struct {
		path     string
		status   int
		contains string
	}{
		{"/health/live", 200, "healthy"},
		{"/api/v1/media/catalog/categories?media_type=music", 401, "detail"},
		{"/api/v1/media/stream?file_path=music/artist/test.mp3", 401, "detail"},
		{"/docs", 401, ""}, {"/redoc", 401, ""}, {"/openapi.json", 401, ""}, {"/metrics", 404, ""},
	} {
		r := httptest.NewRequest("GET", "http://localhost"+tc.path, nil)
		r.RemoteAddr = "127.0.0.1:3456"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
			t.Fatalf("%s HTTP %d: %s", tc.path, w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest("GET", "http://localhost/metrics", nil)
	r.Header.Set("Authorization", "Bearer metrics-fixture-key")
	r.RemoteAddr = "127.0.0.1:3456"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "frontiercloud_http_requests_total") {
		t.Fatal(w.Code, w.Body.String())
	}
}
