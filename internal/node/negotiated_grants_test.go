package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type featureTransport struct {
	*localControl
	offered []any
}

func (t *featureTransport) Request(ctx context.Context, origin, route, method string, value any, relationship, credential string) (map[string]any, error) {
	result, err := t.localControl.Request(ctx, origin, route, method, value, relationship, credential)
	if err == nil && route == "/internal/v1/heartbeat" {
		if t.offered == nil {
			delete(result, "capabilities")
		} else {
			result["capabilities"] = t.offered
		}
	}
	return result, err
}
func TestGrantSelectionUsesNegotiatedOperations(t *testing.T) {
	ctx := context.Background()
	transport := &featureTransport{localControl: &localControl{nodes: map[string]*Service{}}}
	m, md := testNode(t, "Master", "https://master.test", transport)
	f, fd := testNode(t, "Follower", "https://follower.test", transport)
	m.ConfigureVolumes(md.Pool(), &testVolume{}, recordingRoot(t))
	f.ConfigureVolumes(fd.Pool(), &testVolume{}, recordingRoot(t))
	transport.nodes["https://master.test"], transport.nodes["https://follower.test"] = m, f
	pair, e := f.CreatePair(ctx, store.NodeAudit{})
	if e != nil {
		t.Fatal(e)
	}
	id, e := m.ImportPair(ctx, pair, store.NodeAudit{})
	if e != nil {
		t.Fatal(e)
	}
	rel, e := md.Nodes().Relationship(ctx, id)
	if e != nil {
		t.Fatal(e)
	}

	for _, tc := range []struct {
		name    string
		offered []any
		allow   [3]bool
	}{
		{"baseline", nil, [3]bool{true, true, true}},
		{"none", []any{}, [3]bool{}},
		{"read only", []any{"media-v2"}, [3]bool{true, false, false}},
		{"all", []any{"media-v2", "storage-v2", "recordings-v2"}, [3]bool{true, true, true}},
	} {
		transport.offered = tc.offered
		if e = m.Tick(ctx, rel); e != nil {
			t.Fatal(e)
		}
		rel, e = md.Nodes().Relationship(ctx, id)
		if e != nil || rel.Status != "online" {
			t.Fatal("heartbeat", e)
		}
		if e = md.Nodes().RecordHeartbeat(ctx, id, false, 0, nil, time.Now().Unix()); e != nil {
			t.Fatal(e)
		}
		o := strings.Repeat("a", 64)
		member := store.StorageMember{ID: rel.PeerID, RelationshipID: &id}
		_, read := m.MediaCapability(ctx, id, rel.PeerID, o, o, "", "", true)
		r := store.UploadReservation{ID: strings.Repeat("b", 32), MemberID: rel.PeerID, MediaID: o, Path: "music/cat/song.mp3", ExpectedBytes: 7, ExpectedSHA256: strings.Repeat("d", 64), Member: member}
		_, write := m.StorageCapability(ctx, r, "upload")
		_, record := m.RecordingCapability(ctx, store.Recording{ID: strings.Repeat("c", 32), UserID: strings.Repeat("b", 32), MemberID: rel.PeerID, Bytes: 4, ContentType: "audio/webm", Filename: "song.webm"}, member, "upload")
		for i, err := range []error{read, write, record} {
			if tc.allow[i] && err != nil || !tc.allow[i] && err != ErrCapability {
				t.Fatalf("%s operation %d: %v", tc.name, i, err)
			}
		}
	}
}
