package node

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestNegotiatedReservationsBeforeCapacityAndQuota(t *testing.T) {
	for _, tc := range []struct {
		name           string
		offered        []any
		upload, record bool
	}{
		{"baseline", nil, true, true},
		{"none", []any{}, false, false},
		{"read only", []any{"media-v2"}, false, false},
		{"storage", []any{"storage-v2"}, true, false},
		{"recordings", []any{"recordings-v2"}, false, true},
		{"all", []any{"media-v2", "storage-v2", "recordings-v2"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			transport := &featureTransport{localControl: &localControl{nodes: map[string]*Service{}}, offered: tc.offered}
			master, md := testNode(t, "Master", "https://master.test", transport)
			follower, fd := testNode(t, "Follower", "https://follower.test", transport)
			master.ConfigureVolumes(md.Pool(), &testVolume{}, recordingRoot(t))
			follower.ConfigureVolumes(fd.Pool(), &testVolume{}, recordingRoot(t))
			transport.nodes["https://master.test"], transport.nodes["https://follower.test"] = master, follower
			pair, err := follower.CreatePair(ctx, store.NodeAudit{})
			if err != nil {
				t.Fatal(err)
			}
			id, err := master.ImportPair(ctx, pair, store.NodeAudit{})
			if err != nil {
				t.Fatal(err)
			}
			rel, err := md.Nodes().Relationship(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			cfg := store.ResourceConfiguration{}
			cfg.Storage.Enabled, cfg.Storage.Allocation = true, 2*store.GiB
			if err := md.Pool().ConfigureMember(ctx, rel.PeerID, cfg, store.NodeAudit{}); err != nil {
				t.Fatal(err)
			}
			if err := master.Tick(ctx, rel); err != nil {
				t.Fatal(err)
			}
			user := store.KaraokeUser{ID: strings.Repeat("c", 32), Username: "quota-test", NameKey: "quota-test", PasswordHash: "fixture", Quota: 1024 * 1024}
			audit := store.KaraokeAudit{IP: "192.0.2.111"}
			if err := md.Karaoke().RegisterUser(ctx, user, audit.IP, "20261101", audit); err != nil {
				t.Fatal(err)
			}

			const selectedBytes, siteBytes, recordingBytes = 7, 11, 13
			calls := transport.calls
			dest := md.Pool().(interface {
				LegacySelectedUploadReady(context.Context, string) error
			})
			if err := dest.LegacySelectedUploadReady(ctx, rel.PeerID); (err == nil) != tc.upload {
				t.Errorf("destination ready: %v", err)
			}
			selected, err := md.Pool().(store.SelectedUploadRepository).ReserveSelectedUpload(ctx, "music/cat/a.mp3", rel.PeerID, selectedBytes, 0, store.AdminAudit{}, strings.Repeat("d", 64))
			if (err == nil) != tc.upload || tc.upload && selected.MemberID != rel.PeerID || !tc.upload && !errors.Is(err, store.ErrNodeState) {
				t.Errorf("selected upload: %v", err)
			}
			bySite, err := md.Pool().ReserveUpload(ctx, "music/cat/b.mp3", strings.ToLower(rel.Mode), siteBytes, 0, store.AdminAudit{})
			if (err == nil) != tc.upload || tc.upload && bySite.MemberID != rel.PeerID || !tc.upload && !errors.Is(err, store.ErrNodeState) {
				t.Errorf("site upload: %v", err)
			}
			recording, _, err := md.Recordings().ReserveRecording(ctx, store.Recording{ID: strings.Repeat("e", 32), UserID: user.ID, Filename: "s.webm", ContentType: "audio/webm", Bytes: recordingBytes}, 0, audit)
			if (err == nil) != tc.record || tc.record && recording.MemberID != rel.PeerID || !tc.record && !errors.Is(err, store.ErrStorageCapacity) {
				t.Errorf("recording: %v", err)
			}

			var used, reserved, uploads, recordings int
			if err := md.Database().QueryRowContext(ctx, "SELECT used_bytes,(SELECT reserved_bytes FROM cluster_storage_members WHERE member_id=?),(SELECT COUNT(*) FROM cluster_upload_sessions),(SELECT COUNT(*) FROM karaoke_recordings) FROM karaoke_users WHERE user_id=?", rel.PeerID, user.ID).Scan(&used, &reserved, &uploads, &recordings); err != nil {
				t.Fatal(err)
			}
			var wantUploads, wantRecordings, wantReserved, wantQuota int
			if tc.upload {
				wantUploads = 2
				wantReserved = selectedBytes + siteBytes
			}
			if tc.record {
				wantRecordings = 1
				wantQuota = recordingBytes
				wantReserved += recordingBytes
			}
			if uploads != wantUploads || recordings != wantRecordings || used != wantQuota || reserved != wantReserved {
				t.Errorf("uploads=%d recordings=%d quota=%d reserved=%d", uploads, recordings, used, reserved)
			}
			if transport.calls != calls {
				t.Fatal("reservation triggered a network request")
			}
		})
	}
}
