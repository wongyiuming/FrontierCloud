package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/vault"
)

// listTransportMismatch models a catalog list read whose placement transport is
// stale. Resource resolution must supply the classification used by a plan.
type listTransportMismatch struct{ store.PoolRepository }

func (p listTransportMismatch) Resources(ctx context.Context, path string, exact bool) ([]store.GlobalMedia, error) {
	rows, err := p.PoolRepository.Resources(ctx, path, exact)
	for i := range rows {
		rows[i].Transport = "Relay"
	}
	return rows, err
}

type catalogPolicyReader struct {
	store.NodeRepository
	mode  string
	reads int
}

func (r *catalogPolicyReader) ExistingNativeTransport(_ context.Context, owner string) (store.NativeTransportPolicy, error) {
	r.reads++
	if r.mode == "" {
		return store.NativeTransportPolicy{}, store.ErrNodeState
	}
	return store.NativeTransportPolicy{MemberID: owner, ConfiguredTransport: r.mode, AppliedTransport: r.mode,
		EffectiveTransport: r.mode, AppliedOrigin: "https://resource.test", Revision: 2, State: "applied"}, nil
}

func TestCatalogTransportByOwnerDoesNotPolluteCache(t *testing.T) {
	ctx := t.Context()
	_, db, svc := masterFixture(t)
	nodes := &catalogPolicyReader{NodeRepository: db.Nodes(), mode: "Relay"}
	svc.nodes = nodes
	svc.ConfigureCatalogCache(time.Minute)
	owner := strings.Repeat("d", 32)
	local, err := db.Nodes().ReadIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	builds := 0
	for _, mode := range []string{"Relay", "Direct", "", "Relay"} {
		nodes.mode = mode
		nodes.reads = 0
		tracks, err := svc.cachedTracks(ctx, "Master", "video", "vido/director", "session", false, func() ([]Track, error) {
			builds++
			return []Track{
				{MediaPath: "vido/director/1.mp4", ownerID: owner, Transport: "Direct"},
				{MediaPath: "vido/director/2.mp4", ownerID: owner, Transport: "Direct"},
				{MediaPath: "vido/director/3.mp4", ownerID: local.ID, Transport: "Local"},
			}, nil
		})
		if err != nil || builds != 1 || tracks[0].Transport != "Direct" || tracks[1].Transport != "Direct" {
			t.Fatal("placement cache was modified", builds, tracks, err)
		}
		tracks, err = svc.catalogTransports(ctx, tracks)
		if err != nil || nodes.reads != 1 || tracks[0].Transport != mode || tracks[1].Transport != mode || tracks[2].Transport != "Local" {
			t.Fatal("unexpected owner policy result", nodes.reads, tracks, err)
		}
		b, err := json.Marshal(tracks[:2])
		if err != nil || bytes.Contains(b, []byte(owner)) || mode == "" && bytes.Contains(b, []byte(`"transport"`)) {
			t.Fatal("unexpected public routing fields", string(b), err)
		}
	}
}

func TestDownloadPlansUseResolvedIngressTransport(t *testing.T) {
	_, db, svc := masterFixture(t)
	ctx := context.Background()
	name := "music/artist/song.mp3"
	svc.pool = listTransportMismatch{db.Pool()}
	d, err := svc.Download(ctx, []string{name})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, plan := range []func(int) ([]DownloadEntry, error){d.Plan, d.BrowserPlan} {
		entries, err := plan(1)
		if err != nil || len(entries) != 1 || entries[0].Transport != "Local" || entries[0].MediaID == "" || entries[0].ObjectID == "" {
			t.Fatal("plan did not preserve resolved local identity and transport", entries, err)
		}
	}
}

func TestDownloadPlanRejectsChangedGlobalObjectRevision(t *testing.T) {
	for _, change := range []struct {
		name, column, value string
	}{
		{"object", "object_id", strings.Repeat("e", 64)},
		{"etag", "etag", `"replacement"`},
	} {
		t.Run(change.name, func(t *testing.T) {
			_, db, svc := masterFixture(t)
			ctx := context.Background()
			d, err := svc.Download(ctx, []string{"music/artist/song.mp3"})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			entries, err := d.Plan(1)
			if err != nil || len(entries) != 1 {
				t.Fatal(entries, err)
			}
			// Simulate a revision changing between plan creation and the final
			// lookup, including changes outside the managed mutation protocol.
			if _, err = db.Database().Exec("UPDATE global_media_objects SET "+change.column+"=? WHERE media_id=?", change.value, entries[0].MediaID); err != nil {
				t.Fatal(err)
			}
			if _, err = d.PlanDelivery(entries[0].MediaID, entries[0].Snapshot, "", "", true); !errors.Is(err, store.ErrNodeState) {
				t.Fatal("stale plan authorized a different object revision", err)
			}
		})
	}
}

func TestNativeDeliveryFollowsAppliedRelationWithoutFallback(t *testing.T) {
	_, db, svc := deleteFixture(t)
	ctx := context.Background()
	secrets := filepath.Join(t.TempDir(), "secrets")
	identity, err := node.Initialize(ctx, db.Nodes(), secrets)
	if err != nil {
		t.Fatal(err)
	}
	svc.identity = identity
	if err = svc.WithPromotion(ctx, "Master", func(p store.NodePromotion) error {
		p.Endpoint, p.Allocation = "https://master.test", 10*store.GiB
		_, err := db.Nodes().PromoteIdentity(ctx, p, store.NodeAudit{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err = db.Nodes().(store.PublicRoutingRepository).ConfigurePublicOrigin("https://master.test"); err != nil {
		t.Fatal(err)
	}
	privateVault, err := vault.OpenExisting(secrets)
	if err != nil {
		t.Fatal(err)
	}
	credential := protocol.Encode(bytes.Repeat([]byte{3}, 48))
	sealed, err := privateVault.Seal(credential)
	if err != nil {
		t.Fatal(err)
	}
	relation := store.Relationship{ID: strings.Repeat("a", 32), PeerID: strings.Repeat("b", 32), Endpoint: "https://owner.test:8443", PublicKey: strings.Repeat("c", 43), Credential: sealed, Direction: "downstream", Mode: "Relay", State: "pending", Protocol: protocol.Version, CreatedAt: time.Now().Unix()}
	if err = db.Nodes().PrepareRelationship(ctx, relation, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if err = db.Nodes().ActivateRelationship(ctx, relation.ID, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Database().Exec(`UPDATE node_relationships SET status='online',summary='{"capabilities":["session-delivery-v1","media-v2","recordings-v2","storage-v2","native-transport-apply-v1"]}',last_heartbeat=? WHERE relationship_id=?`, time.Now().Unix(), relation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Database().Exec("UPDATE cluster_storage_members SET health='online' WHERE member_id=?", relation.PeerID); err != nil {
		t.Fatal(err)
	}
	name := "music/artist/song.mp3"
	rows, err := db.Pool().Resources(ctx, name, true)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	resourceID := rows[0].ID
	objectID := strings.Repeat("d", 64)
	if _, err = db.Database().Exec("UPDATE global_media_objects SET storage_member_id=?,object_id=? WHERE media_id=?", relation.PeerID, objectID, resourceID); err != nil {
		t.Fatal(err)
	}
	svc.ConfigureCluster(db.Nodes(), db.Pool(), node.NewService(db.Nodes(), identity, nil))
	svc.ConfigureCatalogCache(time.Minute)
	checkCatalog := func(t *testing.T, ctx context.Context, directory, expected string) {
		t.Helper()
		tracks, err := svc.Catalog(ctx, "music", directory, "session", false)
		if err != nil || len(tracks) != 1 || tracks[0].Transport != expected {
			t.Fatal("catalog transport", directory, expected, tracks, err)
		}
		art, err := svc.DirectoryArtwork(ctx, directory, false)
		if err != nil || len(art.MetadataTracks) != 1 || art.MetadataTracks[0].Transport != expected {
			t.Fatal("artwork candidate transport", directory, expected, art, err)
		}
	}
	policy, err := db.Nodes().(store.PublicRoutingRepository).ConfirmNativeTransport(ctx, relation.PeerID, "Direct", 0, store.NodeAudit{})
	if err != nil || policy.State != "blocked" || policy.ConfiguredTransport != "Direct" || policy.EffectiveTransport != "Relay" {
		t.Fatal("desired policy was treated as applied", policy, err)
	}
	blockedDelivery, err := svc.Delivery(ctx, name, resourceID, "", "", true, true)
	if err != nil || blockedDelivery.Relay == "" || blockedDelivery.Redirect != "" {
		t.Fatal("blocked policy changed the actual resource path", blockedDelivery, err)
	}
	checkCatalog(t, ctx, "music/artist", "Relay")
	for _, mode := range []string{"Direct", "Relay"} {
		// Deliberately leave the placement field contradictory. The active
		// relationship is the current legacy applied route in this stage.
		if _, err = db.Database().Exec("UPDATE node_relationships SET mode=? WHERE relationship_id=?", mode, relation.ID); err != nil {
			t.Fatal(err)
		}
		storageMode := "Direct"
		if mode == "Direct" {
			storageMode = "Relay"
		}
		if _, err = db.Database().Exec("UPDATE cluster_storage_members SET transport=? WHERE member_id=?", storageMode, relation.PeerID); err != nil {
			t.Fatal(err)
		}
		checkCatalog(t, ctx, "music/artist", mode)
		delivery, err := svc.Delivery(ctx, name, resourceID, "", "", true, true)
		if err != nil || delivery.Stream != nil || delivery.ResourceID != resourceID || delivery.OwnerID != relation.PeerID || delivery.ObjectID != objectID {
			t.Fatal("delivery identity changed", mode, delivery, err)
		}
		var token string
		if mode == "Direct" {
			u, parseErr := url.Parse(delivery.Redirect)
			if parseErr != nil || u.Host != "owner.test:8443" || u.Path != "/internal/v1/media/"+objectID || delivery.Relay != "" {
				t.Fatal("Direct did not retain the owner route", delivery, parseErr)
			}
			token = u.Query().Get("token")
			withoutRelay, err := svc.Delivery(ctx, name, resourceID, "", "", false, true)
			if err != nil || withoutRelay.Redirect == "" || withoutRelay.Relay != "" {
				t.Fatal("Direct depended on or fell back to Relay", withoutRelay, err)
			}
		} else {
			parts := strings.Split(delivery.Relay, "/")
			if delivery.Redirect != "" || len(parts) != 6 || parts[1] != "_relay_media" || parts[2] != "owner.test" || parts[3] != "8443" || parts[4] != objectID {
				t.Fatal("Relay did not use the owner-bound path", delivery)
			}
			token = parts[5]
			if _, err := svc.Delivery(ctx, name, resourceID, "", "", false, true); !errors.Is(err, ErrUnavailable) {
				t.Fatal("unavailable Relay silently chose another path", err)
			}
		}
		claims, err := protocol.VerifyMediaToken(credential, token, time.Now().Unix())
		if err != nil || claims["g"] != resourceID || claims["i"] != objectID || claims["o"] != relation.PeerID {
			t.Fatal("resource capability lost its identity", claims, err)
		}
		download, err := svc.Download(ctx, []string{name})
		if err != nil {
			t.Fatal(err)
		}
		entries, err := download.BrowserPlan(1)
		if err != nil || len(entries) != 1 || entries[0].Transport != mode || entries[0].MediaID != resourceID || entries[0].ObjectID != objectID {
			download.Close()
			t.Fatal("download plan differs from applied route", mode, entries, err)
		}
		if mode == "Direct" {
			// Model a subsequent, explicit application of Relay. A newly
			// authorized read may use it while retaining the same snapshot.
			if _, err = db.Database().Exec("UPDATE node_relationships SET mode='Relay' WHERE relationship_id=?", relation.ID); err != nil {
				t.Fatal(err)
			}
			renewed, err := download.PlanDelivery(resourceID, entries[0].Snapshot, "", "", true)
			if err != nil || renewed.Relay == "" || renewed.Redirect != "" || renewed.ResourceID != resourceID || renewed.OwnerID != relation.PeerID || renewed.ObjectID != objectID {
				t.Fatal("explicitly changed route did not retain the same object", renewed, err)
			}
		}
		download.Close()
	}

	t.Run("applied policy and offline owner", func(t *testing.T) {
		applications := db.Nodes().(interface {
			RecordNativeDirectApplication(context.Context, string, int64, string) error
			RecordNativeTransportApplication(context.Context, string, int64, string) error
		})
		if _, err := db.Database().Exec("UPDATE node_relationships SET summary=? WHERE relationship_id=?", `{"native_resource_origin":"https://resource.test","capabilities":["media-v2","session-delivery-v1"]}`, relation.ID); err != nil {
			t.Fatal(err)
		}
		if err := applications.RecordNativeDirectApplication(ctx, relation.ID, policy.Revision, "https://resource.test"); err != nil {
			t.Fatal(err)
		}
		checkCatalog(t, ctx, "music/artist", "Direct")
		if delivery, err := svc.Delivery(ctx, name, resourceID, "", "", true, true); err != nil || !strings.HasPrefix(delivery.Redirect, "https://resource.test/internal/v1/media/"+objectID+"?token=") || delivery.Relay != "" {
			t.Fatal("applied resource origin ignored", err)
		}
		if _, err := db.Database().Exec("UPDATE node_relationships SET status='offline' WHERE relationship_id=?", relation.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Delivery(ctx, name, resourceID, "", "", true, true); !errors.Is(err, ErrUnavailable) {
			t.Fatal("offline owner changed transport", err)
		}
		checkCatalog(t, ctx, "music/artist", "Direct")
		if _, err := db.Database().Exec("UPDATE node_relationships SET status='online',mode='Direct' WHERE relationship_id=?", relation.ID); err != nil {
			t.Fatal(err)
		}
		changed, err := db.Nodes().(store.PublicRoutingRepository).ConfirmNativeTransport(ctx, relation.PeerID, "Relay", policy.Revision, store.NodeAudit{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Delivery(ctx, name, resourceID, "", "", true, true); !errors.Is(err, ErrUnavailable) {
			t.Fatal("unconfirmed change silently applied", err)
		}
		checkCatalog(t, ctx, "music/artist", "")
		checkCatalog(t, ctx, "music/other", "Local")
		if err := applications.RecordNativeTransportApplication(ctx, relation.ID, changed.Revision, "Relay"); err != nil {
			t.Fatal(err)
		}
		checkCatalog(t, ctx, "music/artist", "Relay")
		if delivery, err := svc.Delivery(ctx, name, resourceID, "", "", true, true); err != nil || delivery.Redirect != "" || !strings.HasPrefix(delivery.Relay, "/_relay_media/owner.test/8443/"+objectID+"/") {
			t.Fatal("applied Relay policy ignored", err)
		}
		if _, err := svc.Delivery(ctx, name, resourceID, "", "", false, true); !errors.Is(err, ErrUnavailable) {
			t.Fatal("missing gateway silently changed transport", err)
		}
	})

	t.Run("selected peer", func(t *testing.T) {
		if err := svc.control.ConfigureIngressSelectionReadiness(ctx, svc.AcquireIngressRead); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Database().Exec("UPDATE node_relationships SET summary=? WHERE relationship_id=?", `{"public_ingress_candidate_origin":"https://entry.test","capabilities":["public-ingress-proxy-v1"]}`, relation.ID); err != nil {
			t.Fatal(err)
		}
		current, err := db.Nodes().Relationship(ctx, relation.ID)
		if err != nil {
			t.Fatal(err)
		}
		previous, err := svc.control.CurrentPublicIngress(ctx)
		if err != nil {
			t.Fatal(err)
		}
		selected, err := db.Nodes().(store.PeerIngressRepository).CommitPeerPublicIngress(ctx, store.PeerIngressEvidence{
			MemberID: current.PeerID, RelationshipID: current.ID, PublicKey: current.PublicKey, ControlEndpoint: current.Endpoint, PublicOrigin: "https://entry.test", CredentialDigest: store.PeerCredentialDigest(current.Credential), CreatedAt: current.CreatedAt, LastHeartbeat: current.LastHeartbeat,
		}, previous.Generation, store.NodeAudit{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Delivery(ctx, name, resourceID, "", "", true, true); !errors.Is(err, ErrUnavailable) {
			t.Fatal("unverified peer accepted", err)
		}
		peer, err := network.WithAuthenticatedIngress(ctx, network.AuthenticatedIngress{NodeID: selected.NodeID, Generation: selected.Generation, PublicOrigin: selected.PublicOrigin, ClientIP: "192.0.2.8"})
		if err != nil {
			t.Fatal(err)
		}
		peer, admission := network.WithPublicAdmission(peer)
		defer admission.Abort()
		checkCatalog(t, peer, "music/artist", "Local")
		checkCatalog(t, peer, "music/other", "")
		if _, err := svc.Delivery(peer, name, resourceID, "", "", false, true); !errors.Is(err, node.ErrCapability) {
			t.Fatal("ingress-only peer received a media capability", err)
		}
		if _, err := db.Database().Exec("UPDATE node_relationships SET summary=? WHERE relationship_id=?", `{"public_ingress_candidate_origin":"https://entry.test","capabilities":["public-ingress-proxy-v1","media-v2","session-delivery-v1"]}`, relation.ID); err != nil {
			t.Fatal(err)
		}
		result, err := svc.Delivery(peer, name, resourceID, "", "", false, true)
		if err != nil || !strings.HasPrefix(result.Redirect, selected.PublicOrigin+"/internal/v1/media/"+objectID+"?token=") || result.Relay != "" || result.Stream != nil {
			t.Fatal("peer-local route did not use the selected origin", err)
		}
		location, err := url.Parse(result.Redirect)
		if err != nil {
			t.Fatal(err)
		}
		claim, err := protocol.VerifyMediaToken(credential, location.Query().Get("token"), time.Now().Unix())
		if err != nil || claim["g"] != resourceID || claim["o"] != selected.NodeID || claim["i"] != objectID {
			t.Fatal("invalid owner capability", err)
		}
		const local = "music/other/song.mp3"
		if _, err := svc.Delivery(peer, local, "", "", "", true, true); !errors.Is(err, ErrUnavailable) {
			t.Fatal("missing Master policy accepted", err)
		}
		// Exercise applied policy boundaries without probing a live node.
		svc.control.ConfigureMasterRelayObservation(func(_ context.Context, ingress store.PublicIngress) error {
			if ingress != selected {
				return store.ErrNodeState
			}
			return nil
		})
		if err := svc.control.ConfigureMasterResourceReadiness("https://resource.test", func(_ context.Context, ingress store.PublicIngress, mode, origin string) error {
			if ingress != selected || mode == "Relay" && origin != "" || mode == "Direct" && origin != "https://resource.test" {
				return store.ErrNodeState
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var revision int64
		for _, mode := range []string{"Relay", "Direct"} {
			policy, err := svc.control.ConfirmNativeTransport(ctx, previous.NodeID, mode, revision, store.NodeAudit{})
			if err != nil {
				t.Fatal(err)
			}
			revision = policy.Revision
			if _, err := svc.Delivery(peer, local, "", "", "", true, true); !errors.Is(err, ErrUnavailable) {
				t.Fatal("unprepared policy accepted", mode, err)
			}
			checkCatalog(t, peer, "music/other", "")
			if err := svc.control.PrepareMasterResourcePolicy(ctx); err != nil {
				t.Fatal(err)
			}
			checkCatalog(t, peer, "music/other", mode)
			delivery, err := svc.Delivery(peer, local, "", "", "", true, true)
			if err != nil {
				t.Fatal("master policy", mode, err)
			}
			if mode == "Relay" {
				if delivery.Stream == nil || delivery.Redirect != "" || delivery.Relay != "" {
					t.Fatal("Master relay changed transport")
				}
				delivery.Stream.File.Close()
			} else {
				if !strings.HasPrefix(delivery.Redirect, "https://resource.test/api/v1/media/master-direct/"+delivery.ResourceID+"?token=") || delivery.Stream != nil || delivery.Relay != "" {
					t.Fatal("Master Direct changed transport")
				}
				target, _ := url.Parse(delivery.Redirect)
				stream, _, err := svc.OpenMasterDirect(ctx, target.Query().Get("token"), "https://resource.test", delivery.ResourceID)
				if err != nil {
					t.Fatal(err)
				}
				stream.File.Close()
			}
		}
		if _, err := db.Nodes().(store.PublicRoutingRepository).CommitMasterPublicIngress(ctx, previous.PublicOrigin, selected.Generation, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Delivery(peer, name, resourceID, "", "", true, true); !errors.Is(err, ErrUnavailable) {
			t.Fatal("stale ingress accepted", err)
		}
	})
}

func TestIngressReadLeasePreventsMutationAndExpires(t *testing.T) {
	_, _, svc := masterFixture(t)
	ctx := context.Background()
	lease, err := svc.AcquireIngressRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if svc.mutation.TryLock() {
		svc.mutation.Unlock()
		t.Fatal("writer admitted under readiness fence")
	}
	if err := lease.Check(ctx); err != nil {
		t.Fatal(err)
	}
	lease.Release()
	if err := lease.Check(ctx); err == nil {
		t.Fatal("released readiness fence was retained")
	}
	if !svc.mutation.TryLock() {
		t.Fatal("writer still blocked")
	}
	svc.mutation.Unlock()
}
