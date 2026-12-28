package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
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
		checkSelectedEntryBrowser(t, proxy, masterRouter, route, "Relay")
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
