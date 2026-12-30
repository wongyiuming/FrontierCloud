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
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/schema"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/migrations"
)

func newPlain16(t *testing.T, src string) *sql.DB {
	t.Helper()
	definitions, err := migrations.SQLiteSnapshot(16)
	if err != nil {
		t.Fatal(err)
	}
	// SHA-256 of the LF-joined statements in migrations/sqlite/0016-schema.json
	// at 3d483a7270564f594ba474aaf0f400430a8a7bcb, independent of generation 17.
	const prior = "1c9d93e070b0751568a5c884723fc53f353fced98cf1454231b40b69c9da7afc"
	if len(definitions) != 81 || fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(definitions, "\n")))) != prior {
		t.Fatal("fixture differs from the published generation 16 schema")
	}
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, ddl := range definitions {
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

func TestStoppedCopyProgressAndRollback(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	old, src, dst := filepath.Join(dir, "16.db"), filepath.Join(dir, "17.db"), filepath.Join(dir, "18.db")
	if err := newPlain16(t, old).Close(); err != nil {
		t.Fatal(err)
	}
	if err := copyPlain(ctx, old, src); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.VerifyPreparedSQLiteRuntime(ctx, db); err == nil {
		t.Fatal("generation 17 admitted by current runtime")
	}
	for _, stmt := range []string{
		"INSERT INTO karaoke_users VALUES('a','Demo','demo','fixture','active',2000,12,17,18)",
		"INSERT INTO public_auth(user_id,revision,epoch,factor,seed,last_step,codes) VALUES('a',7,4,'bound','sealed',93,'[\"digest\"]')",
		"INSERT INTO karaoke_recordings VALUES('r','a','s','demo.webm','audio/webm',12,NULL,'ready','Demo','[]',1,1)",
		"INSERT INTO cluster_storage_members VALUES('s',NULL,'MasterLocal','Direct',1,1000,22,15,900,'online',1,17)",
		"INSERT INTO global_media_objects VALUES('m','s','o','music/demo.mp3','h','audio',10,'etag','active',17,18)",
		"INSERT INTO media_visibility VALUES('music/hidden',1,17)",
		"INSERT INTO media_playback_stats VALUES('m','music/demo.mp3',41,1,17,18)",
		"INSERT INTO node_identity VALUES(1,'s','Master','https://master.test','fixture',17)",
	} {
		if _, err = db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := copyProgress(ctx, src, dst); err != nil {
		t.Fatal(err)
	}
	candidate, err := sql.Open("sqlite", dst)
	if err != nil {
		t.Fatal(err)
	}
	defer candidate.Close()
	if err := schema.VerifySQLiteSnapshot(ctx, candidate, 18); err != nil {
		t.Fatal(err)
	}
	if err := schema.VerifyPreparedSQLiteRuntime(ctx, candidate); err == nil {
		t.Fatal("generation 18 admitted by current runtime")
	}
	for _, query := range []string{
		"SELECT generation=18 FROM frontiercloud_schema",
		"SELECT COUNT(*)=0 FROM music_progress",
		"SELECT revision=7 AND epoch=4 AND factor='bound' AND seed='sealed' AND last_step=93 AND codes='[\"digest\"]' AND password_hash='fixture' AND quota_bytes=2000 AND used_bytes=12 FROM public_auth JOIN karaoke_users USING(user_id) WHERE user_id='a'",
		"SELECT size_bytes=12 AND storage_member_id='s' AND user_id='a' FROM karaoke_recordings WHERE recording_id='r'",
		"SELECT used_bytes=22 AND reserved_bytes=15 FROM cluster_storage_members WHERE member_id='s'",
		"SELECT play_score=41 AND storage_member_id='s' AND object_id='o' AND etag='etag' FROM global_media_objects JOIN media_playback_stats USING(media_id) WHERE media_id='m'",
		"SELECT hidden=1 FROM media_visibility WHERE relative_path='music/hidden'",
		"SELECT node_id='s' AND role='Master' AND private_key='fixture' FROM node_identity",
	} {
		var ok bool
		if err = candidate.QueryRow(query).Scan(&ok); err != nil || !ok {
			t.Fatalf("generation 18 copy did not preserve the fixture: %v", err)
		}
	}
	if err = candidate.Close(); err != nil {
		t.Fatal(err)
	}
	if copyProgress(ctx, src, dst) == nil || copyProgress(ctx, dst, filepath.Join(dir, "repeat.db")) == nil ||
		copyProgress(ctx, old, filepath.Join(dir, "skip.db")) == nil {
		t.Fatal("existing destination or wrong source generation admitted")
	}
	// Confirm an isolated rollback using only the original generation's layout.
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(src), "/"), RawQuery: "mode=ro"}
	rollback, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rollback.Close()
	if err := schema.VerifySQLiteSnapshot(ctx, rollback, 17); err != nil {
		t.Fatal(err)
	}
	var result string
	if err := rollback.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		t.Fatal("rollback integrity check failed", err)
	}
	if err := rollback.Close(); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(src); err != nil || !bytes.Equal(original, after) {
		t.Fatal("stopped generation 17 source changed", err)
	}
}

func TestStoppedCopyRegistrationPolicy(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "18.db"), filepath.Join(dir, "19.db")
	definitions, err := migrations.SQLiteSnapshot(18)
	if err != nil {
		t.Fatal(err)
	}
	// Pin the published pre-release snapshot independently of the converter.
	const prior = "42b86264436f2e67e854fadef0e53e7864d6765c28dff25596e109f0ddad42d7"
	if len(definitions) != 83 || fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(definitions, "\n")))) != prior {
		t.Fatal("fixture differs from the published generation 18 schema")
	}
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, ddl := range definitions {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		"INSERT INTO frontiercloud_schema VALUES(1,18,100)",
		"INSERT INTO karaoke_users VALUES('a','Demo','demo','fixture','active',2000,12,17,18),('b','Other','other','legacy','active',700,0,17,18)",
		"INSERT INTO public_auth(user_id,revision,epoch,factor,seed,last_step,codes,last_login) VALUES('a',7,4,'bound','sealed',93,'[\"digest\"]',99)",
		"INSERT INTO public_auth(user_id) VALUES('b')",
		"INSERT INTO music_progress VALUES('a',hex(zeroblob(32)),hex(zeroblob(32)),'music/demo.mp3',137420,275000,'paused',hex(zeroblob(32)),3,5,17,12345)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = copyRegistrationPolicy(ctx, src, dst); err != nil {
		t.Fatal(err)
	}
	if copyRegistrationPolicy(ctx, src, dst) == nil || copyRegistrationPolicy(ctx, dst, filepath.Join(dir, "again.db")) == nil {
		t.Fatal("existing output or already converted copy admitted")
	}
	if after, err := os.ReadFile(src); err != nil || !bytes.Equal(original, after) {
		t.Fatal("stopped generation 18 source changed", err)
	}
	candidate, err := sqlite.OpenExisting(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer candidate.Close()
	for _, query := range []string{
		"SELECT generation=19 AND created_at=100 FROM frontiercloud_schema",
		"SELECT COUNT(*)=0 FROM registration_policy",
		"SELECT COUNT(*)=0 FROM password_accounts",
		"SELECT revision=7 AND epoch=4 AND factor='bound' AND seed='sealed' AND last_step=93 AND codes='[\"digest\"]' AND last_login=99 FROM public_auth WHERE user_id='a'",
		"SELECT factor='unbound' AND last_login=0 FROM public_auth WHERE user_id='b'",
		"SELECT position_ms=137420 AND duration_ms=275000 AND state='paused' AND generation=3 AND sequence=5 AND revision=17 FROM music_progress WHERE user_id='a'",
	} {
		var ok bool
		if err := candidate.Database().QueryRow(query).Scan(&ok); err != nil || !ok {
			t.Fatalf("generation 19 copy did not preserve the fixture: %v", err)
		}
	}
}

func TestStoppedCopyFollowerAndInvalidSources(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name, change string
	}{
		{"follower", ""},
		{"missing index", "DROP INDEX idx_karaoke_users_status"},
		{"unexpected table", "CREATE TABLE unrelated(id INTEGER PRIMARY KEY)"},
		{"missing owner", "INSERT INTO public_auth(user_id) VALUES('unknown')"},
		{"multiple schema records", "INSERT INTO frontiercloud_schema VALUES(2,17,200)"},
		{"sidecar", ""},
		{"cancelled", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			old, src, dst := filepath.Join(dir, "16.db"), filepath.Join(dir, "17.db"), filepath.Join(dir, "18.db")
			if err := newPlain16(t, old).Close(); err != nil {
				t.Fatal(err)
			}
			if err := copyPlain(ctx, old, src); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", src)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, stmt := range []string{
				"PRAGMA foreign_keys=OFF",
				"INSERT INTO node_identity VALUES(1,'s','Follower','https://storage.test','fixture',17)",
				"INSERT INTO karaoke_users VALUES('a','a','a','!','deleted',0,0,17,18)",
				tc.change,
			} {
				if stmt != "" {
					if _, err := db.Exec(stmt); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			run, cancel := context.WithCancel(ctx)
			defer cancel()
			switch tc.name {
			case "sidecar":
				if err := os.WriteFile(src+"-shm", []byte("pending"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			err = copyProgress(run, src, dst)
			if tc.name != "follower" {
				if err == nil {
					t.Fatal("invalid source published")
				}
				if _, err := os.Stat(dst); !os.IsNotExist(err) {
					t.Fatal("partial output left behind")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			current := filepath.Join(dir, "19.db")
			if err := copyRegistrationPolicy(ctx, dst, current); err != nil {
				t.Fatal(err)
			}
			copy, err := sqlite.OpenExisting(ctx, current)
			if err != nil {
				t.Fatal(err)
			}
			defer copy.Close()
			var count int
			if err := copy.Database().QueryRow("SELECT COUNT(*) FROM karaoke_users LEFT JOIN public_auth USING(user_id) WHERE status='deleted' AND public_auth.user_id IS NULL").Scan(&count); err != nil || count != 1 {
				t.Fatal("follower deletion tombstone changed", err)
			}
		})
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
	src, auth := filepath.Join(dir, "plain16.db"), filepath.Join(dir, "plain17.db")
	progress, dst := filepath.Join(dir, "plain18.db"), filepath.Join(dir, "plain19.db")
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
	if err = copyPlain(ctx, src, auth); err != nil {
		t.Fatal(err)
	}
	if err = copyProgress(ctx, auth, progress); err != nil {
		t.Fatal(err)
	}
	if err = copyRegistrationPolicy(ctx, progress, dst); err != nil {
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
		if _, err = service.Login(ctx, flow, name, password, "", "", info); err != nil || flow.Step != step {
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
