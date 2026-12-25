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

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestRecordingTicketDormantAndAuthenticatedAcrossTLS(t *testing.T) {
	var wrapped atomic.Value
	server := httptest.NewTLSServer(http.StripPrefix(EdgePrefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrapped.Load().(http.Handler).ServeHTTP(w, r)
	})))
	defer server.Close()
	v, _, current := fixtureVerifier(t, server.URL)
	var calls atomic.Int32
	wrapped.Store(v.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		identity, ok := network.AuthenticatedIngressFromContext(r.Context())
		if !ok || identity.ClientIP != "192.0.2.10" || r.Header.Get("X-Karaoke-CSRF") != "csrf-proof" || r.Header.Get("Authorization") != "" {
			t.Errorf("untrusted recording context: %#v %v", identity, r.Header)
		}
		if r.Header.Get("Cookie") != "__Host-karaoke_session=session; __Host-karaoke_csrf=csrf" {
			t.Errorf("unexpected forwarded cookies: %q", r.Header.Get("Cookie"))
		}
		body, err := io.ReadAll(r.Body)
		wantBytes := maxRequestBody
		if strings.HasSuffix(r.URL.Path, "/finalize") {
			wantBytes = 2
		}
		if r.Method == http.MethodPut {
			wantBytes = recordingFrameSize*2 + 37
			if r.ContentLength != int64(wantBytes) || string(body) != strings.Repeat("x", wantBytes) || r.Header.Get(recordingFrameHeader) != "" {
				t.Error("untrusted upload framing or changed bytes")
			}
		}
		if err != nil || len(body) != wantBytes {
			t.Errorf("incorrect recording request body: %d %v", len(body), err)
		}
		http.SetCookie(w, &http.Cookie{Name: "admin", Value: "must-not-escape", Path: "/", Secure: true})
		w.Header().Set("X-Internal-Secret", "must-not-escape")
		_, _ = io.WriteString(w, `{"recording_id":"fixture"}`)
	})))
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	h, err := New(Config{MasterOrigin: server.URL, PublicOrigin: "https://entry.example", RootCAs: roots, MasterEdge: true, Peer: &PeerConfig{NodeID: testPeerID, Generation: 9, Signer: fixtureSigner{}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.CloseIdleConnections()
	request := func(size int) *http.Request {
		r := incoming(http.MethodPost, recordingTicketPath, strings.NewReader(strings.Repeat("x", size)))
		r.TLS = &tls.ConnectionState{}
		r.RemoteAddr = "192.0.2.10:1234"
		r.Header.Set("Origin", "https://entry.example")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Karaoke-CSRF", "csrf-proof")
		r.Header.Set("Cookie", "admin=must-not-forward; __Host-karaoke_session=session; __Host-karaoke_csrf=csrf")
		r.Header.Set("Authorization", "Bearer must-not-forward")
		return r
	}
	call := func(r *http.Request) *testResponseRecorder {
		w := newRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	limit := maxRequestBody
	if w := call(request(limit)); w.Code != http.StatusServiceUnavailable || calls.Load() != 0 {
		t.Fatalf("dormant ingress issued ticket: %d", w.Code)
	}
	h.recordingTicketReady = true
	if w := call(request(limit)); w.Code != http.StatusServiceUnavailable || calls.Load() != 0 {
		t.Fatalf("dormant Master issued ticket: %d", w.Code)
	}
	v.recordingTicketReady = true
	if w := call(request(limit)); w.Code != http.StatusOK || calls.Load() != 1 || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("X-Internal-Secret") != "" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("ticket response: %d calls=%d headers=%v", w.Code, calls.Load(), w.Header())
	}
	if w := call(request(limit + 1)); w.Code != http.StatusRequestEntityTooLarge || calls.Load() != 1 {
		t.Fatalf("oversize ticket forwarded: %d calls=%d", w.Code, calls.Load())
	}
	unknownLength := request(limit + 1)
	unknownLength.ContentLength = -1
	if w := call(unknownLength); w.Code != http.StatusRequestEntityTooLarge || calls.Load() != 1 {
		t.Fatalf("oversize unknown-length ticket forwarded: %d calls=%d", w.Code, calls.Load())
	}
	duplicate := request(1)
	duplicate.Header.Set("Cookie", "__Host-karaoke_session=a; __Host-karaoke_session=b")
	if w := call(duplicate); w.Code != http.StatusBadRequest || calls.Load() != 1 {
		t.Fatalf("duplicate account credential accepted: %d calls=%d", w.Code, calls.Load())
	}
	duplicateCSRF := request(1)
	duplicateCSRF.Header.Add("X-Karaoke-CSRF", "another")
	if w := call(duplicateCSRF); w.Code != http.StatusForbidden || calls.Load() != 1 {
		t.Fatalf("duplicate CSRF accepted: %d calls=%d", w.Code, calls.Load())
	}
	upload := func() *http.Request {
		r := request(recordingFrameSize*2 + 37)
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Method = http.MethodPut
		r.URL.Path = recordingsPath + "/" + testPeerID + "/content"
		return r
	}
	unbounded := upload()
	unbounded.ContentLength = -1
	if w := call(unbounded); w.Code != http.StatusBadRequest || calls.Load() != 1 {
		t.Fatalf("unknown-length upload accepted: %d", w.Code)
	}
	oversized := upload()
	oversized.ContentLength = store.MaxRecordingBytes + 1
	if w := call(oversized); w.Code != http.StatusRequestEntityTooLarge || calls.Load() != 1 {
		t.Fatalf("oversized upload accepted: %d", w.Code)
	}
	forged := upload()
	forged.Header.Set(recordingFrameHeader, "attacker")
	if w := call(forged); w.Code != http.StatusForbidden || calls.Load() != 1 {
		t.Fatalf("client framing accepted: %d", w.Code)
	}
	if w := call(upload()); w.Code != http.StatusOK || calls.Load() != 2 {
		t.Fatalf("upload failed: %d calls=%d", w.Code, calls.Load())
	}
	ready := request(2)
	ready.URL.Path = recordingsPath + "/" + testPeerID + "/finalize"
	if w := call(ready); w.Code != http.StatusOK || calls.Load() != 3 {
		t.Fatalf("recording completion response: %d calls=%d", w.Code, calls.Load())
	}
	current.set(store.PublicIngress{NodeID: testPeerID, PublicOrigin: "https://entry.example", Generation: 10}, nil)
	if w := call(request(1)); w.Code != http.StatusForbidden || calls.Load() != 3 {
		t.Fatalf("stale ingress issued ticket: %d calls=%d", w.Code, calls.Load())
	}
	if w := call(upload()); w.Code != http.StatusForbidden || calls.Load() != 3 {
		t.Fatalf("stale ingress admitted upload: %d calls=%d", w.Code, calls.Load())
	}
}

func TestRecordingTicketSlotsDoNotStarveOtherRoutes(t *testing.T) {
	recordingTicketIngressSlot <- struct{}{}
	defer func() { <-recordingTicketIngressSlot }()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	h := testProxy(t, server)
	h.recordingTicketReady = true
	if w := invoke(h, http.MethodPost, recordingTicketPath, "{}"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("ticket limit not enforced: %d", w.Code)
	}
	if w := invoke(h, http.MethodPost, "/api/v1/media/network-observation", "{}"); w.Code != http.StatusNoContent {
		t.Fatalf("ticket occupied observation capacity: %d", w.Code)
	}

	recordingTicketMasterSlot <- struct{}{}
	defer func() { <-recordingTicketMasterSlot }()
	v, _, _ := fixtureVerifier(t, "https://master.example")
	v.recordingTicketReady = true
	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	})
	w := newRecorder()
	v.Wrap(next).ServeHTTP(w, signedFixtureFor(t, "https://master.example", http.MethodPost, recordingTicketPath))
	if reached || w.Code != http.StatusServiceUnavailable {
		t.Fatalf("Master ticket limit not enforced: %d", w.Code)
	}
	w = newRecorder()
	v.Wrap(next).ServeHTTP(w, signedFixtureFor(t, "https://master.example", http.MethodPost, "/api/v1/media/playback"))
	if !reached || w.Code != http.StatusNoContent {
		t.Fatalf("ticket occupied playback capacity: %d", w.Code)
	}
}

func TestRecordingTicketUsesIndependentPoolsAndTransport(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	h := testProxy(t, server)
	defer h.CloseIdleConnections()
	h.recordingTicketReady = true
	if h.ticketTransport == h.transport || h.ticketTransport.ResponseHeaderTimeout != recordingTicketTimeout {
		t.Fatal("ticket shares the short ordinary response deadline")
	}
	for i := 0; i < cap(h.bodies); i++ {
		h.bodies <- struct{}{}
	}
	for i := 0; i < cap(h.controls); i++ {
		h.controls <- struct{}{}
	}
	for i := 0; i < cap(h.controlResponses); i++ {
		h.controlResponses <- struct{}{}
	}
	if w := invoke(h, http.MethodPost, recordingTicketPath, "{}"); w.Code != http.StatusNoContent {
		t.Fatalf("ordinary pool saturation blocked isolated ticket: %d", w.Code)
	}
}

func TestRecordingTicketRequiresMasterReadDeadlineAndDoesNotRetry(t *testing.T) {
	v, _, _ := fixtureVerifier(t, "https://master.example")
	v.recordingTicketReady = true
	reached := false
	w := httptest.NewRecorder() // Does not support SetReadDeadline.
	v.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })).ServeHTTP(
		w, signedFixtureFor(t, "https://master.example", http.MethodPost, recordingTicketPath),
	)
	if reached || w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unbounded Master ticket read accepted: %d", w.Code)
	}
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		panic(http.ErrAbortHandler) // Commit outcome is unknown to the caller.
	}))
	defer server.Close()
	h := testProxy(t, server)
	defer h.CloseIdleConnections()
	h.recordingTicketReady = true
	if got := invoke(h, http.MethodPost, recordingTicketPath, "{}"); got.Code != http.StatusBadGateway || calls.Load() != 1 {
		t.Fatalf("uncertain ticket was retried or accepted: %d calls=%d", got.Code, calls.Load())
	}
}

func TestRecordingTicketRejectsTamperedSignedInputs(t *testing.T) {
	const master = "https://master.example"
	for _, change := range []string{"body", "csrf", "cookie", "path"} {
		t.Run(change, func(t *testing.T) {
			v, _, _ := fixtureVerifier(t, master)
			v.recordingTicketReady = true
			path := recordingTicketPath
			if change == "path" {
				path = recordingsPath + "/" + testPeerID + "/finalize"
			}
			r := signedFixtureFor(t, master, http.MethodPost, path)
			switch change {
			case "body":
				body := `{"nonce":"abd"}`
				r.Body = io.NopCloser(strings.NewReader(body))
				r.ContentLength = int64(len(body))
			case "csrf":
				r.Header.Set("X-Karaoke-CSRF", "tampered")
			case "cookie":
				r.Header.Set("Cookie", "__Host-karaoke_session=tampered")
			case "path":
				r.URL.Path = recordingsPath + "/" + strings.Repeat("b", 32) + "/finalize"
			}
			reached := false
			w := newRecorder()
			v.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })).ServeHTTP(w, r)
			if reached || w.Code != http.StatusForbidden {
				t.Fatalf("tampered %s accepted: %d", change, w.Code)
			}
		})
	}
}
