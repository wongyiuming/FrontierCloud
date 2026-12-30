package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/admin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func karaokeSessionHash(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}

func TestKaraokeAccountHTTPRealRedisCaptchaSessionCSRFRevocationAndAdmin(t *testing.T) {
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("disposable Redis not configured")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(opts)
	t.Cleanup(func() { cache.Close() })
	ctx := context.Background()
	// The final denied requests intentionally leave the fixture locked out.
	// Remove only this identity's counters, never the shared global budgets.
	const clientIP = "192.0.2.178"
	keys := []string{
		"karaoke:login-fail:" + karaokeSessionHash(clientIP+":native账号"),
		"karaoke:rate:login:account:" + karaokeSessionHash("native账号"),
	}
	for _, action := range []string{"captcha", "login", "register", "password"} {
		keys = append(keys, "karaoke:rate:"+action+":ip:"+karaokeSessionHash(clientIP))
	}
	for _, account := range []string{"native账号", "other账号", "failure账号"} {
		keys = append(keys, "karaoke:rate:register:account:"+karaokeSessionHash(account))
	}
	t.Cleanup(func() {
		if err := cache.Del(ctx, keys...).Err(); err != nil {
			t.Error(err)
		}
	})
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	router, db, dir, public, master := clusterFixture(t, "https://master.test", transport, false)
	if _, err := master.Promote(ctx, "Master", "https://master.test", 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	cfg := public.settings
	cfg.SecretsDirectory = filepath.Join(dir, "secrets")
	const key = "native-accounts-admin-key"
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
	adminHTTP, err := RegisterAdmin(router, cfg, auth, public, identity)
	if err != nil {
		t.Fatal(err)
	}
	resolver, _ := network.New(nil)
	service := karaoke.New(db.Karaoke(), db.Nodes(), karaoke.NewRedisCache(cache))
	RegisterKaraokeAccounts(router, service, public, adminHTTP, resolver)
	cookies := map[string]*http.Cookie{}
	var flow struct{ CSRF, Step, Secret, QR string }
	const base = "/api/v1/karaoke/account"
	perform := func(method, target, body, kind string, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://master.test"+target, strings.NewReader(body))
		r.RemoteAddr = clientIP + ":9876"
		r.Header.Set("Origin", "https://master.test")
		if kind != "" {
			r.Header.Set("Content-Type", kind)
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		if csrf {
			if c := cookies["__Host-karaoke_csrf"]; c != nil {
				r.Header.Set("X-Karaoke-CSRF", c.Value)
			}
			if c := cookies[cfg.CSRFCookieName()]; c != nil {
				r.Header.Set("X-CSRF-Token", c.Value)
			}
		}
		if target == base+"/register" || target == base+"/login" || target == base+"/verify" || target == base+"/cancel" {
			r.Header.Set("X-Karaoke-CSRF", flow.CSRF)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		for _, c := range w.Result().Cookies() {
			if c.Name == "__Host-karaoke_session" && c.Value != "" {
				keys = append(keys, karaoke.SessionPrefix+karaokeSessionHash(c.Value))
			}
			if c.MaxAge < 0 {
				delete(cookies, c.Name)
			} else {
				cookies[c.Name] = c
			}
		}
		return w
	}
	start := func() {
		t.Helper()
		w := perform("GET", base+"/flow", "", "", false)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &flow) != nil || flow.CSRF == "" || flow.Step != "login" {
			t.Fatal("start flow", w.Code)
		}
	}
	start()
	var secret string
	finish := func(w *httptest.ResponseRecorder) {
		t.Helper()
		var f struct{ Secret, Step, QR string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &f) != nil {
			t.Fatal("password step", w.Code)
		}
		if secret == "" {
			if f.Step != "bind" || !strings.HasPrefix(f.QR, "data:image/png;base64,") || f.Secret == "" {
				t.Fatal("missing first enrollment")
			}
			secret = f.Secret
		} else if f.Step != "verify" || f.QR != "" || f.Secret != "" {
			t.Fatal("existing seed disclosed")
		}
		code, err := totp.GenerateCode(secret, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(gin.H{"code": code})
		reply := perform("POST", base+"/verify", string(body), "application/json", false)
		if reply.Code != 200 || cookies["__Host-karaoke_session"] == nil || !cookies["__Host-karaoke_session"].HttpOnly || cookies["__Host-karaoke_csrf"].HttpOnly {
			t.Fatal("factor completion", reply.Code)
		}
		if f.Step == "bind" && !strings.Contains(reply.Body.String(), "recovery_codes") {
			t.Fatal("missing recovery codes")
		}
		if perform("POST", base+"/verify", string(body), "application/json", false).Code != 401 {
			t.Fatal("challenge replay")
		}
	}
	challenge := func(purpose string) (string, string) {
		w := perform("GET", base+"/captcha?purpose="+purpose, "", "", false)
		var result struct {
			Challenge string `json:"challenge"`
			URL       string `json:"image_url"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("captcha", w.Code)
		}
		keys = append(keys, "karaoke:v3:captcha:"+result.Challenge, "karaoke:v3:captcha:"+result.Challenge+":image")
		image := perform("GET", result.URL, "", "", false)
		if image.Code != 200 || image.Header().Get("Content-Type") != "image/png" || image.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("captcha image", image.Code)
		}
		answer, err := cache.Get(ctx, "karaoke:v3:captcha:"+result.Challenge+":image").Result()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(image.Body.String(), answer) || strings.Contains(image.Body.String(), "<text") {
			t.Fatal("captcha response disclosed answer")
		}
		return result.Challenge, answer
	}
	credential := func(username, password, id, answer string) string {
		body, _ := json.Marshal(gin.H{"username": username, "password": password, "confirm_password": password, "challenge": id, "captcha": answer, "webrtc_addresses": []string{"192.0.2.178", "10.0.0.1"}})
		return string(body)
	}
	w := perform("GET", "/api/v1/karaoke/account/status", "", "", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"available":true`) || !strings.Contains(w.Body.String(), `"authenticated":false`) {
		t.Fatal(w.Code)
	}
	id, answer := challenge("register")
	w = perform("POST", "/api/v1/karaoke/account/register", credential("Ｎａｔｉｖｅ账号", "Q2!remix7Z", id, answer), "application/json", false)
	if w.Code != 200 || cookies["__Host-karaoke_session"] != nil || strings.Contains(w.Body.String(), "scrypt") {
		t.Fatal("registration response", w.Code)
	}
	if perform("GET", base+"/profile", "", "", false).Code != 401 {
		t.Fatal("registration authorized profile")
	}
	w = perform("POST", base+"/login", credential("native账号", "Q2!remix7Z", "", ""), "application/json", false)
	if cookies["__Host-karaoke_session"] != nil || perform("GET", base+"/profile", "", "", false).Code != 401 {
		t.Fatal("password authorized profile")
	}
	finish(w)
	w = perform("GET", base+"/profile", "", "", false)
	var created struct {
		User struct {
			Username string
			ID       string `json:"user_id"`
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.User.Username != "Native账号" || strings.Contains(w.Body.String(), "scrypt") {
		t.Fatal("profile", w.Code)
	}
	w = perform("GET", base+"/status", "", "", false)
	if w.Code != 200 || strings.Contains(w.Body.String(), "username") || strings.Contains(w.Body.String(), "storage_available") || !strings.Contains(w.Body.String(), "scope") {
		t.Fatal("non-minimal public status")
	}
	userid := created.User.ID
	// Move the fixture into a fresh period without needing a wall clock sleep.
	advance := func() {
		t.Helper()
		if _, err := db.Database().Exec("UPDATE public_auth SET last_step=last_step-2 WHERE user_id=?", userid); err != nil {
			t.Fatal(err)
		}
	}
	start()
	keys = append(keys, "karaoke:user-generation:"+userid, "karaoke:rate:password:account:"+karaokeSessionHash(userid))
	var submittedAddresses string
	if err := db.Database().QueryRow("SELECT webrtc_addresses FROM karaoke_audit_log WHERE user_id=? AND action='register' ORDER BY created_at DESC LIMIT 1", userid).Scan(&submittedAddresses); err != nil {
		t.Fatal("read registration audit", err)
	}
	if strings.Contains(submittedAddresses, "192.0.2.178") || strings.Contains(submittedAddresses, "10.0.0.1") {
		t.Fatal("client-supplied WebRTC addresses entered registration audit", submittedAddresses)
	}
	oldToken := cookies["__Host-karaoke_session"].Value
	sessionKey := karaoke.SessionPrefix + karaokeSessionHash(oldToken)
	if ttl, err := cache.TTL(ctx, sessionKey).Result(); err != nil || ttl.Seconds() < float64(karaoke.SessionTTL-10) {
		t.Fatal("session TTL", ttl, err)
	}
	if err := cache.Expire(ctx, sessionKey, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "https://master.test"+base+"/status", nil)
	r.Header.Set("Origin", "https://other.test")
	r.Header.Set("X-Karaoke-CSRF", cookies["__Host-karaoke_csrf"].Value)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 403 || len(w.Result().Cookies()) != 0 {
		t.Fatal("cross-origin renewal", w.Code)
	}
	if ttl, err := cache.TTL(ctx, sessionKey).Result(); err != nil || ttl <= 0 || ttl > time.Minute {
		t.Fatal("rejected request extended the session", ttl, err)
	}
	w = perform("POST", base+"/status", "", "", true)
	if w.Code != 200 || cookies["__Host-karaoke_session"].Value != oldToken || len(w.Result().Cookies()) != 2 {
		t.Fatal("direct renewal", w.Code)
	}
	if ttl, err := cache.TTL(ctx, sessionKey).Result(); err != nil || ttl < 90*24*time.Hour-10*time.Second {
		t.Fatal("renewal did not extend the session", ttl, err)
	}
	w = perform("GET", "/api/v1/karaoke/account/captcha/"+id, "", "", false)
	if w.Code != 404 {
		t.Fatal("captcha replay image", w.Code)
	}
	w = perform("POST", "/api/v1/karaoke/account/register", credential("Other账号", "Q2!remix7Z", id, answer), "application/json", false)
	if w.Code != 400 {
		t.Fatal("captcha replay", w.Code)
	}
	w = perform("POST", "/api/v1/karaoke/account/password", `{"current_password":"Q2!remix7Z","new_password":"Changed@456"}`, "application/json", false)
	if w.Code != 403 {
		t.Fatal("CSRF bypass", w.Code)
	}
	for i := range 3 {
		w = perform("POST", "/api/v1/karaoke/account/login", credential("native账号", "wrong", "", ""), "application/json", false)
		if w.Code != 401 || i == 2 && w.Header().Get("X-Captcha-Required") != "1" {
			t.Fatal("login failure", i, w.Code)
		}
	}
	w = perform("POST", "/api/v1/karaoke/account/login", credential("native账号", "Q2!remix7Z", "", ""), "application/json", false)
	if w.Code != 400 || w.Header().Get("X-Captcha-Required") != "1" {
		t.Fatal("fourth attempt bypass", w.Code)
	}
	id, answer = challenge("login")
	w = perform("POST", "/api/v1/karaoke/account/login", credential("native账号", "Q2!remix7Z", id, answer), "application/json", false)
	if w.Code != 200 {
		t.Fatal("captcha login", w.Code)
	}
	// A password-only challenge is revoked along with every current session.
	if cookies["__Host-karaoke_session"].Value != oldToken {
		t.Fatal("password changed the active session")
	}
	w = perform("POST", "/api/v1/media/admin/elevate", "token="+url.QueryEscape(key), "application/x-www-form-urlencoded", false)
	if w.Code != 200 {
		t.Fatal("Admin login", w.Code)
	}
	w = perform("POST", "/api/v1/media/admin/users/"+userid, `{"action":"rebind","reason":"fixture","confirmed":true}`, "application/json", true)
	if w.Code != 400 || strings.Contains(w.Body.String(), "grant") {
		t.Fatal("unverified grant", w.Code)
	}
	w = perform("GET", "/api/v1/media/admin/users/"+userid+"/audit", "", "", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "admin-user-rebind") || !strings.Contains(w.Body.String(), "failure") || strings.Contains(w.Body.String(), secret) {
		t.Fatal("failed operation missing from audit", w.Code)
	}
	w = perform("POST", "/api/v1/media/admin/users/"+userid, `{"action":"ban","reason":"fixture","confirmed":true}`, "application/json", true)
	if w.Code != 200 {
		t.Fatal("ban", w.Code)
	}
	w = perform("POST", "/api/v1/media/admin/users/"+userid, `{"action":"unban","reason":"fixture","confirmed":true}`, "application/json", true)
	if w.Code != 200 {
		t.Fatal("unban", w.Code)
	}
	w = perform("GET", "/api/v1/karaoke/account/status", "", "", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"authenticated":false`) {
		t.Fatal("old session revived after unban", w.Code)
	}
	if perform("POST", base+"/verify", "{}", "application/json", false).Code != 401 {
		t.Fatal("challenge survived ban")
	}
	if perform("POST", base+"/cancel", "{}", "application/json", false).Code != 200 {
		t.Fatal("cancel")
	}
	start()
	id, answer = challenge("login")
	w = perform("POST", "/api/v1/karaoke/account/login", credential("native账号", "Q2!remix7Z", id, answer), "application/json", false)
	if w.Code != 200 {
		t.Fatal("login after unban", w.Code)
	}
	advance()
	finish(w)
	beforeChange := cookies["__Host-karaoke_session"]
	w = perform("POST", "/api/v1/karaoke/account/password", `{"current_password":"Q2!remix7Z","new_password":"weak"}`, "application/json", true)
	if w.Code != 400 {
		t.Fatal("password policy", w.Code)
	}
	code, err := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	proof, _ := json.Marshal(gin.H{"current_password": "Q2!remix7Z", "new_password": "Changed@456", "confirm_password": "Changed@456", "code": code})
	w = perform("POST", base+"/password", string(proof), "application/json", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"relogin_required":true`) {
		t.Fatal("password change", w.Code)
	}
	cookies[beforeChange.Name] = beforeChange
	w = perform("GET", "/api/v1/karaoke/account/status", "", "", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"authenticated":false`) {
		t.Fatal("old password session survived", w.Code)
	}
	advance()
	start()
	w = perform("POST", "/api/v1/karaoke/account/login", credential("native账号", "Changed@456", "", ""), "application/json", false)
	if w.Code != 200 {
		t.Fatal("new password", w.Code)
	}
	finish(w)
	w = perform("GET", "/api/v1/media/admin/users?q=Native", "", "", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), userid) || strings.Contains(w.Body.String(), "password_hash") {
		t.Fatal("user search", w.Code)
	}
	if _, err := db.Database().Exec("UPDATE karaoke_users SET used_bytes=? WHERE user_id=?", 150*1024*1024, userid); err != nil {
		t.Fatal(err)
	}
	w = perform("POST", "/api/v1/media/admin/users/"+userid, `{"action":"quota","quota_mib":100}`, "application/json", true)
	if w.Code != 409 {
		t.Fatal("quota below usage", w.Code)
	}
	w = perform("POST", "/api/v1/media/admin/users/"+userid, `{"action":"quota","quota_mib":300}`, "application/json", true)
	if w.Code != 200 {
		t.Fatal("quota update", w.Code)
	}
	if _, err := db.Database().Exec("UPDATE karaoke_users SET used_bytes=0 WHERE user_id=?", userid); err != nil {
		t.Fatal(err)
	}
	code, err = totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	proof, _ = json.Marshal(gin.H{"current_password": "Changed@456", "code": code})
	// A provisional voluntary replacement is private to the session that
	// authorized it. Abandoning it must leave the old factor usable.
	w = perform("POST", base+"/rebind", string(proof), "application/json", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"step":"rebind"`) || strings.Contains(w.Body.String(), secret) {
		t.Fatal("start voluntary rebind", w.Code)
	}
	saved := cookies["__Host-karaoke_session"]
	delete(cookies, saved.Name)
	if w = perform("GET", base+"/flow", "", "", false); w.Code != 401 || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("unheld rebind disclosed", w.Code)
	}
	start()
	cookies[saved.Name] = saved
	advance()
	code, err = totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	proof, _ = json.Marshal(gin.H{"current_password": "Changed@456", "code": code})
	w = perform("DELETE", base, string(proof), "application/json", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"deleted"`) {
		t.Fatal("account deletion", w.Code)
	}
	user, err := db.Karaoke().UserByID(ctx, userid)
	if err != nil || user != nil {
		t.Fatal("deleted account retained", user, err)
	}
	// Legacy sessions intentionally require re-login, rather than reviving after
	// an unobserved password change without a native fingerprint/generation.
	if err := cache.HSet(ctx, sessionKey, "user_id", userid, "csrf", "old").Err(); err != nil {
		t.Fatal(err)
	}
	start()
	id, answer = challenge("register")
	w = perform("POST", "/api/v1/karaoke/account/register", credential("Native账号", "Q2!remix7Z", id, answer), "application/json", false)
	if w.Code != 200 {
		t.Fatal("deleted username not reusable", w.Code)
	}
	// A correct captcha cannot bypass the hard per-account attempt budget.
	if err := cache.Set(ctx, "karaoke:rate:login:account:"+karaokeSessionHash("native账号"), 7, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		w = perform("POST", "/api/v1/karaoke/account/login", credential("native账号", "wrong", "", ""), "application/json", false)
		if w.Code != 401 {
			t.Fatal("bounded login fixture", w.Code)
		}
	}
	id, answer = challenge("login")
	w = perform("POST", "/api/v1/karaoke/account/login", credential("ＮＡＴＩＶＥ账号", "Q2!remix7Z", id, answer), "application/json", false)
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Fatal("captcha bypassed hard budget", w.Code)
	}
	if _, err := cache.Get(ctx, "karaoke:v3:captcha:"+id+":image").Result(); err != nil {
		t.Fatal("denied login consumed captcha before admission", err)
	}
	for range 20 {
		w = perform("POST", "/api/v1/karaoke/account/register", credential("Failure账号", "Q2!remix7Z", "", ""), "application/json", false)
		if w.Code != 400 && w.Code != 429 {
			t.Fatal("registration failure", w.Code)
		}
	}
	w = perform("POST", "/api/v1/karaoke/account/register", credential("Failure账号", "Q2!remix7Z", "", ""), "application/json", false)
	if w.Code != 429 {
		t.Fatal("durable failure limit", w.Code)
	}
}
