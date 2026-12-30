package httpapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/publicproxy"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/recording"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

const relayFixtureRelation = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

var relayFixtureCredential = protocol.Encode(bytes.Repeat([]byte{7}, 48))

type relayFixtureSigner struct{}

func (relayFixtureSigner) SignPublicIngress(_ context.Context, _ string, raw []byte) (http.Header, error) {
	values, err := protocol.AuthHeaders(relayFixtureCredential, relayFixtureRelation, http.MethodPost, publicproxy.ProofDomain, raw, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	for key, value := range values {
		h.Set(key, value)
	}
	return h, nil
}
func (relayFixtureSigner) DialPublicIngress(ctx context.Context, network, address string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, address)
}

type relayFixtureAuth struct {
	peer   string
	mu     sync.Mutex
	nonces map[string]bool
}

func (a *relayFixtureAuth) Authenticate(_ context.Context, h http.Header, method, route string, raw []byte, pending, revoked bool) (store.Relationship, error) {
	if pending || revoked {
		return store.Relationship{}, errors.New("invalid flags")
	}
	values := map[string]string{}
	for _, key := range []string{"X-Node-Relationship", "X-Node-Time", "X-Node-Nonce", "X-Node-Signature"} {
		values[key] = h.Get(key)
	}
	nonce, err := protocol.VerifyAuth(relayFixtureCredential, values, method, route, raw, time.Now().Unix())
	if err != nil || values["X-Node-Relationship"] != relayFixtureRelation {
		return store.Relationship{}, errors.New("invalid proof")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.nonces[nonce] {
		return store.Relationship{}, errors.New("replay")
	}
	a.nonces[nonce] = true
	return store.Relationship{PeerID: a.peer, Direction: "downstream", State: "active", Protocol: protocol.Version}, nil
}

type relayFixtureLease struct{}

func (relayFixtureLease) Commit() error { return nil }
func (relayFixtureLease) Release()      {}

type relayFixtureCurrent struct {
	mu    sync.RWMutex
	value store.PublicIngress
}

func (s *relayFixtureCurrent) AcquireCurrentIngress(context.Context) (store.PublicIngress, store.PublicIngressLease, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value, relayFixtureLease{}, nil
}
func (s *relayFixtureCurrent) set(value store.PublicIngress) {
	s.mu.Lock()
	s.value = value
	s.mu.Unlock()
}

type karaokeIngressRecorder struct{ *httptest.ResponseRecorder }

func (karaokeIngressRecorder) SetReadDeadline(time.Time) error  { return nil }
func (karaokeIngressRecorder) SetWriteDeadline(time.Time) error { return nil }

func karaokeIngressRoutes(t *testing.T, cache karaoke.Cache) *gin.Engine {
	t.Helper()
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	router, db, dir, public, master := clusterFixture(t, "https://master.test", transport, false)
	if _, err := master.Promote(context.Background(), "Master", "https://master.test", 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	resolver, err := network.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	accounts := RegisterKaraokeAccounts(router, karaoke.New(db.Karaoke(), db.Nodes(), cache), public, nil, resolver)
	recordingRoot, err := os.OpenRoot(filepath.Join(dir, "recordings"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { recordingRoot.Close() })
	volume, err := recording.New(recordingRoot, db.Recordings(), db.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	manager := recording.NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), master, volume)
	RegisterKaraokeMedia(router, public, resolver)
	RegisterKaraokeRecordings(router, accounts, manager, volume)
	return router
}

func karaokeIngressProxy(t *testing.T, router http.Handler, current publicproxy.CurrentIngress, ingress store.PublicIngress) http.Handler {
	t.Helper()
	edge, err := network.New([]string{"10.23.45.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	var wrapped atomic.Value
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The edge sees HTTPS, but the Master's verifier and Gin see a
		// plaintext hop from the configured proxy network.
		forwarded := r.Clone(r.Context())
		forwarded.TLS = nil
		forwarded.RemoteAddr = "10.23.45.6:1234"
		forwarded.Header.Set("X-Real-IP", "192.0.2.33")
		forwarded.Header.Set("X-Forwarded-Proto", "https")
		wrapped.Load().(http.Handler).ServeHTTP(w, forwarded)
	}))
	t.Cleanup(upstream.Close)
	verifier, err := publicproxy.NewVerifier(publicproxy.VerifierConfig{RecordingControlsReady: true, MasterOrigin: upstream.URL, Authenticator: &relayFixtureAuth{peer: ingress.NodeID, nonces: map[string]bool{}}, Current: current, EdgeResolver: edge})
	if err != nil {
		t.Fatal(err)
	}
	wrapped.Store(verifier.Wrap(router))
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	proxy, err := publicproxy.New(publicproxy.Config{RecordingControlsReady: true, MasterOrigin: upstream.URL, PublicOrigin: ingress.PublicOrigin, RootCAs: roots, Peer: &publicproxy.PeerConfig{NodeID: ingress.NodeID, Generation: ingress.Generation, Signer: relayFixtureSigner{}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.CloseIdleConnections)
	return proxy
}

func TestKaraokeAccountAndRecordingTransportThroughTerminatedIngress(t *testing.T) {
	router := karaokeIngressRoutes(t, nil)
	ingress := store.PublicIngress{NodeID: strings.Repeat("a", 32), PublicOrigin: "https://entry.test", Generation: 9}
	current := &relayFixtureCurrent{value: ingress}
	proxy := karaokeIngressProxy(t, router, current, ingress)
	for _, route := range []struct {
		path string
		want int
	}{
		{"/api/v1/karaoke/account/status", http.StatusOK},
		{"/api/v1/karaoke/account/listening-position", http.StatusUnauthorized},
		{"/api/v1/karaoke/account/recordings", http.StatusUnauthorized},
	} {
		r := httptest.NewRequest(http.MethodGet, route.path, nil)
		r.Host, r.TLS = "entry.test", &tls.ConnectionState{}
		w := httptest.NewRecorder()
		proxy.ServeHTTP(karaokeIngressRecorder{w}, r)
		if w.Code != route.want {
			t.Fatalf("authenticated ingress %s: got %d, want %d: %s", route.path, w.Code, route.want, w.Body.String())
		}
		r = httptest.NewRequest(http.MethodGet, "http://master.test"+route.path, nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Real-IP", "192.0.2.33")
		r.Header.Set("X-Fc-Public-Hop", "1")
		w = httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusUpgradeRequired {
			t.Fatalf("unverified plaintext %s: got %d", route.path, w.Code)
		}
	}
}

func TestKaraokeAccountThroughAuthenticatedPublicIngress(t *testing.T) {
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("disposable Redis not configured")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(opts)
	defer cache.Close()
	ctx := context.Background()
	router := karaokeIngressRoutes(t, karaoke.NewRedisCache(cache))
	ingress := store.PublicIngress{NodeID: strings.Repeat("a", 32), PublicOrigin: "https://entry.test", Generation: 9}
	current := &relayFixtureCurrent{value: ingress}
	proxy := karaokeIngressProxy(t, router, current, ingress)
	cookies := map[string]*http.Cookie{}
	var flow struct{ CSRF, Step, Secret, QR string }
	call := func(method, path, body string, csrf bool) *httptest.ResponseRecorder {
		var reader *strings.Reader
		if body != "" {
			reader = strings.NewReader(body)
		} else {
			reader = strings.NewReader("")
		}
		r := httptest.NewRequest(method, path, reader)
		r.Host, r.RemoteAddr, r.TLS = "entry.test", "192.0.2.178:9876", &tls.ConnectionState{}
		r.Header.Set("Origin", ingress.PublicOrigin)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		if csrf && cookies["__Host-karaoke_csrf"] == nil {
			r.Header.Set("X-Karaoke-CSRF", flow.CSRF)
		} else if csrf && cookies["__Host-karaoke_csrf"] != nil {
			r.Header.Set("X-Karaoke-CSRF", cookies["__Host-karaoke_csrf"].Value)
		}
		w := httptest.NewRecorder()
		proxy.ServeHTTP(karaokeIngressRecorder{w}, r)
		for _, cookie := range w.Result().Cookies() {
			if cookie.MaxAge < 0 {
				delete(cookies, cookie.Name)
			} else {
				cookies[cookie.Name] = cookie
			}
		}
		return w
	}
	const base = "/api/v1/karaoke/account"
	expired := call("POST", base+"/login", "{}", false)
	if expired.Code != 401 || expired.Header().Get("X-Public-Flow-Expired") != "1" {
		t.Fatal("no indication of expired flow", expired.Code)
	}
	w := call("GET", base+"/flow", "", false)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &flow) != nil || flow.CSRF == "" || cookies["__Host-karaoke_flow"] == nil {
		t.Fatal("flow", w.Code)
	}
	w = call("GET", base+"/captcha?purpose=register", "", false)
	if anonymous := call(http.MethodGet, "/api/v1/karaoke/account/recordings", "", false); anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous recordings: %d", anonymous.Code)
	}
	var challenge struct{ Challenge, URL string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &challenge) != nil || challenge.Challenge == "" {
		t.Fatalf("captcha: %d %s", w.Code, w.Body.String())
	}
	w = call(http.MethodGet, "/api/v1/karaoke/account/captcha/"+challenge.Challenge, "", false)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("captcha image: %d", w.Code)
	}
	w = call("GET", base+"/captcha/"+challenge.Challenge+"?audio=1", "", false)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || !bytes.HasPrefix(w.Body.Bytes(), []byte("RIFF")) {
		t.Fatal("captcha audio", w.Code, w.Header().Get("Content-Type"))
	}
	answer, err := cache.Get(ctx, "karaoke:v3:captcha:"+challenge.Challenge+":image").Result()
	if err != nil {
		t.Fatal(err)
	}
	const fixtureName, fixturePassword = "ingress_fixture", "Fixture@123"
	if _, _, err := karaoke.NormalizeUsername(fixtureName); err != nil {
		t.Fatal("invalid fixture username", err)
	}
	if err := karaoke.ValidatePassword(fixturePassword); err != nil {
		t.Fatal("invalid fixture password", err)
	}
	body, _ := json.Marshal(gin.H{"username": fixtureName, "password": fixturePassword, "confirm_password": fixturePassword, "challenge": challenge.Challenge, "captcha": answer})
	if call("POST", base+"/register", string(body), false).Code != 403 {
		t.Fatal("registration without pre-session CSRF")
	}
	w = call("POST", base+"/register", string(body), true)
	if w.Code != 200 || cookies["__Host-karaoke_session"] != nil || cookies["__Host-karaoke_csrf"] != nil {
		t.Fatal("registration granted a session", w.Code)
	}
	login, _ := json.Marshal(gin.H{"username": fixtureName, "password": fixturePassword})
	w = call("POST", base+"/login", string(login), true)
	if cookie := cookies["__Host-karaoke_flow"]; cookie == nil || cookie.MaxAge <= 0 || cookie.MaxAge > karaoke.ChallengeTTL {
		t.Fatal("flow cookie has wrong deadline")
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &flow) != nil || flow.Step != "bind" || flow.Secret == "" || !strings.HasPrefix(flow.QR, "data:image/png;base64,") || cookies["__Host-karaoke_session"] != nil {
		t.Fatal("first factor", w.Code)
	}
	for _, path := range []string{base + "/recordings", base + "/listening-position", "/api/v1/media/catalog/categories?media_type=music", "/api/v1/media/stream?file_path=music%2Fartist%2Fsong.mp3", "/api/v1/karaoke/context?media=private"} {
		if resp := call("GET", path, "", false); resp.Code != 401 || resp.Header().Get("Location") != "" || resp.Header().Get("ETag") != "" {
			t.Fatal("partial session", path, resp.Code)
		}
	}
	code, err := totp.GenerateCode(flow.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	proof, _ := json.Marshal(gin.H{"code": code})
	w = call("POST", base+"/verify", string(proof), true)
	if w.Code != 200 || cookies["__Host-karaoke_session"] == nil || cookies["__Host-karaoke_csrf"] == nil || !strings.Contains(w.Body.String(), "recovery_codes") {
		t.Fatal("second factor", w.Code)
	}
	w = call(http.MethodGet, "/api/v1/karaoke/account/status", "", false)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"authenticated":true`) {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	original := map[string]string{
		"__Host-karaoke_session": cookies["__Host-karaoke_session"].Value,
		"__Host-karaoke_csrf":    cookies["__Host-karaoke_csrf"].Value,
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("idle status poll sent cookies")
	}
	if denied := call("POST", base+"/status", "", false); denied.Code != 403 || len(denied.Result().Cookies()) != 0 {
		t.Fatal("renewal without CSRF", denied.Code)
	}
	renewed := call("POST", base+"/status", "", true)
	if renewed.Code != 200 || renewed.Body.String() != w.Body.String() || len(renewed.Result().Cookies()) != 2 {
		t.Fatal("renewal must preserve authenticated scope", renewed.Code)
	}
	for name, value := range original {
		c := cookies[name]
		if c == nil || c.Value != value || c.MaxAge != 90*86400 || !c.Secure || c.HttpOnly != (name == "__Host-karaoke_session") ||
			c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
			t.Fatal("invalid renewed cookie", name)
		}
	}
	w = call(http.MethodGet, base+"/listening-position", "", false)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"position":null`) || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("listening position: %d", w.Code)
	}
	if call(http.MethodPost, base+"/listening-position", "{}", false).Code != 403 || call(http.MethodPost, base+"/listening-position", "{}", true).Code != 400 {
		t.Fatal("listening position write proof or body not checked")
	}
	w = call(http.MethodGet, "/api/v1/karaoke/account/recordings", "", false)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"items"`) {
		t.Fatalf("authenticated recordings: %d %s", w.Code, w.Body.String())
	}
	if w = call(http.MethodPost, "/api/v1/karaoke/account/logout", "{}", false); w.Code != http.StatusForbidden {
		t.Fatalf("logout without CSRF: %d", w.Code)
	}
	if w = call(http.MethodPost, "/api/v1/karaoke/account/logout", "{}", true); w.Code != http.StatusOK || cookies["__Host-karaoke_csrf"] != nil || cookies["__Host-karaoke_session"] != nil {
		t.Fatalf("logout: %d cookies %d", w.Code, len(cookies))
	}
	for name, value := range original {
		cookies[name] = &http.Cookie{Name: name, Value: value}
	}
	if denied := call("POST", base+"/status", "", true); denied.Code != 401 || len(denied.Result().Cookies()) != 0 {
		t.Fatal("logout followed by renewal", denied.Code)
	}
	ingress.Generation++
	current.set(ingress)
	if w = call(http.MethodGet, "/api/v1/karaoke/account/status", "", false); w.Code != http.StatusForbidden {
		t.Fatalf("stale ingress: %d", w.Code)
	}
}
