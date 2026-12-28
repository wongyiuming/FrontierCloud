package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// Supply a generated silent MP3 to exercise the native decoder over distinct
// TLS origins. Only the browser resolver sees the reserved test hostnames.
func TestDirectInChromium(t *testing.T) {
	file := os.Getenv("FC_TEST_SILENCE_MP3")
	if file == "" {
		t.Skip("provide a generated 90-second silent MP3")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	const origin = "https://master.test"
	const owner = "https://follower.test"
	main, db, _, public, master := clusterFixture(t, origin, transport, false)
	remote, _, _, _, storage := clusterFixture(t, owner, transport, true)
	if _, err = master.Promote(ctx, "Master", origin, 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, err = storage.Promote(ctx, "Follower", owner, 0, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	pair, err := storage.CreatePair(ctx, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := master.ImportPair(ctx, pair, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	rel, err := db.Nodes().Relationship(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.ResourceConfiguration{}
	cfg.Storage.Enabled = true
	cfg.Storage.Allocation = 5 * store.GiB
	if err = db.Pool().ConfigureMember(ctx, rel.PeerID, cfg, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if err = db.Nodes().SetRelationshipMode(ctx, id, "Direct", false, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	rel, err = db.Nodes().Relationship(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = master.Tick(ctx, rel); err != nil {
		t.Fatal(err)
	}
	const name = "music/remote/silence.mp3"
	n := int64(len(data))
	up, err := db.Pool().ReserveUpload(ctx, name, "direct", n, 20*store.GiB, store.AdminAudit{})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := master.StorageCapability(ctx, up, "upload")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", owner+"/internal/v1/storage/"+up.MediaID, bytes.NewReader(data))
	req.Header.Set("X-Storage-Capability", grant)
	req.Header.Set("Origin", origin)
	upload := httptest.NewRecorder()
	remote.ServeHTTP(upload, req)
	if upload.Code != 200 {
		t.Fatal(upload.Code)
	}
	stat, err := master.Call(ctx, rel, "/internal/v1/storage/"+up.MediaID+"/stat", map[string]any{"path": name})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool().FinalizeUpload(ctx, up.ID, up.MediaID, n, stat["etag"].(string), store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	w := request(main, "GET", "/api/v1/media/catalog/media?media_type=music&path=music%2Fremote&playback_session_id=test", "")
	var catalog struct{ Entries []media.Track }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || len(catalog.Entries) != 1 {
		t.Fatal("catalog", w.Code)
	}
	target, err := url.Parse(catalog.Entries[0].URL)
	if err != nil || target.IsAbs() {
		t.Fatal("unexpected catalog URL")
	}
	RegisterKaraokeAccounts(main, public.accounts.service, public, nil, public.accounts.resolver)
	site := httptest.NewTLSServer(main)
	defer site.Close()
	var mu sync.Mutex
	var lastURL, holder string
	var preflights, reads int
	edge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("browser credentials leaked to storage")
		}
		mu.Lock()
		if r.Method == "OPTIONS" {
			preflights++
		}
		if r.Method == "GET" && r.Header.Get(holderHeader) != "" {
			lastURL = owner + r.URL.RequestURI()
			holder = r.Header.Get(holderHeader)
			reads++
		}
		mu.Unlock()
		remote.ServeHTTP(w, r)
	}))
	defer edge.Close()
	launch := exec.CommandContext(ctx, "node", "tests/media_browser.mjs", site.Listener.Addr().String(), edge.Listener.Addr().String(), target.RequestURI())
	launch.Dir = "../.."
	launch.Stdout = os.Stdout
	launch.Stderr = os.Stderr
	if err = launch.Run(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if reads == 0 || preflights == 0 || !validHolder(holder) {
		t.Fatal("missing cross-origin read", reads, preflights)
	}
	t.Logf("storage reads %d, CORS preflights %d", reads, preflights)
	for _, method := range []string{"GET", "HEAD"} {
		replay := httptest.NewRequest(method, lastURL, nil)
		replay.Header.Set(holderHeader, holder)
		replay.Header.Set("Range", "bytes=128-255")
		replay.Header.Set("If-None-Match", "*")
		denied := httptest.NewRecorder()
		remote.ServeHTTP(denied, replay)
		if denied.Code != http.StatusUnauthorized || denied.Header().Get("ETag") != "" || strings.Contains(denied.Body.String(), "ID3") {
			t.Fatal("revoked replay", method, denied.Code)
		}
	}
}

// The selected peer and Master resource endpoint have separate browser
// origins. Check the exact final bytes as well as cross-origin isolation.
func checkSelectedEntryBrowser(t *testing.T, proxy, master http.Handler, route, mode string) {
	if os.Getenv("FC_TEST_PUBLIC_ENTRY") != "1" {
		return
	}
	t.Run("Chromium"+mode, func(t *testing.T) {
		site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.RemoteAddr = "192.0.2.179:54321"
			proxy.ServeHTTP(w, r)
		}))
		defer site.Close()
		edge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
				t.Error("entry credentials leaked to Master resource site")
			}
			master.ServeHTTP(w, r)
		}))
		defer edge.Close()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", "tests/media_browser.mjs", site.Listener.Addr().String(), edge.Listener.Addr().String(), route, mode)
		cmd.Dir = "../.."
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	})
}
