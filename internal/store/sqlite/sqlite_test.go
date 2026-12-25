package sqlite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenAppliesSQLitePolicy(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "frontiercloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	checks := map[string]string{
		"foreign_keys": "1",
		"journal_mode": "wal",
		"busy_timeout": "5000",
		"synchronous":  "1",
	}
	for pragma, expected := range checks {
		var actual string
		if err := store.Database().QueryRowContext(context.Background(), "PRAGMA "+pragma).Scan(&actual); err != nil {
			t.Fatalf("read %s: %v", pragma, err)
		}
		if actual != expected {
			t.Fatalf("%s=%s, want %s", pragma, actual, expected)
		}
	}
}

func TestReadOnlyOpenNeverCreatesOrMutatesAuthoritativeDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "missing", "node.sqlite")
	if store, err := OpenReadOnly(ctx, path); err == nil {
		store.Close()
		t.Fatal("read-only open created an absent store")
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("read-only open created a parent directory", err)
	}
	writer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Database().Exec("UPDATE ip_security_projection SET generation=42"); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	reader, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var value int
	if err := reader.Database().QueryRow("SELECT generation FROM ip_security_projection").Scan(&value); err != nil || value != 42 {
		t.Fatal(value, err)
	}
	if _, err := reader.Database().Exec("UPDATE ip_security_projection SET generation=0"); err == nil {
		t.Fatal("inspection handle admitted SQL writes")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := OpenReadOnly(cancelled, path); !errors.Is(err, context.Canceled) {
		t.Fatal("read-only initialization ignored cancellation", err)
	}
}

func TestExistingWriterNeverInitializesAbsentStore(t *testing.T) {
	ctx := context.Background()
	name := filepath.Join(t.TempDir(), "absent", "node.sqlite")
	if db, err := OpenExisting(ctx, name); err == nil {
		db.Close()
		t.Fatal("existing writer created absent database")
	}
	if _, err := os.Stat(filepath.Dir(name)); !os.IsNotExist(err) {
		t.Fatal("existing writer created parent", err)
	}
	db, err := Open(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = OpenExisting(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Database().Exec("UPDATE ip_security_projection SET generation=42"); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := OpenExisting(cancelled, name); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMaintenanceRejectsForeignSchemaWithoutModifyingStore(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "other.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Database().Exec("CREATE TABLE unrelated_store(id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, opener := range []func(context.Context, string) (*Store, error){OpenReadOnly, OpenExisting} {
		if s, err := opener(ctx, path); err == nil {
			s.Close()
			t.Fatal("foreign schema admitted")
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected database changed", err)
	}
}
