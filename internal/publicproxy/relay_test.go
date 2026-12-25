package publicproxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestResourceConditionalAndRangeAreBoundToPeerProof(t *testing.T) {
	const master = "https://master.example"
	for _, path := range []string{"/api/v1/media/stream?file_path=music%2Fsong.mp3", "/api/v1/karaoke/stream?media=track", recordingsPath + "/" + testPeerID + "/stream"} {
		for _, name := range []string{"If-Range", "Range"} {
			v, _, _ := fixtureVerifier(t, master)
			r := signedFixtureFor(t, master, http.MethodGet, path)
			r.Header.Set(name, "tampered")
			w := httptest.NewRecorder()
			v.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("modified relay proof reached reader") })).ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("modified %s admitted: %d", name, w.Code)
			}
		}
	}
}

func TestRelayHTTP2RequiresEmptyRequestBody(t *testing.T) {
	path := "/api/v1/media/stream?file_path=music%2Fsong.mp3"
	var upstreamCalls atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		if r.URL.RequestURI() != path || r.Header.Get("Range") != "bytes=1-1" || r.Body != http.NoBody {
			t.Error("upstream request did not preserve the path, range and empty body")
		}
		w.Header().Set("Cache-Control", "private, max-age=27, must-revalidate")
		w.Header().Set("Content-Range", "bytes 1-1/3")
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(http.StatusPartialContent)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "x")
		}
	}))
	defer upstream.Close()
	h := testProxy(t, upstream)
	defer h.CloseIdleConnections()
	entry := httptest.NewUnstartedServer(h)
	entry.EnableHTTP2 = true
	entry.StartTLS()
	defer entry.Close()

	for _, tc := range []struct {
		name, method string
		body         io.Reader
		wantStatus   int
		wantBody     string
	}{
		{"empty GET", http.MethodGet, nil, http.StatusPartialContent, "x"},
		{"empty HEAD", http.MethodHead, nil, http.StatusPartialContent, ""},
		{"declared body", http.MethodGet, strings.NewReader("x"), http.StatusBadRequest, "Bad Request\n"},
		{"undeclared body", http.MethodGet, io.NopCloser(strings.NewReader("x")), http.StatusBadRequest, "Bad Request\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, tc.method, entry.URL+path, tc.body)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = "entry.example"
			req.Header.Set("Range", "bytes=1-1")
			resp, err := entry.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.ProtoMajor != 2 || resp.StatusCode != tc.wantStatus || string(body) != tc.wantBody {
				t.Fatalf("response %s %d %q, read error %v", resp.Proto, resp.StatusCode, body, err)
			}
			if tc.wantStatus == http.StatusPartialContent && resp.Header.Get("Cache-Control") != "private, max-age=27, must-revalidate" {
				t.Fatal("lost bounded playback cache policy")
			}
			if tc.wantStatus == http.StatusPartialContent && resp.Header.Get("Content-Range") != "bytes 1-1/3" {
				t.Fatal("partial response lost its range")
			}
		})
	}
	if count := upstreamCalls.Load(); count != 2 {
		t.Fatalf("upstream received %d requests, want 2", count)
	}
}

// Four slow resource streams occupy only relay capacity. Control requests keep
// their separate transport and slots, and closing browsers cancels upstream.
func TestRelayStreamingBackpressureCancellationAndControlIsolation(t *testing.T) {
	started := make(chan struct{}, 4)
	cancelled := make(chan struct{}, 4)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/media/admin-handoff/authorize" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{}`)
			return
		}
		if !resourceRoute(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.WriteString(w, "x")
		w.(http.Flusher).Flush()
		started <- struct{}{}
		<-r.Context().Done()
		cancelled <- struct{}{}
	}))
	defer server.Close()
	h := testProxy(t, server)
	defer h.CloseIdleConnections()
	entry := httptest.NewServer(h)
	defer entry.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	client := entry.Client()
	path := "/api/v1/media/stream?file_path=music%2Fsong.mp3"
	request := func(method, target string) *http.Request {
		r, err := http.NewRequestWithContext(ctx, method, entry.URL+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = "entry.example"
		return r
	}
	var opened []*http.Response
	for i := 0; i < 4; i++ {
		response, err := client.Do(request(http.MethodGet, path))
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatal("relay failed", response, err)
		}
		opened = append(opened, response)
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("upstream did not stream")
		}
	}
	fifth, err := client.Do(request(http.MethodGet, path))
	if err != nil {
		t.Fatal(err)
	}
	_ = fifth.Body.Close()
	if fifth.StatusCode != http.StatusServiceUnavailable {
		t.Fatal("relay capacity exceeded", fifth.StatusCode)
	}
	control, err := client.Do(request(http.MethodPost, "/api/v1/media/admin-handoff/authorize"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, control.Body)
	_ = control.Body.Close()
	if control.StatusCode != http.StatusOK {
		t.Fatal("relay streams blocked control", control.StatusCode)
	}
	for _, response := range opened {
		_ = response.Body.Close()
	}
	for i := 0; i < 4; i++ {
		select {
		case <-cancelled:
		case <-ctx.Done():
			t.Fatal("browser cancellation did not stop upstream")
		}
	}
}

func TestResourceDirectRequiresUniquePlacementID(t *testing.T) {
	id := strings.Repeat("a", 64)
	for header, target := range map[string]string{
		"X-Media-Resource-ID": "/api/v1/media/master-direct/",
		"X-Media-Object-ID":   "/internal/v1/media/",
	} {
		t.Run(header, func(t *testing.T) {
			const path = "/api/v1/media/stream"
			response := &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: make(http.Header)}
			response.Header.Set("Location", "https://owner.example"+target+id+"?token=payload.signature")
			if validResourceResponse(path, response) {
				t.Fatal("redirect without a placement ID was accepted")
			}
			response.Header.Set(header, id)
			if !validResourceResponse(path, response) {
				t.Fatal("matching placement ID was rejected")
			}
			response.Header.Add(header, id)
			if validResourceResponse(path, response) {
				t.Fatal("redirect with duplicate placement IDs was accepted")
			}
		})
	}
}

func TestResourceDirectRedirectsStayInAuthenticatedScope(t *testing.T) {
	object, resource := strings.Repeat("d", 64), strings.Repeat("b", 64)
	recording := recordingsPath + "/" + testPeerID + "/download"
	media := "/api/v1/media/stream?resource_id=" + resource
	const owner = "https://owner.example"
	const token = "?token=payload.signature"
	follower := owner + "/internal/v1/media/" + object + token
	master := owner + "/api/v1/media/master-direct/" + resource + token
	private := owner + "/internal/v1/recordings/" + testPeerID + token
	for _, tc := range []struct {
		name, method, path, location string
		ok                           bool
	}{
		{"owner", http.MethodGet, media, follower, true},
		{"Master", http.MethodHead, media, master, true},
		{"private", http.MethodGet, recording, private, true},
		{"wrong object", http.MethodGet, media, owner + "/internal/v1/media/" + resource + token, false},
		{"wrong resource", http.MethodGet, media, owner + "/api/v1/media/master-direct/" + object + token, false},
		{"wrong recording", http.MethodGet, recording, owner + "/internal/v1/recordings/" + strings.Repeat("b", 32) + token, false},
		{"credential injection", http.MethodGet, media, strings.Replace(follower, "https://", "https://user@", 1), false},
		{"foreign API", http.MethodGet, recording, follower, false},
		{"unsecured", http.MethodGet, media, strings.Replace(master, "https://", "http://", 1), false},
		{"extra query", http.MethodGet, media, follower + "&redirect=1", false},
		{"no capability", http.MethodGet, media, strings.TrimSuffix(master, token), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != tc.path || r.Method != tc.method {
					t.Error("resource request was rewritten")
				}
				expectedCookie := ""
				if tc.path == recording {
					expectedCookie = "__Host-karaoke_session=private"
				}
				if r.Header.Get("Cookie") != expectedCookie || r.Header.Get("Authorization") != "" {
					t.Error("resource credentials escaped their scope")
				}
				w.Header().Set("X-Media-Resource-ID", resource)
				w.Header().Set("X-Media-Object-ID", object)
				w.Header().Set("X-Media-Owner-ID", testPeerID)
				w.Header().Set("Set-Cookie", "admin=secret")
				w.Header().Set("Location", tc.location)
				w.WriteHeader(http.StatusTemporaryRedirect)
			}))
			defer server.Close()
			h := testProxy(t, server)
			defer h.CloseIdleConnections()
			r := incoming(tc.method, tc.path, nil)
			r.Header.Set("Cookie", "admin=private; __Host-karaoke_session=private")
			r.Header.Set("Authorization", "Bearer secret")
			w := newRecorder()
			h.ServeHTTP(w, r)
			for _, name := range []string{"X-Media-Resource-ID", "X-Media-Object-ID", "X-Media-Owner-ID"} {
				if len(w.Header().Values(name)) != 0 {
					t.Fatalf("private %s reached the browser", name)
				}
			}
			if tc.ok {
				if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != tc.location || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Referrer-Policy") != "no-referrer" {
					t.Fatalf("bad direct response: %d", w.Code)
				}
			} else if w.Code != http.StatusBadGateway || w.Header().Get("Location") != "" {
				t.Fatalf("unsafe upstream redirect accepted: %d", w.Code)
			}
		})
	}
}
