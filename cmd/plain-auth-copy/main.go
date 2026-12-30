// Command plain-auth-copy upgrades a stopped Plain database by one generation
// on a separate copy. The running service never converts a database in place.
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
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/schema"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/migrations"
	_ "modernc.org/sqlite"
)

func main() {
	args := os.Args[1:]
	copyDB, target := copyPlain, 17
	if len(args) > 0 {
		switch args[0] {
		case "-progress":
			args, copyDB, target = args[1:], copyProgress, 18
		case "-registration-policy":
			args, copyDB, target = args[1:], copyRegistrationPolicy, 19
		}
	}
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: plain-auth-copy STOPPED_PLAIN_16_DB NEW_PLAIN_17_DB")
		fmt.Fprintln(os.Stderr, "       plain-auth-copy -progress STOPPED_PLAIN_17_DB NEW_PLAIN_18_DB")
		fmt.Fprintln(os.Stderr, "       plain-auth-copy -registration-policy STOPPED_PLAIN_18_DB NEW_PLAIN_19_DB")
		os.Exit(2)
	}
	if err := copyDB(context.Background(), args[0], args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Verified Plain generation %d copy. Original retained.\n", target)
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
	return copyStopped(ctx, src, dst, 16)
}

func copyProgress(ctx context.Context, src, dst string) error {
	return copyStopped(ctx, src, dst, 17)
}

func copyRegistrationPolicy(ctx context.Context, src, dst string) error {
	return copyStopped(ctx, src, dst, 18)
}

func copyStopped(ctx context.Context, src, dst string, generation int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if strings.HasSuffix(strings.ToLower(dst), suffix) {
			return errors.New("destination must not be a SQLite sidecar")
		}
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
		return fmt.Errorf("source must be a stopped Plain %d database", generation)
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
	if err = convert(ctx, path, generation); err != nil {
		return err
	}
	if err = checkOffline(path); err != nil {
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
	current, err := os.Lstat(src)
	if err != nil || !os.SameFile(info, current) || !bytes.Equal(digest.Sum(nil), now.Sum(nil)) {
		return errors.New("source changed during conversion")
	}
	if err = checkOffline(src); err != nil {
		return err
	}
	if err = checkOffline(dst); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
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

// Hash all original tables in deterministic order after exact schema
// verification. Only the generation marker and the newly added tables can change.
// Never print the row values or their digest.
func businessDigest(ctx context.Context, db *sql.DB, newTables []string) ([]byte, error) {
	tables, err := db.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type='table' AND name NOT GLOB 'sqlite_*' AND name <> 'frontiercloud_schema' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer tables.Close()
	queries := []string{"SELECT singleton,created_at FROM frontiercloud_schema"}
	for tables.Next() {
		var table string
		if err := tables.Scan(&table); err != nil {
			return nil, err
		}
		if slices.Contains(newTables, table) {
			continue
		}
		queries = append(queries, `SELECT rowid,* FROM "`+strings.ReplaceAll(table, `"`, `""`)+`" ORDER BY rowid`)
	}
	if err := tables.Err(); err != nil {
		return nil, err
	}
	h := sha256.New()
	encoder := json.NewEncoder(h)
	for _, query := range queries {
		if err := encoder.Encode(query); err != nil {
			return nil, err
		}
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

func convert(ctx context.Context, path string, generation int) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(absolute), "/"), RawQuery: "mode=rw"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA journal_mode=DELETE"); err != nil {
		return err
	}
	if err := verifyCopy(ctx, db, generation); err != nil {
		return err
	}
	var additions []string
	switch generation {
	case 16:
		additions = []string{"public_auth"}
	case 17:
		additions = []string{"music_progress"}
	case 18:
		additions = []string{"registration_policy", "password_accounts"}
	default:
		return fmt.Errorf("unsupported source generation %d", generation)
	}
	before, err := businessDigest(ctx, db, additions)
	if err != nil {
		return err
	}
	statements, err := migrations.SQLiteSnapshot(generation + 1)
	if err != nil {
		return err
	}
	previous, err := migrations.SQLiteSnapshot(generation)
	if err != nil {
		return err
	}
	if len(statements) != len(previous)+len(additions) {
		return errors.New("unexpected snapshot layout")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, table := range additions {
		ddl := statements[len(previous)+i]
		if !strings.HasPrefix(ddl, "CREATE TABLE IF NOT EXISTS "+table+" (") {
			return errors.New("unexpected snapshot layout")
		}
		if _, err = tx.ExecContext(ctx, strings.Replace(ddl, " IF NOT EXISTS", "", 1)); err != nil {
			return err
		}
	}
	if generation == 16 {
		if _, err = tx.ExecContext(ctx, "INSERT INTO public_auth(user_id) SELECT user_id FROM karaoke_users"); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE frontiercloud_schema SET generation=? WHERE singleton=1 AND generation=?", generation+1, generation); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = verifyCopy(ctx, db, generation+1); err != nil {
		return err
	}
	after, err := businessDigest(ctx, db, additions)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return errors.New("original records changed during conversion")
	}
	var count int
	if generation == 16 {
		if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM karaoke_users LEFT JOIN public_auth USING(user_id) WHERE public_auth.user_id IS NULL OR factor<>'unbound' OR password_changed<>0 OR last_login<>0").Scan(&count); err != nil || count != 0 {
			return errors.New("initial authentication state mismatch")
		}
	} else {
		for _, table := range additions {
			if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 0 {
				return fmt.Errorf("initial %s table must be empty", table)
			}
		}
	}
	return db.Close()
}

func verifyCopy(ctx context.Context, db *sql.DB, generation int) error {
	if err := schema.VerifySQLiteSnapshot(ctx, db, generation); err != nil {
		return err
	}
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		return errors.New("integrity check failed")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&count); err != nil || count != 0 {
		return errors.New("foreign key check failed")
	}
	return nil
}
