package business_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestMaintenanceLogicalSnapshotDoesNotEraseIntentsOrReadCredentials(t *testing.T) {
	db := database(t)
	ctx := context.Background()
	if _, err := db.Nodes().InitializeIdentity(ctx, store.NodeIdentity{ID: strings.Repeat("a", 32), Role: "Standalone", PrivateKey: "private-fixture"}); err != nil {
		t.Fatal(err)
	}
	raw := db.(interface{ Database() *sql.DB }).Database()
	before, err := db.Maintenance().InspectMaintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("7", 32)
	t.Cleanup(func() {
		raw.Exec("DELETE FROM media_delete_operations WHERE operation_id=?", id)
		raw.Exec("UPDATE frontiercloud_schema SET generation=? WHERE singleton=1", before.SchemaGeneration)
	})
	if _, err := raw.Exec("INSERT INTO media_delete_operations(operation_id,state,manifest,created_at) VALUES (?,'rename_pending','{}','2026-10-02 01:02:03.000000')", id); err != nil {
		t.Fatal(err)
	}
	during, err := db.Maintenance().InspectMaintenance(ctx)
	if err != nil || during.LogicalIdle || during.Pending["media_mutations"] != before.Pending["media_mutations"]+1 || during.Role != before.Role {
		t.Fatal(during, err)
	}
	if _, err := raw.Exec("UPDATE media_delete_operations SET state='rename_done' WHERE operation_id=?", id); err != nil {
		t.Fatal(err)
	}
	after, err := db.Maintenance().InspectMaintenance(ctx)
	if err != nil || after.CompletedNativeRenames != before.CompletedNativeRenames+1 || after.Pending["media_mutations"] != before.Pending["media_mutations"] {
		t.Fatal(after, err)
	}
	if _, err := raw.Exec("UPDATE frontiercloud_schema SET generation=? WHERE singleton=1", before.SchemaGeneration+1); err != nil {
		t.Fatal(err)
	}
	if result, err := db.Maintenance().InspectMaintenance(ctx); !errors.Is(err, store.ErrNodeState) || result.LogicalIdle {
		t.Fatal("future schema accepted", result, err)
	}
}
