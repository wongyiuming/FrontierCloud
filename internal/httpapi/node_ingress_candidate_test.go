package httpapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/frontiercloud/internal/network"
	"github.com/wongyiuming/frontiercloud/internal/node"
	"github.com/wongyiuming/frontiercloud/internal/protocol"
	"github.com/wongyiuming/frontiercloud/internal/recording"
	"github.com/wongyiuming/frontiercloud/internal/store"
	"github.com/wongyiuming/frontiercloud/internal/store/sqlite"
)

type candidateHTTPTransport struct {
	*clusterHTTP
	master *node.Service
	fail   bool
}

type candidateMasterHTTPTransport struct {
	*clusterHTTP
	follower *node.Service
}

func (t *candidateMasterHTTPTransport) ProbeNativeMediaEndpoint(ctx context.Context, origin string) error {
	router := t.routers[origin]
	if router == nil {
		return errors.New("unknown media endpoint")
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, origin+"/internal/v1/media/"+strings.Repeat("0", 64), nil))
	if w.Code != http.StatusUnauthorized {
		return errors.New("expected media admission denial")
	}
	return nil
}

// Exercise the actual signed owner probe, including its separate synthetic
// capability, on the candidate origin without contacting a running node.
func (t *candidateMasterHTTPTransport) ProbeNativePlainMedia(ctx context.Context, origin, relationship, credential, challenge, token string) (map[string]any, error) {
	router := t.routers[origin]
	if router == nil {
		return nil, errors.New("unknown probe endpoint")
	}
	route := node.NativePlainMediaProbePath
	headers, err := protocol.AuthHeaders(credential, relationship, http.MethodGet, route, nil, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	r := httptest.NewRequest(http.MethodGet, origin+route, nil).WithContext(ctx)
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	r.Header.Set("X-Fc-Plain-Probe", challenge)
	r.Header.Set("X-Media-Capability", token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		return nil, errors.New("media probe failed")
	}
	var result map[string]any
	if err := controlJSON(w.Body.Bytes(), &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (t *candidateMasterHTTPTransport) CandidatePublic(ctx context.Context, origin string, body []byte, headers http.Header) (map[string]any, error) {
	u, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	signed, err := t.follower.VerifyCandidatePublicProbe(ctx, u.Host, headers, body)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(signed)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := controlJSON(raw, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (t *candidateHTTPTransport) CandidateEdge(ctx context.Context, origin string, body []byte, headers http.Header) (map[string]any, error) {
	if t.fail || origin != "https://master.test" {
		return nil, errors.New("unavailable")
	}
	signed, err := t.master.VerifyCandidateEdge(ctx, headers, body)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(signed)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := controlJSON(raw, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func TestCandidateControlHTTPRequiresPairAndDoesNotSelect(t *testing.T) {
	ctx := context.Background()
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	masterRouter, masterDB, masterDir, masterPublic, master := clusterFixture(t, "https://master.test", transport, false)
	followerRouter, followerDB, followerDir, followerPublic, follower := clusterFixture(t, "https://follower.test", transport, true)
	if _, err := master.Promote(ctx, "Master", "https://master.test", 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := follower.Promote(ctx, "Follower", "https://follower.test", 0, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if err := follower.ConfigureFollowerIngressCandidate("https://candidate.test"); err != nil {
		t.Fatal(err)
	}
	transport.routers["https://candidate.test"] = followerRouter
	pkg, err := follower.CreatePair(ctx, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := master.ImportPair(ctx, pkg, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	relation, err := masterDB.Nodes().Relationship(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := master.Tick(ctx, relation); err != nil {
		t.Fatal(err)
	}
	routing := masterDB.Nodes().(store.PublicRoutingRepository)
	before, err := routing.PublicIngress(ctx)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := node.Initialize(ctx, followerDB.Nodes(), filepath.Join(followerDir, "secrets"))
	if err != nil {
		t.Fatal(err)
	}
	edge := &candidateHTTPTransport{clusterHTTP: transport, master: master}
	candidate := node.NewService(followerDB.Nodes(), identity, edge)
	if err := candidate.ConfigureFollowerIngressCandidate("https://candidate.test"); err != nil {
		t.Fatal(err)
	}
	resolver, err := network.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	RegisterNodeIngressCandidateProbe(followerRouter, followerPublic.settings, resolver, candidate)
	masterIdentity, err := node.Initialize(ctx, masterDB.Nodes(), filepath.Join(masterDir, "secrets"))
	if err != nil {
		t.Fatal(err)
	}
	probeMaster := node.NewService(masterDB.Nodes(), masterIdentity, &candidateMasterHTTPTransport{clusterHTTP: transport, follower: follower})
	if origin, err := probeMaster.VerifyFollowerIngressProxy(ctx, id); err != nil || origin != "https://candidate.test" {
		t.Fatal("authenticated control probe", origin, err)
	}
	if origin, err := probeMaster.CheckPublicIngressCandidate(ctx, relation.PeerID); err != nil || origin != "https://candidate.test" {
		t.Fatal("administrator candidate check", origin, err)
	}
	if after, err := routing.PublicIngress(ctx); err != nil || after != before {
		t.Fatal("probe selected ingress", after, err)
	}
	probeRequest := httptest.NewRequest(http.MethodPost, "https://follower.test/internal/v1/public-ingress-probe", nil)
	response := httptest.NewRecorder()
	followerRouter.ServeHTTP(response, probeRequest)
	if response.Code != http.StatusUnauthorized {
		t.Fatal("anonymous probe accepted", response.Code)
	}
	edge.fail = true
	if _, err := probeMaster.VerifyFollowerIngressProxy(ctx, id); err == nil {
		t.Fatal("unreachable Master edge accepted")
	}

	t.Run("explicit selection and authenticated range read", func(t *testing.T) {
		edge.fail = false
		if err := probeMaster.ConfigurePublicOrigin(before.PublicOrigin); err != nil {
			t.Fatal(err)
		}
		if err := probeMaster.ConfigureIngressSelectionReadiness(ctx, masterPublic.media.AcquireIngressRead); err != nil {
			t.Fatal(err)
		}
		probeMaster.ConfigureMasterRelayObservation(probeMaster.MasterRelayObservationValid)
		if err := probeMaster.ConfigureMasterResourceReadiness("", probeMaster.VerifyMasterResourceReadiness); err != nil {
			t.Fatal(err)
		}
		masterPublic.ConfigureNetwork(probeMaster)
		masterPublic.media.ConfigureCluster(masterDB.Nodes(), masterDB.Pool(), probeMaster)
		policy, err := probeMaster.ConfirmNativeTransport(ctx, before.NodeID, "Relay", 0, store.NodeAudit{})
		if err != nil {
			t.Fatal(err)
		}
		selected, err := probeMaster.SelectPublicIngressAtOrigin(ctx, relation.PeerID, before.Generation, "https://candidate.test", store.NodeAudit{})
		if err != nil || selected.Generation != before.Generation+1 {
			t.Fatal("selection", selected, err)
		}
		RegisterKaraokeAccounts(masterRouter, masterPublic.accounts.service, masterPublic, nil, masterPublic.accounts.resolver)
		for _, path := range []string{"/api/v1/karaoke/account/flow", "/api/v1/karaoke/account/profile", "/account"} {
			w := request(masterRouter, "GET", "https://master.test"+path, "")
			if w.Code != 403 || len(w.Result().Cookies()) != 0 {
				t.Fatal("previous Master entry remained active", path, w.Code)
			}
		}
		proxy := karaokeIngressProxy(t, masterRouter, probeMaster, selected)
		const route = "/api/v1/media/stream?file_path=music%2Fartist%2Fsong.mp3"
		get := func() *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodGet, route, nil)
			r.Host, r.TLS = "candidate.test", &tls.ConnectionState{}
			withViewer(r)
			r.Header.Set("Range", "bytes=2-5")
			w := httptest.NewRecorder()
			proxy.ServeHTTP(karaokeIngressRecorder{w}, r)
			return w
		}
		if w := get(); w.Code != http.StatusServiceUnavailable {
			t.Fatalf("unprepared Relay accepted: %d", w.Code)
		}
		if err := probeMaster.PrepareMasterResourcePolicy(ctx); err != nil {
			t.Fatal("Relay readiness", err)
		}
		edge.fail = true // media reads must never launch another live probe
		if w := get(); w.Code != http.StatusPartialContent || w.Body.String() != "2345" || w.Header().Get("Content-Range") != "bytes 2-5/10" {
			t.Fatalf("peer range read: %d %q", w.Code, w.Body)
		}
		seek := httptest.NewRequest(http.MethodGet, route, nil)
		seek.Host, seek.TLS = "candidate.test", &tls.ConnectionState{}
		withViewer(seek)
		seek.Header.Set("Accept", seekAccept)
		result := httptest.NewRecorder()
		proxy.ServeHTTP(karaokeIngressRecorder{result}, seek)
		if result.Code != http.StatusNoContent || result.Body.Len() != 0 {
			t.Fatal("selected entry lost the MP3 seek request", result.Code)
		}
		checkSelectedEntryBrowser(t, proxy, masterRouter, route, "Relay")
		if os.Getenv("FC_TEST_PUBLIC_ENTRY") == "1" {
			checkSelectedStorageBrowser(t, transport, masterRouter, masterDB, masterPublic, probeMaster, selected)
		}
		// Exercise the actual Master Direct URL and its holder proof.
		const resourceOrigin = "https://resource.test"
		masterPublic.settings.MasterResourceOrigin = resourceOrigin
		if err := masterPublic.registerMasterDirect(masterRouter); err != nil {
			t.Fatal(err)
		}
		if err := probeMaster.ConfigureMasterResourceReadiness(resourceOrigin, func(_ context.Context, ingress store.PublicIngress, mode, origin string) error {
			if ingress != selected || mode != "Direct" || origin != resourceOrigin {
				return store.ErrNodeState
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := probeMaster.ConfirmNativeTransport(ctx, before.NodeID, "Direct", policy.Revision, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
		if err := probeMaster.PrepareMasterResourcePolicy(ctx); err != nil {
			t.Fatal(err)
		}
		issued := get()
		dest := issued.Header().Get("Location")
		if issued.Code != 307 || !strings.HasPrefix(dest, resourceOrigin+"/api/v1/media/master-direct/") {
			t.Fatal("Direct issue", issued.Code)
		}
		read := func(holder string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("GET", dest, nil)
			r.Header.Set("Origin", selected.PublicOrigin)
			r.Header.Set("Range", "bytes=2-5")
			if holder != "" {
				r.Header.Set(holderHeader, holder)
			}
			w := httptest.NewRecorder()
			masterRouter.ServeHTTP(w, r)
			return w
		}
		if w := read(""); w.Code != 401 {
			t.Fatal("copied Master Direct URL", w.Code)
		}
		if w := read(testHolder); w.Code != 206 || w.Body.String() != "2345" {
			t.Fatal("Master Direct", w.Code)
		}
		seek = httptest.NewRequest("GET", dest, nil)
		seek.Header.Set("Origin", selected.PublicOrigin)
		seek.Header.Set("Accept", seekAccept)
		seek.Header.Set(holderHeader, testHolder)
		result = httptest.NewRecorder()
		masterRouter.ServeHTTP(result, seek)
		if result.Code != http.StatusNoContent || result.Header().Get("Access-Control-Allow-Origin") != selected.PublicOrigin {
			t.Fatal("Master Direct seek", result.Code)
		}
		checkSelectedEntryBrowser(t, proxy, masterRouter, route, "Direct")
		if _, err := probeMaster.SelectPublicIngress(ctx, before.NodeID, selected.Generation, store.NodeAudit{}); err != nil {
			t.Fatal("restore Master", err)
		}
		if w := read(testHolder); w.Code != 401 {
			t.Fatal("old Master Direct proof survived selection", w.Code)
		}
		if w := get(); w.Code != http.StatusForbidden {
			t.Fatalf("stale peer read: %d", w.Code)
		}
	})
}

// Neither storage owner is the selected entry or the Master. Exercise real
// pairing, acknowledged policies and admission with the ordinary viewer.
func checkSelectedStorageBrowser(t *testing.T, transport *clusterHTTP, router *gin.Engine, db *sqlite.Store, public *Public, master *node.Service, ingress store.PublicIngress) {
	t.Helper()
	ctx := t.Context()
	root, err := os.OpenRoot(filepath.Join(public.settings.DataRoot, "recordings"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	volume, err := recording.New(root, db.Recordings(), db.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	master.ConfigureVolumes(db.Pool(), public.media, root)
	manager := recording.NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), master, volume)
	RegisterKaraokeRecordings(router, public.accounts, manager, volume)
	master.ConfigureNativeTransportReadiness(master.VerifyNativeTransportReadiness)
	data := []byte("ID33456789")
	if file := os.Getenv("FC_TEST_SILENCE_MP3"); file != "" {
		data, err = os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"Direct", "Relay"} {
		site := strings.ToLower(mode)
		origin := "https://" + site + "-storage.test"
		owner, _, _, _, storage := clusterFixture(t, origin, transport, true, mode == "Direct")
		identity, err := storage.Promote(ctx, "Follower", origin, 0, store.NodeAudit{})
		if err != nil {
			t.Fatal(err)
		}
		if mode == "Direct" {
			const resource = "https://storage-resource.test"
			if err := storage.ConfigureFollowerResourceOrigin(resource); err != nil {
				t.Fatal(err)
			}
			transport.routers[resource] = owner
		}
		storage.ConfigureNativeTransportReadiness(storage.VerifyNativeTransportReadiness)
		pair, err := storage.CreatePair(ctx, store.NodeAudit{})
		if err != nil {
			t.Fatal(err)
		}
		id, err := master.ImportPair(ctx, pair, store.NodeAudit{})
		if err != nil {
			t.Fatal(err)
		}
		cfg := store.ResourceConfiguration{}
		cfg.Storage.Enabled, cfg.Storage.Allocation = true, 5*store.GiB
		if err = db.Pool().ConfigureMember(ctx, identity.ID, cfg, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
		if err = db.Nodes().SetRelationshipMode(ctx, id, mode, false, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
		if _, err = master.ConfirmNativeTransport(ctx, identity.ID, mode, 0, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
		// First exchange advertises capabilities. The next applies the policy.
		for range 2 {
			rel, err := db.Nodes().Relationship(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if err = master.Tick(ctx, rel); err != nil {
				t.Fatal(err)
			}
		}
		policy, err := db.Nodes().(store.PublicRoutingRepository).NativeTransport(ctx, identity.ID)
		if err != nil || policy.State != "applied" || policy.EffectiveTransport != mode {
			t.Fatal("storage policy", mode, policy.State, err)
		}
		// The empty Direct owner has less usage than the populated Master.
		// Reserve the recording before adding the silent track to that owner.
		if mode == "Direct" {
			proxy := karaokeIngressProxy(t, router, master, ingress)
			checkSelectedEntryBrowser(t, proxy, owner, "/api/v1/karaoke/account/recordings", "StorageRecording")
		}
		up, err := db.Pool().ReserveUpload(ctx, "music/"+site+"/song.mp3", site, int64(len(data)), 20*store.GiB, store.AdminAudit{})
		if err != nil || up.MemberID != identity.ID {
			t.Fatal("storage placement", mode, err)
		}
		if _, err = master.UploadStorage(ctx, up, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		if _, err = public.media.FinalizeMasterUpload(ctx, up.ID, store.AdminAudit{}); err != nil {
			t.Fatal(err)
		}
		var edge http.Handler = router
		if mode == "Relay" {
			previous := public.settings.NginxMedia
			public.settings.NginxMedia = true
			defer func() { public.settings.NginxMedia = previous }()
			edge = fixtureMediaRelay(router, owner, up.MediaID)
		}
		proxy := karaokeIngressProxy(t, edge, master, ingress)
		checkSelectedEntryBrowser(t, proxy, owner, "/api/v1/media/stream?resource_id="+up.MediaID, "Storage"+mode)
	}
}

// Simulate the internal-media.conf redirect only for this fixture object.
// The owner still verifies the Master's capability and serves its own file.
func fixtureMediaRelay(master, owner http.Handler, object string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/media/stream" {
			master.ServeHTTP(w, r)
			return
		}
		out := httptest.NewRecorder()
		master.ServeHTTP(out, r)
		if out.Code != http.StatusOK {
			w.Header().Set("Content-Type", out.Header().Get("Content-Type"))
			w.WriteHeader(out.Code)
			_, _ = w.Write(out.Body.Bytes())
			return
		}
		token, ok := strings.CutPrefix(out.Header().Get("X-Accel-Redirect"), "/_relay_media/relay-storage.test/443/"+object+"/")
		if !ok || token == "" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		read := httptest.NewRequestWithContext(r.Context(), r.Method, "https://relay-storage.test/internal/v1/media/"+object, nil)
		read.Header.Set("X-Media-Capability", token)
		for _, name := range []string{"Accept", "Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
			if value := r.Header.Get(name); value != "" {
				read.Header.Set(name, value)
			}
		}
		owner.ServeHTTP(w, read)
	})
}
