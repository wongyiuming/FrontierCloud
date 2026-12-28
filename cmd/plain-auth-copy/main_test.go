package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/migrations"
)

func newPlain16(t *testing.T, src string) *sql.DB {
	t.Helper()
	definitions, err := migrations.Statements("sqlite")
	if err != nil {
		t.Fatal(err)
	}
	// SHA-256 of the LF-joined statements in migrations/sqlite/0016-schema.json
	// at 3d483a7270564f594ba474aaf0f400430a8a7bcb, independent of generation 17.
	const prior = "1c9d93e070b0751568a5c884723fc53f353fced98cf1454231b40b69c9da7afc"
	if len(definitions) != 82 || fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(definitions[:81], "\n")))) != prior {
		t.Fatal("fixture differs from the published generation 16 schema")
	}
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, ddl := range definitions[:81] {
		if _, err = db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec("INSERT INTO frontiercloud_schema VALUES(1,16,100)"); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestStoppedCopyPreservesAccountsAndRecordings(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "source.db"), filepath.Join(dir, "copy.db")
	db := newPlain16(t, src)
	for _, stmt := range []string{
		"INSERT INTO karaoke_users VALUES('a','Alice','alice','unchanged-hash','active',2000,12,17,18),('b','Other','other','fixture','banned',400,0,17,18),('c','Third','third','different','deleting',100,0,17,18)",
		"INSERT INTO karaoke_recordings VALUES('r','a','s','demo.webm','audio/webm',12,NULL,'ready','Demo','[]',1,1)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	prior, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if copyPlain(stopped, src, dst) == nil {
		t.Fatal("cancelled copy published")
	}
	if _, err = os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("partial output left behind")
	}
	if err = copyPlain(ctx, src, dst); err != nil {
		t.Fatal(err)
	}
	if copyPlain(ctx, src, dst) == nil {
		t.Fatal("existing copy overwritten")
	}
	if copyPlain(ctx, dst, filepath.Join(dir, "again.db")) == nil {
		t.Fatal("new generation converted twice")
	}
	actual, err := os.ReadFile(src)
	if err != nil || !bytes.Equal(prior, actual) {
		t.Fatal("source modified")
	}
	copyDB, err := sql.Open("sqlite", dst)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	for query, want := range map[string]int{
		"SELECT COUNT(*) FROM public_auth WHERE factor='unbound' AND password_changed=0 AND last_login=0":                                                                                                        3,
		"SELECT COUNT(*) FROM karaoke_users WHERE status IN ('banned','deleting')":                                                                                                                               2,
		"SELECT COUNT(*) FROM karaoke_users JOIN karaoke_recordings USING(user_id) WHERE user_id='a' AND username_key='alice' AND password_hash='unchanged-hash' AND quota_bytes=2000 AND used_bytes=size_bytes": 1,
		"SELECT generation FROM frontiercloud_schema": 17,
	} {
		var got int
		if err = copyDB.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Fatalf("copy mismatch %d %d %v", got, want, err)
		}
	}
	db, err = sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP INDEX idx_karaoke_users_status"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if copyPlain(ctx, src, filepath.Join(dir, "broken.db")) == nil {
		t.Fatal("damaged schema admitted")
	}
	if err = os.WriteFile(src+"-wal", []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if copyPlain(ctx, src, filepath.Join(dir, "unsafe.db")) == nil {
		t.Fatal("uncheckpointed input admitted")
	}
}

func TestPlain16ExistingUserEnrollmentAndOfflineRollbackRealRedis(t *testing.T) {
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("disposable Redis not configured")
	}
	options, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal("parse disposable Redis URL")
	}
	client := redis.NewClient(options)
	defer client.Close()

	ctx := t.Context()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "plain16.db"), filepath.Join(dir, "plain17.db")
	legacy := newPlain16(t, src)
	if _, err = legacy.Exec("INSERT INTO node_identity VALUES(1,?,'Master','https://master.test','fixture',100)", strings.Repeat("a", 32)); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(rand.Text())))[:32]
	name, password := "Legacy"+id[:12], "Ab7!"+rand.Text()
	// HashPassword is unchanged from the generation 16 scrypt implementation.
	verifier, err := karaoke.HashPassword(ctx, password)
	if err != nil || !strings.HasPrefix(verifier, "scrypt$16384$8$1$") {
		t.Fatal("generate legacy scrypt verifier")
	}
	if _, err = legacy.Exec("INSERT INTO karaoke_users VALUES(?,?,?,?,'active',2000,12,17,18)", id, name, strings.ToLower(name), verifier); err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.Exec("INSERT INTO karaoke_recordings VALUES('r',?,?,'demo.webm','audio/webm',12,NULL,'ready','Demo','[]',1,1)", id, strings.Repeat("a", 32)); err != nil {
		t.Fatal(err)
	}
	if err = legacy.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = copyPlain(ctx, src, dst); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.OpenExisting(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := karaoke.New(db.Karaoke(), db.Nodes(), karaoke.NewRedisCache(client))
	service.ConfigureFactors(t.TempDir())
	info := karaoke.RequestInfo{IP: "192.0.2.162", RequestID: "offline-migration"}
	var seed string
	for _, step := range []string{"bind", "verify"} {
		flow, preSession, err := service.StartFlow(ctx, info.IP)
		if err != nil {
			t.Fatal(err)
		}
		if err = service.Login(ctx, flow, name, password, "", "", info); err != nil || flow.Step != step {
			t.Fatal("legacy password did not reach expected step", step, err)
		}
		if current, err := service.CurrentUser(ctx, preSession, "", "", false, true); err != nil || current != nil {
			t.Fatal("password alone admitted a session", err)
		}
		state, err := db.Karaoke().AuthState(ctx, id)
		if err != nil || state.PasswordChanged != 0 {
			t.Fatal("unexpected account state", err)
		}
		wantCodes := 0
		if step == "bind" {
			wantCodes = 8
			if state.Factor != "unbound" || state.LastLogin != 0 {
				t.Fatal("legacy account already enrolled or logged in")
			}
			seed, _, err = service.Enrollment(ctx, flow)
			if err != nil || seed == "" {
				t.Fatal("missing first enrollment", err)
			}
		} else if state.Factor != "bound" || state.LastLogin == 0 || state.LastStep == 0 {
			t.Fatal("confirmed enrollment did not persist")
		}
		// Use the next permitted authenticator step for the second login.
		at := time.Unix(max(time.Now().Unix()/30, state.LastStep+1)*30, 0)
		code, err := totp.GenerateCode(seed, at)
		if err != nil {
			t.Fatal("generate synthetic authenticator proof")
		}
		result, err := service.Verify(ctx, flow, code, info)
		if err != nil || result.Relogin || len(result.Codes) != wantCodes {
			t.Fatal("confirm enrollment or login", step, err)
		}
		session := result.Session
		current, err := service.CurrentUser(ctx, session.Token, session.CSRF, session.CSRF, true, false)
		if err != nil || current == nil || current.ID != id || current.PasswordHash != verifier || current.Quota != 2000 || current.Used != 12 {
			t.Fatal("verified session lost the legacy account or quota", err)
		}
		if err = service.Logout(ctx, *current, session.Token, info); err != nil {
			t.Fatal(err)
		}
		if current, err = service.CurrentUser(ctx, session.Token, "", "", false, true); err != nil || current != nil {
			t.Fatal("converted session survived logout", err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen the untouched source offline, without launching a generation 16 server.
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(src), "/"), RawQuery: "mode=ro"}
	rollback, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rollback.Close()
	var integrity string
	if err = rollback.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("rollback integrity check failed", err)
	}
	var count int
	if err = rollback.QueryRow(`SELECT COUNT(*) FROM karaoke_users JOIN karaoke_recordings USING(user_id)
		WHERE user_id=? AND password_hash=? AND quota_bytes=2000 AND used_bytes=size_bytes AND state='ready'
		AND (SELECT generation FROM frontiercloud_schema WHERE singleton=1)=16
		AND NOT EXISTS (SELECT 1 FROM sqlite_master WHERE name='public_auth')`, id, verifier).Scan(&count); err != nil || count != 1 {
		t.Fatal("offline rollback lost the original schema, account or recording", err)
	}
	if err = rollback.Close(); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(src); err != nil || !bytes.Equal(before, after) {
		t.Fatal("original database was modified", err)
	}
}
