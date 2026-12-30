package publicproxy

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestKaraokeAccountProxyAuthenticatesAndFiltersCredentials(t *testing.T) {
	var wrapped atomic.Value
	server := httptest.NewTLSServer(http.StripPrefix(EdgePrefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrapped.Load().(http.Handler).ServeHTTP(w, r)
	})))
	defer server.Close()
	v, _, current := fixtureVerifier(t, server.URL)
	var calls atomic.Int32
	wrapped.Store(v.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("X-Captcha-Required", "1")
		case 2:
			w.Header().Add("X-Captcha-Required", "1")
			w.Header().Add("X-Captcha-Required", "0")
		case 3:
			w.Header().Set("X-Captcha-Required", "1")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Karaoke-CSRF") != "csrf-proof" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "__Host-karaoke_flow=pending" {
			t.Errorf("incorrect forwarded credential boundary: %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"password":"fixture-only"}` {
			t.Errorf("unexpected request body: %q", body)
		}
		http.SetCookie(w, &http.Cookie{Name: "__Host-karaoke_session", Value: "next", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		http.SetCookie(w, &http.Cookie{Name: "__Host-karaoke_csrf", Value: "nextcsrf", Path: "/", Secure: true, SameSite: http.SameSiteLaxMode})
		http.SetCookie(w, &http.Cookie{Name: "admin", Value: "secret", Path: "/", Secure: true})
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})))
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	h, err := New(Config{MasterOrigin: server.URL, PublicOrigin: "https://entry.example", RootCAs: roots, MasterEdge: true, Peer: &PeerConfig{NodeID: testPeerID, Generation: 9, Signer: fixtureSigner{}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.CloseIdleConnections()
	request := func() *http.Request {
		r := incoming(http.MethodPost, "/api/v1/karaoke/account/login", strings.NewReader(`{"password":"fixture-only"}`))
		r.TLS = &tls.ConnectionState{}
		r.RemoteAddr = "192.0.2.10:1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://entry.example")
		r.Header.Set("X-Karaoke-CSRF", "csrf-proof")
		r.Header.Set("Cookie", "admin=must-not-forward; __Host-karaoke_flow=pending; __Host-karaoke_session=session; __Host-karaoke_csrf=csrf")
		r.Header.Set("Authorization", "Bearer must-not-forward")
		return r
	}
	w := newRecorder()
	h.ServeHTTP(w, request())
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 0 || w.Header().Get("Cache-Control") != "private, no-store" || calls.Load() != 1 {
		t.Fatalf("account response: status %d cookies %v calls %d", w.Code, w.Result().Cookies(), calls.Load())
	}
	if w.Header().Get("X-Captcha-Required") != "1" {
		t.Fatal("missing captcha requirement")
	}
	w = newRecorder()
	h.ServeHTTP(w, request())
	if w.Code != http.StatusOK || w.Header().Get("X-Captcha-Required") != "" {
		t.Fatal("ambiguous captcha requirement")
	}
	w = newRecorder()
	h.ServeHTTP(w, request())
	if w.Code != http.StatusUnauthorized || w.Header().Get("X-Captcha-Required") != "1" {
		t.Fatal("login refusal lost its captcha challenge")
	}
	duplicate := request()
	duplicate.Header.Set("Cookie", "__Host-karaoke_flow=a; __Host-karaoke_flow=b")
	w = newRecorder()
	h.ServeHTTP(w, duplicate)
	if w.Code != http.StatusBadRequest || calls.Load() != 3 {
		t.Fatalf("duplicate credential accepted: %d calls %d", w.Code, calls.Load())
	}
	current.set(store.PublicIngress{NodeID: testPeerID, PublicOrigin: "https://entry.example", Generation: 10}, nil)
	w = newRecorder()
	h.ServeHTTP(w, request())
	if w.Code != http.StatusForbidden || calls.Load() != 3 {
		t.Fatalf("stale ingress invoked account mutation: %d calls %d", w.Code, calls.Load())
	}
}

func TestLoginSessionCookiesRequireCompletedResponse(t *testing.T) {
	const complete = `{"scope":"0123456789abcdef0123456789abcdef","step":"complete"}`
	for _, tc := range []struct {
		name, action, reply string
		status              int
		wantSession         bool
	}{
		{"password login", "login", complete, 200, true},
		{"enrollment", "login", `{"step":"bind","csrf":"pending"}`, 200, false},
		{"second factor", "login", `{"step":"verify","csrf":"pending"}`, 200, false},
		{"rejected", "login", complete, 401, false},
		{"missing scope", "login", `{"step":"complete"}`, 200, false},
		{"bad scope", "login", `{"step":"complete","scope":"bad"}`, 200, false},
		{"incomplete JSON", "login", complete[:len(complete)-1], 200, false},
		{"registration", "register", complete, 200, false},
		{"recovery", "recover", complete, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Cookie") != "__Host-karaoke_flow=pending" {
					t.Error("business credentials forwarded into password or recovery flow")
				}
				for _, name := range []string{"__Host-karaoke_session", "__Host-karaoke_csrf", "__Host-karaoke_flow", "admin"} {
					http.SetCookie(w, &http.Cookie{Name: name, Value: "fixture", Path: "/", Secure: true, HttpOnly: name != "__Host-karaoke_csrf", SameSite: http.SameSiteLaxMode})
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(tc.status)
				// Split the reply at the last byte so the cookie decision must
				// use the complete bounded control response.
				_, _ = io.WriteString(w, tc.reply[:len(tc.reply)-1])
				w.(http.Flusher).Flush()
				_, _ = io.WriteString(w, tc.reply[len(tc.reply)-1:])
			}))
			defer server.Close()
			h := testProxy(t, server)
			req := incoming(http.MethodPost, accountPrefix+tc.action, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "https://entry.example")
			req.Header.Set("X-Karaoke-CSRF", "proof")
			req.Header.Set("Cookie", "__Host-karaoke_flow=pending; __Host-karaoke_session=previous; __Host-karaoke_csrf=previous; admin=previous")
			w := newRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.status || w.Body.String() != tc.reply || w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("unexpected login reply, status %d", w.Code)
			}
			got := map[string]bool{}
			for _, c := range w.Result().Cookies() {
				got[c.Name] = true
			}
			if !got["__Host-karaoke_flow"] || got["admin"] || got["__Host-karaoke_session"] != tc.wantSession || got["__Host-karaoke_csrf"] != tc.wantSession {
				t.Errorf("unexpected cookie names: %v", got)
			}
		})
	}
}

func TestRenewalForwardsOnlyExistingCredentials(t *testing.T) {
	const path = accountPrefix + "status"
	req := incoming(http.MethodPost, path, nil)
	req.Header.Set("Cookie", "__Host-karaoke_session=old; __Host-karaoke_csrf=proof; admin=secret")
	for _, name := range []string{"__Host-karaoke_session", "__Host-karaoke_csrf", "admin"} {
		sent, err := req.Cookie(name)
		if err != nil {
			t.Fatal(err)
		}
		sent.MaxAge = 90 * 86400
		if renewedCookie(path, req, 200, sent) != (name != "admin") || renewedCookie(path, req, 403, sent) || renewedCookie(accountPrefix+"profile", req, 200, sent) {
			t.Fatal("incorrect renewal cookie policy", name)
		}
		req.Method = http.MethodGet
		if renewedCookie(path, req, 200, sent) {
			t.Fatal("read-only poll forwarded renewal")
		}
		req.Method = http.MethodPost
		sent.Value = "different"
		if renewedCookie(path, req, 200, sent) {
			t.Fatal("renewal switched identity")
		}
	}
}

func TestListeningPositionProxy(t *testing.T) {
	const path = accountPrefix + "listening-position"
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if !Eligible(incoming(method, path, nil)) || !requestCookie(method, path, "__Host-karaoke_session") ||
			requestCookie(method, path, "__Host-karaoke_csrf") != (method == http.MethodPost) ||
			requestCookie(method, path, "__Host-karaoke_flow") || requestCookie(method, path, "admin") ||
			responseCookie(path, "__Host-karaoke_session", false) || responseCookie(path, "__Host-karaoke_csrf", false) {
			t.Fatalf("%s must use only the public session and write proof", method)
		}
	}
	if Eligible(incoming(http.MethodDelete, path, nil)) || Eligible(incoming(http.MethodGet, path+"/other", nil)) {
		t.Fatal("unreviewed position route eligible")
	}
	for _, file := range []string{"js/music-progress.js", "js/music-resume.js", "css/music-resume.css", "js/player-layout.js"} {
		if !Eligible(incoming(http.MethodGet, "/static/"+file+"?v=abcdef0123456789", nil)) {
			t.Errorf("missing public playback asset %s", file)
		}
	}
}

func TestKaraokeCaptchaPathAndSignedAccountHeaders(t *testing.T) {
	good := "/api/v1/karaoke/account/captcha/" + strings.Repeat("a", 32)
	if !Eligible(incoming(http.MethodGet, good, nil)) {
		t.Fatal("valid captcha image excluded")
	}
	for _, path := range []string{good + "/other", "/api/v1/karaoke/account/captcha/" + strings.Repeat("A", 32), "/api/v1/karaoke/account/captcha/admin", "/api/v1/karaoke/account/recordings/anything", "/api/v1/media/admin/users"} {
		if Eligible(incoming(http.MethodGet, path, nil)) {
			t.Fatalf("unreviewed account route eligible: %s", path)
		}
	}
	const master = "https://master.example"
	v, _, _ := fixtureVerifier(t, master)
	r := signedFixtureFor(t, master, http.MethodPost, "/api/v1/karaoke/account/login")
	r.Header.Set("X-Karaoke-CSRF", "tampered-after-signing")
	w := httptest.NewRecorder()
	v.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("tampered request reached account") })).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unsigned account CSRF header accepted: %d", w.Code)
	}
}

func TestRenewalThroughMasterEdge(t *testing.T) {
	const path = accountPrefix + "status"
	const ttl = 90 * 86400
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != EdgePrefix+path || r.Header.Get("X-Karaoke-CSRF") != "proof" {
			t.Error("unexpected renewal request at Master edge")
		}
		for _, c := range r.Cookies() {
			http.SetCookie(w, &http.Cookie{Name: c.Name, Value: c.Value, MaxAge: ttl, Path: "/", Secure: true, HttpOnly: c.Name != "__Host-karaoke_csrf", SameSite: http.SameSiteLaxMode})
		}
		_, _ = io.WriteString(w, `{"available":true,"authenticated":true,"scope":"0123456789abcdef0123456789abcdef"}`)
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	h, err := New(Config{MasterOrigin: server.URL, PublicOrigin: "https://entry.example", RootCAs: roots, MasterEdge: true, Peer: &PeerConfig{NodeID: testPeerID, Generation: 9, Signer: fixtureSigner{}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.CloseIdleConnections()
	req := incoming(http.MethodPost, path, nil)
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Origin", "https://entry.example")
	req.Header.Set("X-Karaoke-CSRF", "proof")
	req.Header.Set("Cookie", "__Host-karaoke_session=old; __Host-karaoke_csrf=proof")
	w := newRecorder()
	h.ServeHTTP(w, req)
	want := map[string]string{"__Host-karaoke_session": "old", "__Host-karaoke_csrf": "proof"}
	for _, c := range w.Result().Cookies() {
		if value, ok := want[c.Name]; !ok || value != c.Value || c.MaxAge != ttl || !c.Secure || c.Path != "/" || c.SameSite != http.SameSiteLaxMode || c.HttpOnly != (c.Name == "__Host-karaoke_session") {
			t.Fatalf("unexpected renewal cookie %s", c.Name)
		}
		delete(want, c.Name)
	}
	if w.Code != http.StatusOK || len(want) != 0 {
		t.Fatalf("renewal status %d, missing %d cookies", w.Code, len(want))
	}
}
