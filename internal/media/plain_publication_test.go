package media

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestLocalPublicationRecoveryPreservesOriginalFile(t *testing.T) {
	root, db, svc := deleteFixture(t)
	ctx := context.Background()
	payload := []byte("ID3crash-recovery")
	stage, err := svc.Stage(ctx, bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	object := store.MediaObject{Path: "music/artist/recovery.mp3", Kind: "audio"}
	journal := uploadJournal{Format: "frontiercloud-local-upload", Version: 1, ID: stage.id, Object: object, Bytes: stage.Bytes, SHA256: stage.Digest, Audit: store.AdminAudit{Action: "upload_item"}}
	if err = svc.writeUploadJournal(context.Background(), journal); err != nil {
		t.Fatal(err)
	}
	stage.retain = true
	stage.Close()
	svc.Close()
	restarted, err := New(root, db.Media(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	ids, err := db.Media().EnsureObjects(ctx, []store.MediaObject{{Path: object.Path, Kind: "audio"}})
	if err != nil {
		t.Fatal(err)
	}
	if !ownedObjectID.MatchString(ids[object.Path]) {
		t.Fatal("missing recovered identity")
	}
	data, err := os.ReadFile(filepath.Join(root, object.Path))
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatal("recovery changed the original bytes", err)
	}
}
