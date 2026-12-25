//go:build linux

package business_test

import (
	"context"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/ownerfence"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/business"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMasterHeartbeatDuringOwnerStream(t *testing.T) {
	ctx := context.Background()
	repo := database(t).Nodes().(*business.Repository)
	now := time.Now().Unix()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := repo.InitializeIdentity(ctx, store.NodeIdentity{ID: strings.Repeat("a", 32), Role: "Standalone", PrivateKey: "encrypted-fixture", CreatedAt: now})
	must(err)
	_, err = repo.PromoteIdentity(ctx, store.NodePromotion{Role: "Master", Endpoint: "https://master.test", Allocation: 20 * store.GiB, PhysicalFree: 5 * store.GiB}, store.NodeAudit{})
	must(err)
	id := strings.Repeat("c", 32)
	must(repo.PrepareRelationship(ctx, store.Relationship{ID: id, PeerID: strings.Repeat("b", 32), Endpoint: "https://follower.test", PublicKey: strings.Repeat("A", 43), Credential: "encrypted-fixture", Direction: "downstream", Mode: "Relay", State: "pending", Protocol: 2, CreatedAt: now}, store.NodeAudit{}))
	must(repo.ActivateRelationship(ctx, id, store.NodeAudit{}))
	summary := map[string]any{"protocol": 2, "native_resource_origin": "https://follower.test", "host_usage": map[string]any{"cpu": 1}}
	summary["certificate"] = map[string]any{"remaining_seconds": 1000, "hostname": "follower.test"}
	summary["storage"] = map[string]any{"physical_free_bytes": 10 * store.GiB, "enabled": true}
	must(repo.RecordHeartbeat(ctx, id, true, 10, summary, now))
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".owner-control"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fence, err := ownerfence.Create(root, dir, ownerFixtureCodec{})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.ConfigureOwnerControlFence(func(c context.Context, exclusive bool) (store.OwnerControlLease, error) {
		return fence.Acquire(c, exclusive)
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InitializeOwnerControlMarker(ctx); err != nil {
		t.Fatal(err)
	}
	stream, err := repo.AcquireOwnerControlShared(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Release()

	summary["host_usage"] = map[string]any{"cpu": 2}
	summary["certificate"].(map[string]any)["remaining_seconds"] = 970
	summary["storage"].(map[string]any)["physical_free_bytes"] = 9 * store.GiB
	beat, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	must(repo.RecordHeartbeat(beat, id, true, 12, summary, now+30))
	for _, key := range []string{"native_resource_origin", "unknown", "offline"} {
		altered := maps.Clone(summary)
		if key != "offline" {
			altered[key] = "https://other.test"
		}
		ok := key != "offline"
		changed, end := context.WithTimeout(ctx, 150*time.Millisecond)
		if err := repo.RecordHeartbeat(changed, id, ok, 1, altered, now+60); err == nil {
			end()
			t.Fatal("unfenced policy change")
		}
		end()
	}
	got, err := repo.Relationship(ctx, id)
	must(err)
	if got.LastHeartbeat != now+30 || got.Status != "online" || got.Summary["native_resource_origin"] != "https://follower.test" {
		t.Fatal("unexpected heartbeat state")
	}
}
