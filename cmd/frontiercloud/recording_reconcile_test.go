//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wongyiuming/frontiercloud/internal/config"
	"github.com/wongyiuming/frontiercloud/internal/node"
	"github.com/wongyiuming/frontiercloud/internal/store"
	"github.com/wongyiuming/frontiercloud/internal/store/sqlite"
)

func TestReconcileArchivedRecordingsCommand(t *testing.T) {
	ctx := t.Context()
	data, secrets := t.TempDir(), t.TempDir()
	file := filepath.Join(data, "node.db")
	for name, value := range map[string]string{"DB_TYPE": "sqlite", "DATA_ROOT": data, "SQLITE_PATH": file, "SECRETS_DIR": secrets} {
		t.Setenv(name, value)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	identity, err := node.Initialize(ctx, db.Nodes(), secrets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Nodes().PromoteIdentity(ctx, store.NodePromotion{Role: "Master", Endpoint: "https://master.test", Allocation: store.GiB, PhysicalFree: 4 * store.GiB}, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if err = bindStore(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	user := store.KaraokeUser{ID: strings.Repeat("a", 32), Username: "archive", NameKey: "archive", PasswordHash: "fixture", Quota: 1024}
	if err = db.Karaoke().RegisterUser(ctx, user, "192.0.2.7", "20260101", store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	item := store.ArchivedRecording{ID: strings.Repeat("b", 32), MemberID: strings.Repeat("c", 32), Bytes: 57, SHA256: strings.Repeat("d", 64)}
	for _, action := range []string{"recording-reserve", "recording-finalize"} {
		detail := map[string]any{"recording_id": item.ID, "size_bytes": item.Bytes, "storage_member_id": item.MemberID, "sha256": item.SHA256}
		if err = db.Karaoke().AccountAudit(ctx, store.KaraokeAudit{UserID: user.ID, Action: action, Result: "success", Detail: detail}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Database().Exec("UPDATE karaoke_users SET used_bytes=? WHERE user_id=?", item.Bytes, user.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.Karaoke().StageUserDeletion(ctx, user.ID, nil, store.KaraokeAudit{Action: "admin-user-delete"}); err != nil || !ok {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(t.TempDir(), "evidence.json")
	raw, err := json.Marshal(map[string]any{"master_id": identity.ID, "user_id": user.ID, "recordings": []store.ArchivedRecording{item}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-manifest", manifest}
	if err = reconcileArchivedRecordingsCommand(args, io.Discard); err == nil {
		t.Fatal("accepted without maintenance")
	}
	if err = maintenanceCommand([]string{"enter"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var receipt bytes.Buffer
	if err = reconcileArchivedRecordingsCommand(args, &receipt); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(receipt.String()) != `{"reconciled":1,"released_bytes":57,"status":"deleting"}` {
		t.Fatal("unexpected receipt")
	}
	if err = reconcileArchivedRecordingsCommand(args, io.Discard); err == nil {
		t.Fatal("accepted the same receipt twice")
	}
	if err = maintenanceCommand([]string{"resume"}, io.Discard); err != nil {
		t.Fatal(err)
	}
}
