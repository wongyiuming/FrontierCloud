package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/admin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/diagnostics"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/sitecontrol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	storeSQLite "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeAdminRedisPromotionPairConfigurationRevocationAndReinitialize(t *testing.T) {
	redisURL := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("requires isolated Redis")
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(opts)
	defer cache.Close()
	ctx := context.Background()
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	type site struct {
		perform func(string, string, string, bool, bool) *httptest.ResponseRecorder
		control *node.Service
		id      string
		db      *storeSQLite.Store
		root    string
	}
	create := func(origin string) site {
		router, db, dir, p, control := clusterFixture(t, origin, transport, true)
		cfg := p.settings
		cfg.TLSEnabled = true
		cfg.SecretsDirectory = filepath.Join(dir, "secrets")
		key := "node-admin-fixture-key"
		if err := os.WriteFile(filepath.Join(cfg.SecretsDirectory, "admin_key"), []byte(key), 0600); err != nil {
			t.Fatal(err)
		}
		identity, err := node.Initialize(ctx, db.Nodes(), cfg.SecretsDirectory)
		if err != nil {
			t.Fatal(err)
		}
		auth, err := admin.New(cfg, admin.NewRedisCache(cache), db.Admin())
		if err != nil {
			t.Fatal(err)
		}
		a, err := RegisterAdmin(router, cfg, auth, p, identity)
		if err != nil {
			t.Fatal(err)
		}
		RegisterAdminNodes(router, a, control)
		RegisterOperational(router, a)
		diagnosticResolver, _ := network.New(cfg.TrustedProxyNetworks)
		// Exercise the active diagnostic contract at a fixed historical time;
		// the production endpoint deliberately retires on 2026-10-15.
		registerPlaybackDiagnostics(router, cfg, diagnosticResolver, control, a, diagnostics.New(), func() int64 { return 1790800000 })
		siteService, err := sitecontrol.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { siteService.Close() })
		RegisterSiteAdmin(router, a, siteService)
		cookies := map[string]*http.Cookie{}
		perform := func(method, path, body string, csrf, secure bool) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, origin+"/api/v1/media/admin"+path, strings.NewReader(body))
			if secure {
				r.TLS = &tls.ConnectionState{}
			} else {
				r.TLS = nil
				r.URL.Scheme = "http"
				r.RemoteAddr = "127.0.0.1:123"
			}
			r.Header.Set("Content-Type", "application/json")
			if path == "/elevate" {
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			for _, cookie := range cookies {
				r.AddCookie(cookie)
			}
			if csrf && cookies[cfg.CSRFCookieName()] != nil {
				r.Header.Set("X-CSRF-Token", cookies[cfg.CSRFCookieName()].Value)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			for _, cookie := range w.Result().Cookies() {
				cookies[cookie.Name] = cookie
			}
			return w
		}
		if w := perform("GET", "/nodes", "", false, true); w.Code != 401 {
			t.Fatal("anonymous nodes", w.Code)
		}
		if w := perform("GET", "/nodes/observability", "", false, true); w.Code != 401 {
			t.Fatal("anonymous observations", w.Code)
		}
		if w := perform("GET", "/nodes/public-routing", "", false, true); w.Code != 401 {
			t.Fatal("anonymous public routing", w.Code)
		}
		if w := perform("POST", "/nodes/public-routing/candidates/invalid/check", `{}`, false, true); w.Code != 401 {
			t.Fatal("anonymous candidate check", w.Code)
		}
		if w := perform("POST", "/nodes/public-routing/select", `{"member_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","generation":1}`, false, true); w.Code != 401 {
			t.Fatal("anonymous ingress selection", w.Code)
		}
		if w := perform("GET", "/playback-continuity-diagnostics", "", false, true); w.Code != 401 {
			t.Fatal("anonymous diagnostics", w.Code)
		}
		for _, path := range []string{"/docs", "/redoc", "/openapi.json"} {
			w := request(router, "GET", origin+path, "")
			if w.Code != 401 {
				t.Fatal("anonymous documentation", path, w.Code)
			}
		}
		if w := perform("GET", "/nodes/release", "", false, true); w.Code != 404 {
			t.Fatal("retired release status", w.Code)
		}
		if w := perform("POST", "/elevate", "token="+url.QueryEscape(key), false, true); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := perform("POST", "/nodes/member/certificate", `{"action":"download"}`, false, true); w.Code != 403 {
			t.Fatal("certificate download without CSRF", w.Code)
		}
		if w := perform("POST", "/nodes/public-routing/candidates/invalid/check", `{}`, false, true); w.Code != 403 {
			t.Fatal("candidate check without CSRF", w.Code)
		}
		if w := perform("POST", "/nodes/public-routing/candidates/invalid/check", `{}`, true, true); w.Code != 409 {
			t.Fatal("invalid candidate check", w.Code)
		}
		if w := perform("POST", "/nodes/public-routing/select", `{"member_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","generation":1}`, false, true); w.Code != 403 {
			t.Fatal("ingress selection without CSRF", w.Code)
		}
		if w := perform("POST", "/nodes/public-routing/select", `{"member_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","generation":1}`, true, true); w.Code != 409 {
			t.Fatal("closed selection gate", w.Code)
		}
		for _, path := range []string{"/docs", "/redoc", "/openapi.json"} {
			r := httptest.NewRequest("GET", origin+path, nil)
			for _, cookie := range cookies {
				r.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code != 200 || !strings.Contains(w.Body.String(), "/openapi.json") && path != "/openapi.json" {
				t.Fatal(path, w.Code, w.Body.String())
			}
			// Additional directives (no-cache, max-age=0) must not invalidate
			// the no-store contract used by authenticated nonce HTML.
			noStoreDirective := false
			for _, directive := range strings.Split(w.Header().Get("Cache-Control"), ",") {
				if strings.EqualFold(strings.TrimSpace(directive), "no-store") {
					noStoreDirective = true
				}
			}
			if !noStoreDirective {
				t.Fatal("documentation cacheable", path)
			}
			if path == "/openapi.json" {
				var schema map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &schema); err != nil {
					t.Fatal(err)
				}
				if schema["openapi"] != "3.1.0" || len(schema["paths"].(map[string]any)) < 80 {
					t.Fatal("incomplete schema")
				}
				components := schema["components"].(map[string]any)["schemas"].(map[string]any)
				if components["Promotion"] == nil || components["AuthPayload"] == nil {
					t.Fatal("typed API schemas missing")
				}
			}
		}
		if w := request(router, "POST", origin+"/api/v1/media/playback-continuity-diagnostics", `{"diagnostic_id":"admin-case","stage":"pause","sample":{"cookie":"private","paused":true}}`); w.Code != 202 {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := perform("GET", "/playback-continuity-diagnostics", "", false, true); w.Code != 200 || !strings.Contains(w.Body.String(), "admin-case") || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := perform("DELETE", "/playback-continuity-diagnostics", "", false, true); w.Code != 403 {
			t.Fatal("missing diagnostic clear CSRF", w.Code)
		}
		if w := perform("DELETE", "/playback-continuity-diagnostics", "", true, true); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := perform("GET", "/playback-continuity-diagnostics", "", false, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"reports":[]`) {
			t.Fatal("diagnostic clear ineffective", w.Code, w.Body.String())
		}
		return site{perform, control, identity.ID, db, dir}
	}
	m := create("https://admin-master.test")
	f := create("https://admin-follower.test")
	check := func(w *httptest.ResponseRecorder, code int) map[string]any {
		t.Helper()
		if w.Code != code {
			t.Fatalf("HTTP %d want %d: %s", w.Code, code, w.Body.String())
		}
		var value map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	masterBody := `{"role":"Master","endpoint":"https://admin-master.test","local_capacity_gib":5}`
	check(m.perform("POST", "/site/maintenance", `{"enabled":true}`, false, true), 403)
	check(m.perform("POST", "/site/maintenance", `{"enabled":true}`, true, false), 403)
	check(m.perform("POST", "/site/maintenance", `{}`, true, true), 422)
	if _, err = m.db.Database().Exec("CREATE TRIGGER site_intent_failure BEFORE INSERT ON admin_audit_log WHEN NEW.action='maintenance_change' AND NEW.result='pending' BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	check(m.perform("POST", "/site/maintenance", `{"enabled":true}`, true, true), 500)
	if _, err = os.Stat(filepath.Join(m.root, sitecontrol.Manual)); !os.IsNotExist(err) {
		t.Fatal("failed audit changed site flags", err)
	}
	if _, err = m.db.Database().Exec("DROP TRIGGER site_intent_failure"); err != nil {
		t.Fatal(err)
	}
	if value := check(m.perform("POST", "/site/maintenance", `{"enabled":true}`, true, true), 200); value["maintenance"] != true || value["source"] != "manual" {
		t.Fatal(value)
	}
	if value := check(m.perform("POST", "/site/maintenance", `{"enabled":false}`, true, true), 200); value["maintenance"] != false || value["force_open"] != false || value["release"] != nil {
		t.Fatal("site still depends on retired updater", value)
	}
	check(m.perform("POST", "/nodes/promote", masterBody, false, true), 403)
	check(m.perform("POST", "/nodes/promote", masterBody, true, false), 403)
	check(m.perform("POST", "/nodes/promote", masterBody, true, true), 200)
	if value := check(m.perform("GET", "/status", "", false, true), 200); value["node_role"] != "Master" {
		t.Fatal("stale startup role", value)
	}
	check(f.perform("POST", "/nodes/promote", `{"role":"Follower","endpoint":"https://admin-follower.test"}`, true, true), 422)
	if err := f.control.InitializeStorage(ctx, "https://admin-follower.test"); err != nil {
		t.Fatal(err)
	}
	check(m.perform("POST", "/nodes/promote", masterBody, true, true), 409)
	pack, err := f.control.CreatePair(ctx, store.NodeAudit{Actor: "local-storage-test"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"package": pack})
	relation := check(m.perform("POST", "/nodes/pair", string(body), true, true), 200)["relationship_id"].(string)
	if status := check(f.perform("GET", "/status", "", false, true), 200); status["master_url"] != "https://admin-master.test" {
		t.Fatal("Follower Admin lost Master navigation", status)
	}
	for _, endpoint := range []string{"/nodes/release", "/nodes/release/history", "/nodes/release/upgrade", "/nodes/release/rollback"} {
		for _, perform := range []func(string, string, string, bool, bool) *httptest.ResponseRecorder{m.perform, f.perform} {
			for _, method := range []string{"GET", "POST"} {
				for _, authenticated := range []bool{false, true} {
					w := perform(method, endpoint, `{}`, authenticated, true)
					if w.Code != 404 {
						t.Fatal("retired release route reachable", method, endpoint, w.Code)
					}
				}
			}
		}
	}
	masterRelation, err := m.db.Nodes().Relationship(ctx, relation)
	if err != nil {
		t.Fatal(err)
	}
	followerRelation, err := f.db.Nodes().Relationship(ctx, relation)
	if err != nil {
		t.Fatal(err)
	}
	// Retired signed update RPCs must stay absent in both directions. A valid
	// storage relationship grants file operations, never updater authority.
	for _, path := range []string{"/internal/v1/cluster-update/status", "/internal/v1/cluster-update/start"} {
		for _, direction := range []struct {
			control  *node.Service
			relation store.Relationship
		}{{m.control, masterRelation}, {f.control, followerRelation}} {
			if _, callErr := direction.control.Call(ctx, direction.relation, path, map[string]any{"target_sha": strings.Repeat("c", 40), "mode": "upgrade"}); callErr == nil || !strings.HasPrefix(callErr.Error(), "control status 404:") {
				t.Fatal("retired updater RPC reachable", path, callErr)
			}
		}
	}
	// The legacy mode endpoint cannot commit a changed route ahead of peer
	// application.  No-op requests remain compatible with older clients.
	check(m.perform("POST", "/nodes/"+relation+"/mode", `{"mode":"`+masterRelation.Mode+`"}`, true, true), 200)
	otherMode := "Direct"
	if masterRelation.Mode == otherMode {
		otherMode = "Relay"
	}
	check(m.perform("POST", "/nodes/"+relation+"/mode", `{"mode":"`+otherMode+`"}`, true, true), 409)
	unchanged, err := m.db.Nodes().Relationship(ctx, relation)
	if err != nil || unchanged.Mode != masterRelation.Mode {
		t.Fatal("legacy endpoint changed the route without peer acknowledgment", unchanged, err)
	}
	check(m.perform("POST", "/nodes/"+relation+"/resources", `{"storage_enabled":true,"storage_capacity_gib":2,"backup_enabled":true}`, true, true), 400)
	check(m.perform("POST", "/nodes/"+relation+"/resources", `{"storage_enabled":true,"storage_capacity_gib":2}`, true, true), 200)
	row, err := m.control.IdentityState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	routing := check(m.perform("GET", "/nodes/public-routing", "", false, true), 200)
	ingress := routing["ingress"].(map[string]any)
	if ingress["node_id"] != row.ID || ingress["public_origin"] != "https://admin-master.test" {
		t.Fatal("default ingress", ingress)
	}
	policyPath := "/nodes/public-routing/transport/" + row.ID
	check(m.perform("POST", policyPath, `{"configured_transport":"Relay","revision":0}`, false, true), 403)
	check(m.perform("POST", policyPath, `{"configured_transport":"Relay","revision":0}`, true, false), 403)
	policy := check(m.perform("POST", policyPath, `{"configured_transport":"Relay","revision":0}`, true, true), 200)
	if policy["configured_transport"] != "Relay" || policy["effective_transport"] != "Local" || policy["state"] != "retained" {
		t.Fatal("retained Master policy", policy)
	}
	check(m.perform("POST", policyPath, `{"configured_transport":"Direct","revision":0}`, true, true), 409)
	check(m.perform("POST", "/nodes/"+row.ID+"/resources", `{"storage_enabled":false,"storage_capacity_gib":0}`, true, true), 409)
	status := check(m.perform("GET", "/nodes", "", false, true), 200)
	relations := status["relationships"].([]any)
	rel := relations[0].(map[string]any)
	if _, ok := rel["credential"]; ok {
		t.Fatal("credential exposed")
	}
	if _, ok := rel["peer_key"]; ok {
		t.Fatal("key exposed")
	}
	if status["storage_pool"] == nil {
		t.Fatal("missing Master pool")
	}
	if err = m.control.Tick(ctx, masterRelation); err != nil {
		t.Fatal(err)
	}
	observations := check(m.perform("GET", "/nodes/observability", "", false, true), 200)
	if observations["role"] != "Master" || len(observations["members"].([]any)) != 2 {
		t.Fatal("missing authoritative member observations", observations)
	}
	for _, raw := range observations["members"].([]any) {
		member := raw.(map[string]any)
		if member["sync"].(map[string]any)["storage"] != "effective" {
			t.Fatal("heartbeat resource state not observed", member)
		}
		if member["member_kind"] == "MasterLocal" && member["connection"].(map[string]any)["status"] != "local" {
			t.Fatal(member)
		}
	}
	pool := status["storage_pool"].(map[string]any)
	if pool["current_allocated_bytes"] != pool["allocated_bytes"] || pool["project_used_bytes"] != pool["used_bytes"] || pool["physical_total_bytes"].(float64) <= 0 {
		t.Fatal("four capacity facts missing", pool)
	}
	var totalPhysical, totalFree, allocation, used float64
	for _, raw := range pool["members"].([]any) {
		member := raw.(map[string]any)
		if member["member_kind"] == "Auto" {
			continue
		}
		totalPhysical += member["physical_total_bytes"].(float64)
		totalFree += member["physical_free_bytes"].(float64)
		allocation += member["current_allocated_bytes"].(float64)
		used += member["project_used_bytes"].(float64)
	}
	if totalPhysical != pool["physical_total_bytes"] || totalFree != pool["physical_free_bytes"] || allocation != pool["current_allocated_bytes"] || used != pool["project_used_bytes"] {
		t.Fatal("synthetic Auto member changed aggregate capacity", pool)
	}
	followerView := check(f.perform("GET", "/nodes/observability", "", false, true), 200)
	if followerView["role"] != "Follower" || len(followerView["members"].([]any)) != 0 || len(followerView["relationships"].([]any)) != 1 {
		t.Fatal(followerView)
	}
	check(m.perform("POST", "/nodes/reinitialize", `{"confirmation":"wrong"}`, true, true), 409)
	check(m.perform("POST", "/nodes/"+relation+"/revoke", "", true, true), 409)
	// The ordinary Admin shortcut is closed. This existing pairing/reset
	// fixture explicitly exercises the legacy control tombstone underneath it;
	// safe retirement has separate native reconciliation/credential tests.
	if err = m.control.Revoke(ctx, relation, store.NodeAudit{Actor: "test-legacy-control"}); err != nil {
		t.Fatal(err)
	}
	pack, err = f.control.CreatePair(ctx, store.NodeAudit{Actor: "local-storage-test"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(map[string]any{"package": pack})
	check(m.perform("POST", "/nodes/pair", string(body), true, true), 200)
	reset := check(m.perform("POST", "/nodes/reinitialize", `{"confirmation":"`+m.id+`"}`, true, true), 200)
	if reset["role"] != "Standalone" || reset["node_id"] == m.id {
		t.Fatal("identity not rotated", reset)
	}
	if value := check(m.perform("GET", "/status", "", false, true), 200); value["node_role"] != "Standalone" {
		t.Fatal("reset role stale", value)
	}
	if value := check(m.perform("GET", "/nodes/observability", "", false, true), 200); value["role"] != "Standalone" || len(value["members"].([]any)) != 0 {
		t.Fatal("reset observations stale", value)
	}
	if _, err := m.control.SignedIdentity(ctx, strings.Repeat("a", 32)); err != nil {
		t.Fatal("rotated key unavailable", err)
	}
	check(m.perform("POST", "/nodes/reinitialize", `{"confirmation":"`+m.id+`"}`, true, true), 409)
}
