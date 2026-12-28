// Command plain-auth-copy prepares an offline copy of a stopped Plain 16
// database. The running service never converts a database in place.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/schema"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/migrations"
	_ "modernc.org/sqlite"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "Usage: plain-auth-copy STOPPED_PLAIN_16_DB NEW_PLAIN_17_DB")
		os.Exit(2)
	}
	if err := copyPlain(context.Background(), os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Verified Plain generation 17 copy. Original retained.")
}

func checkOffline(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return errors.New("sidecar found or unreadable, close SQLite cleanly before converting")
		}
	}
	return nil
}

func copyPlain(ctx context.Context, src, dst string) error {
	if migrations.Generation != 17 {
		return errors.New("requires the Plain generation 17 source")
	}
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return errors.New("destination must not exist")
	}
	if err := checkOffline(dst); err != nil {
		return err
	}
	if err := checkOffline(src); err != nil {
		return err
	}
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("source must be a stopped Plain 16 database")
	}
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".plain-auth-copy-*")
	if err != nil {
		return err
	}
	path := tmp.Name()
	defer os.Remove(path)
	defer tmp.Close()
	digest := sha256.New()
	if _, err = io.Copy(io.MultiWriter(tmp, digest), source); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = convert(ctx, path); err != nil {
		return err
	}
	if err = checkOffline(src); err != nil {
		return err
	}
	if err = checkOffline(path); err != nil {
		return err
	}
	if err = checkOffline(dst); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	again, err := os.Open(src)
	if err != nil {
		return err
	}
	defer again.Close()
	now := sha256.New()
	if _, err = io.Copy(now, again); err != nil {
		return err
	}
	if !bytes.Equal(digest.Sum(nil), now.Sum(nil)) {
		return errors.New("source changed during conversion")
	}
	// Publish without replacing an existing destination, even on a concurrent retry.
	if err = os.Link(path, dst); err != nil {
		return err
	}
	if f, err := os.Open(dir); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
	return nil
}

// Compare every existing user field, recording and allocation across the
// transaction. Never print their values or the verifier digest.
func businessDigest(ctx context.Context, db *sql.DB) ([]byte, error) {
	h := sha256.New()
	encoder := json.NewEncoder(h)
	for _, query := range []string{
		"SELECT * FROM karaoke_users ORDER BY user_id",
		"SELECT * FROM karaoke_recordings ORDER BY recording_id",
		"SELECT * FROM karaoke_registration_daily ORDER BY client_ip,day_key",
	} {
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			return nil, err
		}
		values := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range dest {
			dest[i] = &values[i]
		}
		for rows.Next() {
			if err = rows.Scan(dest...); err != nil {
				rows.Close()
				return nil, err
			}
			if err = encoder.Encode(values); err != nil {
				rows.Close()
				return nil, err
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return h.Sum(nil), nil
}

func convert(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA journal_mode=DELETE"); err != nil {
		return err
	}
	var gen int
	if err = db.QueryRowContext(ctx, "SELECT generation FROM frontiercloud_schema WHERE singleton=1").Scan(&gen); err != nil || gen != 16 {
		return errors.New("expected Plain generation 16")
	}
	before, err := businessDigest(ctx, db)
	if err != nil {
		return err
	}
	statements, err := migrations.Statements("sqlite")
	if err != nil {
		return err
	}
	ddl := statements[len(statements)-1]
	if !strings.HasPrefix(ddl, "CREATE TABLE IF NOT EXISTS public_auth (") {
		return errors.New("unexpected snapshot layout")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{strings.Replace(ddl, " IF NOT EXISTS", "", 1),
		"INSERT INTO public_auth(user_id) SELECT user_id FROM karaoke_users",
		"UPDATE frontiercloud_schema SET generation=17 WHERE singleton=1 AND generation=16"} {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// All prior tables and indexes are unchanged in 17. The canonical strict
	// verifier therefore validates both the source layout and the new table.
	if err = schema.VerifyPreparedSQLiteRuntime(ctx, db); err != nil {
		return err
	}
	after, err := businessDigest(ctx, db)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return errors.New("account or recording mismatch")
	}
	var result string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		return errors.New("integrity check failed")
	}
	var count int
	if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&count); err != nil || count != 0 {
		return errors.New("foreign key check failed")
	}
	if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM karaoke_users LEFT JOIN public_auth USING(user_id) WHERE public_auth.user_id IS NULL OR factor<>'unbound' OR password_changed<>0 OR last_login<>0").Scan(&count); err != nil || count != 0 {
		return errors.New("initial authentication state mismatch")
	}
	return db.Close()
}
