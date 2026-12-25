package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/migrations"
)

func TestInitializeFixedSchema(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, change string }{
		{"same version", ""},
		{"different version", "UPDATE frontiercloud_schema SET generation=generation-1"},
		{"foreign table", "CREATE TABLE unrelated_store(id INTEGER PRIMARY KEY)"},
		{"foreign view", "CREATE VIEW obsolete_view AS SELECT 1"},
		{"missing table", "DROP TABLE karaoke_users"},
		{"modified table", "ALTER TABLE karaoke_users ADD COLUMN surprise INTEGER"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := Open(filepath.Join(t.TempDir(), "schema.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := db.Initialize(ctx); err != nil {
				t.Fatal(err)
			}
			if tc.change != "" {
				if _, err := db.database.Exec(tc.change); err != nil {
					t.Fatal(err)
				}
			}
			var before, after int
			if err := db.database.QueryRow("PRAGMA schema_version").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if err := db.Initialize(ctx); (err != nil) != (tc.change != "") {
				t.Fatalf("unexpected admission result: %v", err)
			}
			if err := db.database.QueryRow("PRAGMA schema_version").Scan(&after); err != nil || before != after {
				t.Fatalf("startup changed existing DDL: %d -> %d (%v)", before, after, err)
			}
			var generation int
			if err := db.database.QueryRow("SELECT generation FROM frontiercloud_schema").Scan(&generation); err != nil {
				t.Fatal(err)
			}
			expected := migrations.Generation
			if tc.name == "different version" {
				expected--
			}
			if generation != expected {
				t.Fatalf("schema version changed: %d", generation)
			}
		})
	}
}

func TestFixedSchemaReportsAllDifferencesWithoutChangingSource(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "schema.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"UPDATE frontiercloud_schema SET generation=generation-1",
		"DROP TABLE media_lyric_links",
		"DROP INDEX idx_karaoke_recording_member",
		"ALTER TABLE karaoke_users DROP COLUMN used_bytes",
		"ALTER TABLE karaoke_users ADD COLUMN imported_used INTEGER",
		"ALTER TABLE karaoke_users DROP COLUMN quota_bytes",
		"ALTER TABLE karaoke_users ADD COLUMN quota_bytes TEXT",
	} {
		if _, err := db.database.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	err = db.Initialize(ctx)
	if err == nil {
		t.Fatal("incompatible database admitted")
	}
	for _, expected := range []string{
		"installed schema version", "missing table media_lyric_links",
		"missing index idx_karaoke_recording_member",
		"table karaoke_users", "missing column used_bytes",
		"incompatible column quota_bytes", "unexpected column imported_used",
	} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("missing diagnostic %q in %v", expected, err)
		}
	}
	var obsolete, restored int
	if err := db.database.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_xinfo('karaoke_users') WHERE name='imported_used'), EXISTS(SELECT 1 FROM sqlite_schema WHERE name='media_lyric_links')").Scan(&obsolete, &restored); err != nil || obsolete != 1 || restored != 0 {
		t.Fatalf("inspection changed source: obsolete=%d restored=%d (%v)", obsolete, restored, err)
	}
}
