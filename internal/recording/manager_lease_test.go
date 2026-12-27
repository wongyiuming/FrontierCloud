package recording

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestMissingRecordingDoesNotCreateLease(t *testing.T) {
	volume, db, user, _ := storageFixture(t)
	manager := NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), nil, volume)
	ctx := t.Context()
	id := strings.Repeat("7", 32)
	if err := manager.Delete(ctx, user.ID, id, false, store.KaraokeAudit{}); err != nil {
		t.Fatal("absent recording deletion should be idempotent", err)
	}
	if err := manager.Finalize(ctx, user.ID, id, store.KaraokeAudit{}); !errors.Is(err, store.ErrRecordingMissing) {
		t.Fatal("expected absent recording", err)
	}
	if _, err := manager.Upload(ctx, user.ID, id, strings.NewReader("test"), store.KaraokeAudit{}); !errors.Is(err, store.ErrRecordingMissing) {
		t.Fatal("unexpected upload to missing recording", err)
	}
	if _, err := volume.root.Lstat(".recording-" + id + ".lease"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing recording created persistent state (%v)", err)
	}
}

func TestRecordingMutationRequiresOwnershipBeforeLease(t *testing.T) {
	volume, db, user, _ := storageFixture(t)
	manager := NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), nil, volume)
	ctx := t.Context()
	id, other := strings.Repeat("8", 32), strings.Repeat("9", 32)
	reserve(t, volume, db, user.ID, id, 4)
	if err := manager.Delete(ctx, other, id, true, store.KaraokeAudit{}); !errors.Is(err, store.ErrRecordingMissing) {
		t.Fatal("foreign reservation cancellation", err)
	}
	if err := manager.Finalize(ctx, other, id, store.KaraokeAudit{}); !errors.Is(err, store.ErrRecordingMissing) {
		t.Fatal("foreign reservation finalize", err)
	}
	if _, err := volume.root.Lstat(".recording-" + id + ".lease"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("foreign reservation left a lease", err)
	}
	if _, err := manager.Upload(ctx, user.ID, id, strings.NewReader("test"), store.KaraokeAudit{}); err != nil {
		t.Fatal("owner upload", err)
	}
	if err := manager.Finalize(ctx, user.ID, id, store.KaraokeAudit{}); err != nil {
		t.Fatal("owner finalize", err)
	}
	if err := manager.Delete(ctx, user.ID, id, true, store.KaraokeAudit{}); !errors.Is(err, store.ErrRecordingState) {
		t.Fatal("late cancellation must preserve a finalized recording", err)
	}
	if err := manager.Delete(ctx, user.ID, id, false, store.KaraokeAudit{}); err != nil {
		t.Fatal("owner deletion", err)
	}
	if err := manager.Delete(ctx, user.ID, id, false, store.KaraokeAudit{}); err != nil {
		t.Fatal("retry after deletion", err)
	}
}
