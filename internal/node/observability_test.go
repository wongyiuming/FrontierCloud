package node

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestObservedResourceSyncRequiresActualMatchingFacts(t *testing.T) {
	desired := map[string]any{"enabled": true, "allocated_bytes": int64(42)}
	for _, tc := range []struct {
		name   string
		value  map[string]any
		online bool
		want   string
	}{
		{"offline", desired, false, "offline"},
		{"no heartbeat", nil, true, "awaiting"},
		{"missing capacity", map[string]any{"enabled": true}, true, "syncing"},
		{"wrong capacity", map[string]any{"enabled": true, "allocated_bytes": 41}, true, "syncing"},
		{"invalid capacity", map[string]any{"enabled": true, "allocated_bytes": "42"}, true, "syncing"},
		{"disabled", map[string]any{"enabled": false, "allocated_bytes": 42}, true, "syncing"},
		{"wire integers", map[string]any{"enabled": json.Number("1"), "allocated_bytes": json.Number("42")}, true, "effective"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resourceSync(desired, tc.value, []string{"enabled", "allocated_bytes"}, tc.online); got != tc.want {
				t.Fatalf("%s want %s", got, tc.want)
			}
		})
	}
}

func TestObservabilityProjectsHeartbeatWithoutNetworkOrCredentials(t *testing.T) {
	ctx := context.Background()
	transport := &localControl{nodes: map[string]*Service{}}
	m, md := testNode(t, "Master", "https://master.test", transport)
	f, fd := testNode(t, "Follower", "https://follower.test", transport)
	m.ConfigureVolumes(md.Pool(), &testVolume{}, recordingRoot(t))
	f.ConfigureVolumes(fd.Pool(), &testVolume{}, recordingRoot(t))
	transport.nodes["https://master.test"], transport.nodes["https://follower.test"] = m, f
	pack, err := f.CreatePair(ctx, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := m.ImportPair(ctx, pack, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := md.Nodes().Relationship(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.ResourceConfiguration{}
	cfg.Storage.Enabled, cfg.Storage.Allocation = true, 2*store.GiB
	if err = md.Pool().ConfigureMember(ctx, r.PeerID, cfg, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if err = m.Tick(ctx, r); err != nil {
		t.Fatal(err)
	}
	calls := transport.calls
	view, err := m.Observability(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if transport.calls != calls {
		t.Fatal("read view probed network")
	}
	members := view["members"].([]map[string]any)
	if len(members) != 1 {
		t.Fatal(view)
	}
	v := members[0]
	if v["member_id"] != r.PeerID || v["sync"].(map[string]any)["storage"] != "effective" {
		t.Fatal(v)
	}
	r, _ = md.Nodes().Relationship(ctx, id)
	credential, err := m.identity.vault.Unseal(r.Credential)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(view)
	for _, secret := range []string{credential, r.Credential, r.PublicKey} {
		if strings.Contains(string(b), secret) {
			t.Fatal("secret in projection")
		}
	}
	delete(transport.nodes, "https://follower.test")
	if err = m.Tick(ctx, r); err == nil {
		t.Fatal("expected offline probe")
	}
	view, err = m.Observability(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v = view["members"].([]map[string]any)[0]
	if v["sync"].(map[string]any)["storage"] != "offline" || v["connection"].(map[string]any)["failures"] != 1 {
		t.Fatal(v)
	}
	if err = md.Nodes().RevokeRelationship(ctx, id, true, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	view, err = m.Observability(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range view["members"].([]map[string]any) {
		if member["connection"].(map[string]any)["status"] == "online" {
			t.Fatal("revoked relationship still online", member)
		}
	}
	// Fresh SQL role, not the startup identity, controls the projection.
	if _, err = md.Database().Exec("UPDATE node_identity SET role='Standalone' WHERE singleton=1"); err != nil {
		t.Fatal(err)
	}
	view, err = m.Observability(ctx)
	if err != nil || view["role"] != "Standalone" || len(view["members"].([]map[string]any)) != 0 {
		t.Fatal(view, err)
	}
}
