package business_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/frontiercloud/internal/recording"
	"github.com/wongyiuming/frontiercloud/internal/store"
	"github.com/wongyiuming/frontiercloud/internal/store/sqlite"
)

func archivedCharges(t *testing.T, master, admin bool) (*sqlite.Store, string, string, []store.ArchivedRecording) {
	t.Helper()
	ctx := t.Context()
	db, user, _ := progressFixture(t, master)
	node, err := db.Nodes().ReadIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Equal lengths keep a repeated ID indistinguishable by total alone.
	items := []store.ArchivedRecording{
		{ID: strings.Repeat("2", 32), MemberID: strings.Repeat("4", 32), Bytes: 19, SHA256: strings.Repeat("6", 64)},
		{ID: strings.Repeat("3", 32), MemberID: strings.Repeat("5", 32), Bytes: 19, SHA256: strings.Repeat("7", 64)},
	}
	for _, item := range items {
		for _, action := range []string{"recording-reserve", "recording-finalize"} {
			detail := map[string]any{"recording_id": item.ID, "size_bytes": item.Bytes}
			if action == "recording-reserve" {
				detail["storage_member_id"] = item.MemberID
			} else {
				detail["sha256"] = item.SHA256
			}
			if err := db.Karaoke().AccountAudit(ctx, store.KaraokeAudit{UserID: user.ID, Action: action, Result: "success", Detail: detail}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.Database().Exec("UPDATE karaoke_users SET used_bytes=38 WHERE user_id=?", user.ID); err != nil {
		t.Fatal(err)
	}
	expected, action := &user, "account-delete"
	if admin {
		expected, action = nil, "admin-user-delete"
	}
	if found, err := db.Karaoke().StageUserDeletion(ctx, user.ID, expected, store.KaraokeAudit{Action: action}); err != nil || !found {
		t.Fatal("stage account deletion", found, err)
	}
	return db, node.ID, user.ID, items
}

func TestReconcileArchivedRecordingsRejectsInvalidEvidence(t *testing.T) {
	const extraEvent = `INSERT INTO karaoke_audit_log(user_id,action,result,client_ip,webrtc_addresses,detail,created_at)
		SELECT user_id,?,result,client_ip,webrtc_addresses,detail,created_at FROM karaoke_audit_log WHERE action='recording-finalize' LIMIT 1`
	for _, tc := range []struct {
		name, setup string
		args        []any
	}{
		{"active account", "UPDATE karaoke_users SET status='active'", nil},
		{"missing approval", "DELETE FROM karaoke_audit_log WHERE action='account-delete'", nil},
		{"different account", "UPDATE karaoke_audit_log SET user_id=? WHERE action='recording-finalize'", []any{strings.Repeat("f", 32)}},
		{"missing reservation", "DELETE FROM karaoke_audit_log WHERE action='recording-reserve'", nil},
		{"duplicate finalization", extraEvent, []any{"recording-finalize"}},
		{"already deleted", extraEvent, []any{"recording-delete"}},
		{"prior reconciliation", extraEvent, []any{"recording-archive-reconcile"}},
		{"retained inventory", `INSERT INTO karaoke_recordings(recording_id,user_id,storage_member_id,filename,content_type,size_bytes,state,title,lyrics,created_at,updated_at)
			SELECT ?,user_id,node_id,'pending.webm','audio/webm',1,'deleting','','[]',1,1 FROM karaoke_users CROSS JOIN node_identity`, []any{strings.Repeat("8", 32)}},
		{"current storage member", `INSERT INTO cluster_storage_members(member_id,member_kind,transport,storage_enabled,allocated_bytes,used_bytes,reserved_bytes,physical_free_bytes,health,writable,updated_at)
			VALUES (?,'Follower','Direct',1,100,19,0,81,'online',1,1)`, []any{strings.Repeat("4", 32)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, master, user, items := archivedCharges(t, true, false)
			if _, err := db.Database().Exec(tc.setup, tc.args...); err != nil {
				t.Fatal(err)
			}
			var before int
			if err := db.Database().QueryRow("SELECT COUNT(*) FROM karaoke_audit_log WHERE action='recording-archive-reconcile'").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if n, err := db.Maintenance().ReconcileArchivedRecordings(t.Context(), master, user, items); err == nil || n != 0 {
				t.Fatal("accepted invalid ledger", n, err)
			}
			assertArchiveBalance(t, db, user, 38, before)
		})
	}
}

func assertArchiveBalance(t *testing.T, db *sqlite.Store, user string, usage int64, receipts int) {
	t.Helper()
	row, err := db.Karaoke().UserByID(t.Context(), user)
	if err != nil || row == nil || row.Used != usage {
		t.Fatal("unexpected account or charge", err)
	}
	var count int
	if err := db.Database().QueryRow(`SELECT COUNT(*) FROM karaoke_audit_log WHERE user_id=? AND action='recording-archive-reconcile' AND result='success'`, user).Scan(&count); err != nil || count != receipts {
		t.Fatal("unexpected reconciliation audit", count, err)
	}
}

func TestReconcileArchivedRecordingsCommitAndResume(t *testing.T) {
	ctx := t.Context()
	standalone, local, owner, records := archivedCharges(t, false, false)
	if _, err := standalone.Maintenance().ReconcileArchivedRecordings(ctx, local, owner, records); err == nil {
		t.Fatal("standalone accepted a Master charge")
	}
	db, master, user, items := archivedCharges(t, true, false)
	first, second := items[0], items[1]
	wrongOwner, wrongDigest, smaller, larger := second, second, first, second
	wrongOwner.MemberID, wrongDigest.SHA256 = first.MemberID, first.SHA256
	smaller.Bytes--
	larger.Bytes++
	reconcile := db.Maintenance().ReconcileArchivedRecordings
	for _, tc := range []struct {
		name, node string
		claims     []store.ArchivedRecording
	}{
		{"wrong Master", first.MemberID, items},
		{"partial claim", master, items[:1]},
		{"repeated ID", master, []store.ArchivedRecording{first, first}},
		{"wrong owner", master, []store.ArchivedRecording{first, wrongOwner}},
		{"wrong digest", master, []store.ArchivedRecording{first, wrongDigest}},
		{"different sizes at same total", master, []store.ArchivedRecording{smaller, larger}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if n, err := reconcile(ctx, tc.node, user, tc.claims); err == nil || n != 0 {
				t.Fatal("accepted invalid receipt", n, err)
			}
			assertArchiveBalance(t, db, user, 38, 0)
		})
	}
	if _, err := db.Database().Exec(`CREATE TRIGGER reject_second_receipt BEFORE INSERT ON karaoke_audit_log
		WHEN NEW.action='recording-archive-reconcile' AND EXISTS (SELECT 1 FROM karaoke_audit_log WHERE action=NEW.action)
		BEGIN SELECT RAISE(ABORT,'synthetic audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if n, err := reconcile(ctx, master, user, items); err == nil || n != 0 {
		t.Fatal("audit failure was not propagated", n, err)
	}
	assertArchiveBalance(t, db, user, 38, 0)
	if _, err := db.Database().Exec("DROP TRIGGER reject_second_receipt"); err != nil {
		t.Fatal(err)
	}
	if n, err := reconcile(ctx, master, user, items); err != nil || n != 38 {
		t.Fatal("retry failed", n, err)
	}
	if _, err := reconcile(ctx, master, user, items); err == nil {
		t.Fatal("duplicate reconciliation succeeded")
	}
	assertArchiveBalance(t, db, user, 0, 2)
	if batch, err := db.Karaoke().DeletingUsers(ctx, 1); err != nil || len(batch) != 1 || batch[0] != user {
		t.Fatal("reconciled account did not enter finalization", err)
	}

	// Only the normal startup sweep should remove the user and credentials.
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	volume, err := recording.New(root, db.Recordings(), db.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	manager := recording.NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), nil, volume)
	run, cancel := context.WithTimeout(ctx, 5*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(run) }()
	defer func() { cancel(); <-done }()
	for {
		row, err := db.Karaoke().UserByID(run, user)
		if err != nil {
			t.Fatal(err)
		}
		if row == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := db.Karaoke().AuthState(ctx, user); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("credential state survived account deletion", err)
	}
	adminDB, master, user, items := archivedCharges(t, true, true)
	if n, err := adminDB.Maintenance().ReconcileArchivedRecordings(ctx, master, user, items); err != nil || n != 38 {
		t.Fatal("admin-staged deletion", n, err)
	}
	assertArchiveBalance(t, adminDB, user, 0, 2)
}
