package business_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func progressUser(t testing.TB, db *sqlite.Store, id, name string) store.KaraokeUser {
	t.Helper()
	ctx := t.Context()
	repo := db.Karaoke()
	user := store.KaraokeUser{ID: id, Username: name, NameKey: name, PasswordHash: "fixture", Quota: store.GiB}
	if err := repo.RegisterUser(ctx, user, "192.0.2.218", "20261223", store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	current, err := repo.UserByID(ctx, id)
	if err != nil || current == nil {
		t.Fatal("missing registered user", err)
	}
	auth, err := repo.AuthState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	auth.Factor, auth.Seed, auth.LastLogin = "bound", "fixture", time.Now().Unix()
	if err = repo.UpdateAuth(ctx, *current, auth, "", store.KaraokeAudit{Action: "login"}); err != nil {
		t.Fatal(err)
	}
	current.SessionEpoch = auth.Epoch
	current.SessionProof = "totp"
	return *current
}

func progressFixture(t testing.TB, master bool) (*sqlite.Store, store.KaraokeUser, store.MusicProgress) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "progress.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = db.Nodes().InitializeIdentity(ctx, store.NodeIdentity{ID: strings.Repeat("a", 32), Role: "Standalone", PrivateKey: "fixture", CreatedAt: 100})
	if err != nil {
		t.Fatal(err)
	}
	track := store.MediaObject{Path: "music/Live/Shanghai/track 8.mp3", Kind: "audio"}
	ids, err := db.Media().EnsureObjects(ctx, []store.MediaObject{track})
	if err != nil {
		t.Fatal(err)
	}
	p := store.MusicProgress{
		ResourceID: ids[track.Path], Path: track.Path, Version: strings.Repeat("b", 64),
		PositionMS: 137420, DurationMS: 275000, Writer: strings.Repeat("c", 64), Sequence: 1, State: "playing",
	}
	if master {
		_, err = db.Nodes().PromoteIdentity(ctx, store.NodePromotion{
			Role: "Master", Endpoint: "https://example.test", Allocation: store.GiB, PhysicalFree: 5 * store.GiB,
			Media: []store.LocalMedia{{MediaObject: track, Bytes: 256, ETag: "fixture"}},
		}, store.NodeAudit{})
		if err != nil {
			t.Fatal(err)
		}
		row, err := db.Pool().Resource(ctx, p.ResourceID)
		if err != nil {
			t.Fatal(err)
		}
		p.Version = store.GlobalMusicVersion(row)
	}
	return db, progressUser(t, db, strings.Repeat("1", 32), "alice"), p
}

func TestMusicProgressFencesWritersAndPersistsTrackMilliseconds(t *testing.T) {
	db, user, start := progressFixture(t, true)
	ctx := t.Context()
	repo := db.Karaoke().(store.MusicProgressRepository)
	catalog := repo.(interface{ CatalogGeneration() uint64 })
	generation := catalog.CatalogGeneration()
	if p, err := repo.MusicProgress(ctx, user); err != nil || p != (store.MusicProgress{}) {
		t.Fatal("unexpected initial bookmark", err)
	}
	write := func(request store.MusicProgress, revision, generation int64) store.MusicProgress {
		t.Helper()
		got, err := repo.SaveMusicProgress(ctx, user, request)
		if err != nil || got.Revision != revision || got.Generation != generation || got.UpdatedMS <= 0 {
			t.Fatal("unexpected acknowledgement", got, err)
		}
		if again, err := repo.SaveMusicProgress(ctx, user, request); err != nil || again != got {
			t.Fatal("retry advanced state", again, err)
		}
		want := got
		want.TrackNumber = 1
		if got.State == "completed" {
			want = store.MusicProgress{Generation: generation, Revision: revision, State: "completed"}
		}
		if snapshot, err := repo.MusicProgress(ctx, user); err != nil || snapshot != want {
			t.Fatal("read differs from confirmation", snapshot, err)
		}
		return got
	}
	stale := func(request store.MusicProgress) {
		t.Helper()
		if _, err := repo.SaveMusicProgress(ctx, user, request); !errors.Is(err, store.ErrProgressConflict) {
			t.Fatal("stale report accepted", request, err)
		}
	}
	desktop := write(start, 1, 1)
	mobile := desktop
	mobile.Writer = strings.Repeat("d", 64)
	desktop.Sequence, desktop.PositionMS = 3, 147420
	desktop = write(desktop, 2, 1)
	stale(start)
	desktop.PositionMS++
	stale(desktop)
	// Ongoing writes leave the active generation unchanged during buffering.
	mobile.PositionMS = 148090
	mobile = write(mobile, 3, 2)
	desktop.Sequence, desktop.State = 4, "paused"
	stale(desktop)
	mobile.Sequence, mobile.PositionMS, mobile.State = 2, 188600, "paused"
	mobile = write(mobile, 4, 2)
	mobile.Sequence, mobile.PositionMS = 3, 42300
	mobile = write(mobile, 5, 2)
	mobile.Sequence, mobile.PositionMS = 4, 274999
	mobile = write(mobile, 6, 2)
	if catalog.CatalogGeneration() != generation {
		t.Fatal("progress invalidated the shared catalog")
	}
	stats, err := db.Media().Stats(ctx, []string{start.ResourceID})
	if err != nil || len(stats) != 0 {
		t.Fatal("progress created a play", stats, err)
	}
	var file string
	if err = db.Database().QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.OpenExisting(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	repo = reopened.Karaoke().(store.MusicProgressRepository)
	if p, err := repo.MusicProgress(ctx, user); err != nil || p.PositionMS != mobile.PositionMS || p.Revision != mobile.Revision || p.Generation != mobile.Generation || p.Writer != mobile.Writer {
		t.Fatal("restart lost progress", p, err)
	}
	mobile.Sequence, mobile.PositionMS, mobile.State = 5, mobile.DurationMS, "completed"
	mobile = write(mobile, 7, 2)
	mobile.Sequence, mobile.PositionMS, mobile.State = 6, 1, "playing"
	stale(mobile)
	start.Writer, start.Generation = strings.Repeat("e", 64), 2
	write(start, 8, 3)
}

func TestMusicProgressConcurrentTakeoverAndOutOfOrderReports(t *testing.T) {
	db, user, p := progressFixture(t, false)
	ctx := t.Context()
	repo := db.Karaoke().(store.MusicProgressRepository)
	var wg sync.WaitGroup
	var wins atomic.Int32
	save := func(request store.MusicProgress) {
		if _, err := repo.SaveMusicProgress(ctx, user, request); err == nil {
			wins.Add(1)
		} else if !errors.Is(err, store.ErrProgressConflict) {
			t.Error(err)
		}
	}
	for i := range 16 {
		wg.Go(func() {
			req := p
			req.Writer = fmt.Sprintf("%064x", i)
			save(req)
		})
	}
	wg.Wait()
	first, err := repo.MusicProgress(ctx, user)
	if err != nil || wins.Load() != 1 || first.Revision != 1 {
		t.Fatal("overlapping starts", wins.Load(), first, err)
	}
	for i := range 16 {
		wg.Go(func() {
			req := first
			req.Sequence = int64(i + 2)
			req.PositionMS -= req.Sequence
			save(req)
		})
	}
	wg.Wait()
	if got, err := repo.MusicProgress(ctx, user); err != nil || got.Sequence != 17 || got.PositionMS != 137403 || got.Revision != int64(wins.Load()) {
		t.Fatal("older sequence won", got, err)
	}
}

func TestMusicProgressVisibilityVersionAndOrdinal(t *testing.T) {
	db, user, request := progressFixture(t, true)
	ctx := t.Context()
	repo := db.Karaoke().(store.MusicProgressRepository)
	saved, err := repo.SaveMusicProgress(ctx, user, request)
	if err != nil {
		t.Fatal(err)
	}
	unavailable := func() {
		t.Helper()
		redacted := store.MusicProgress{Generation: saved.Generation, Revision: saved.Revision}
		if got, err := repo.MusicProgress(ctx, user); err != nil || got != redacted {
			t.Fatal("unavailable bookmark disclosed", err)
		}
		if _, err := repo.SaveMusicProgress(ctx, user, request); !errors.Is(err, store.ErrProgressUnavailable) {
			t.Fatal("write bypassed visibility or version", err)
		}
	}
	for _, name := range []string{"music", "music/Live", "music/Live/Shanghai", request.Path} {
		if err = db.Media().SetHidden(ctx, []string{name}, true, store.AdminAudit{}); err != nil {
			t.Fatal(err)
		}
		unavailable()
		if err = db.Media().SetHidden(ctx, []string{name}, false, store.AdminAudit{}); err != nil {
			t.Fatal(err)
		}
	}
	// A rename exposes the same content under its new visible path only.
	const dir = "music/Live/现场%_"
	op, err := db.Pool().PrepareGlobalRename(ctx, "music/Live/Shanghai", dir, store.AdminAudit{})
	if err != nil {
		t.Fatal(err)
	}
	unavailable()
	if err = db.Pool().CompleteGlobalRename(ctx, op.ID); err != nil {
		t.Fatal(err)
	}
	if err = db.Pool().CompleteGlobalRenameCleanup(ctx, op.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveMusicProgress(ctx, user, request); !errors.Is(err, store.ErrProgressUnavailable) {
		t.Fatal("old path accepted", err)
	}
	request.Path = dir + "/track 8.mp3"
	if retry, err := repo.SaveMusicProgress(ctx, user, request); err != nil || retry.Revision != saved.Revision || retry.Path != request.Path {
		t.Fatal("rename broke idempotent retry", err)
	}
	for _, name := range []string{dir + "/1.mp3", dir + "/2.mp3", dir + "/zzz.mp3", "music/Live/现场X/track 8.mp3"} {
		v, err := db.Pool().ReserveUpload(ctx, name, "primary", 10, 10*store.GiB, store.AdminAudit{})
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Pool().CompleteMasterUpload(ctx, v.ID, store.MediaObject{ID: v.MediaID, Path: name, Kind: v.Kind}, 10, `"`+strings.Repeat("f", 64)+`"`, 10*store.GiB, store.AdminAudit{}); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "zzz.mp3") {
			if _, err = db.Pool().SetGlobalPreference(ctx, v.MediaID, 10, store.AdminAudit{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = db.Media().SetHidden(ctx, []string{dir + "/2.mp3"}, true, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.MusicProgress(ctx, user); err != nil || got.Path != request.Path || got.TrackNumber != 3 || got.PositionMS != 137420 || got.ResourceID != saved.ResourceID {
		t.Fatal("wrong queue after rename, hide or priority change", got, err)
	}
	if _, err = db.Database().Exec("UPDATE global_media_objects SET etag='new' WHERE media_id=?", request.ResourceID); err != nil {
		t.Fatal(err)
	}
	unavailable()
	if _, err = db.Database().Exec("DELETE FROM global_media_objects WHERE media_id=?", request.ResourceID); err != nil {
		t.Fatal(err)
	}
	unavailable()
	var n int
	if err = db.Database().QueryRow("SELECT COUNT(*) FROM music_progress").Scan(&n); err != nil || n != 1 {
		t.Fatal("unavailability erased writer generation", n, err)
	}
}

func TestMusicProgressRemoteOwnersAndTrackChange(t *testing.T) {
	f := retirementMasterDatabase(t)
	ctx := t.Context()
	user := progressUser(t, f.db.(*sqlite.Store), strings.Repeat("1", 32), "alice")
	repo := f.db.Karaoke().(store.MusicProgressRepository)
	if err := f.db.Media().SetHidden(ctx, []string{f.base}, false, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	direct, err := f.db.Pool().Resource(ctx, f.objects[1].MediaID)
	if err != nil || direct.Transport != "Direct" {
		t.Fatal("Direct fixture", err)
	}
	start := store.MusicProgress{
		ResourceID: direct.ID, Version: store.GlobalMusicVersion(direct), Path: direct.Path,
		PositionMS: 137420, DurationMS: 275000, Writer: strings.Repeat("c", 64), Sequence: 1, State: "playing",
	}
	p, err := repo.SaveMusicProgress(ctx, user, start)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.raw.Exec("UPDATE cluster_storage_members SET health='offline' WHERE member_id=?", f.source); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.MusicProgress(ctx, user); err != nil || got.ResourceID != direct.ID || got.TrackNumber != 2 {
		t.Fatal("offline owner lost retryable bookmark", err)
	}
	upload, err := f.db.Pool().ReserveUpload(ctx, "music/Relay/track1.mp3", "relay", 17, 10*store.GiB, store.AdminAudit{})
	if err != nil {
		t.Fatal(err)
	}
	relay, err := f.db.Pool().FinalizeUpload(ctx, upload.ID, upload.MediaID, 17, `"fixture"`, store.AdminAudit{})
	if err != nil || relay.Transport != "Relay" {
		t.Fatal("Relay fixture", err)
	}
	p.ResourceID, p.Version, p.Path = relay.ID, store.GlobalMusicVersion(relay), relay.Path
	p.PositionMS, p.Sequence = 621, 2
	if _, err = repo.SaveMusicProgress(ctx, user, p); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.SaveMusicProgress(ctx, user, start); !errors.Is(err, store.ErrProgressConflict) {
		t.Fatal("delayed old track replaced current one", err)
	}
	if got, err := repo.MusicProgress(ctx, user); err != nil || got.ResourceID != relay.ID || got.TrackNumber != 1 || got.PositionMS != 621 {
		t.Fatal("same-name track or prior position substituted", err)
	}
	// Simulate a stale owner link without touching any actual peer.
	if _, err = f.raw.Exec("UPDATE node_relationships SET peer_id=? WHERE peer_id=?", strings.Repeat("0", 32), relay.MemberID); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.MusicProgress(ctx, user); err != nil || got != (store.MusicProgress{Generation: 1, Revision: 2}) {
		t.Fatal("broken owner link disclosed a track", err)
	}
	if _, err = repo.SaveMusicProgress(ctx, user, p); !errors.Is(err, store.ErrProgressUnavailable) {
		t.Fatal("retry bypassed the owner check", err)
	}
}

func TestMusicProgressRejectsInvalidValues(t *testing.T) {
	db, user, p := progressFixture(t, true)
	repo := db.Karaoke().(store.MusicProgressRepository)
	for _, mutate := range []func(*store.MusicProgress){
		func(p *store.MusicProgress) { p.PositionMS = -1 },
		func(p *store.MusicProgress) { p.PositionMS = p.DurationMS },
		func(p *store.MusicProgress) { p.PositionMS = p.DurationMS + 1 },
		func(p *store.MusicProgress) { p.DurationMS = 0 },
		func(p *store.MusicProgress) { p.DurationMS = 604800001 },
		func(p *store.MusicProgress) { p.State = "completed" },
		func(p *store.MusicProgress) { p.State = "waiting" },
		func(p *store.MusicProgress) { p.Generation = -1 },
		func(p *store.MusicProgress) { p.Sequence = 0 },
		func(p *store.MusicProgress) { p.Sequence = 1 << 53 },
		func(p *store.MusicProgress) { p.Writer = "" },
		func(p *store.MusicProgress) { p.Version = "" },
		func(p *store.MusicProgress) { p.ResourceID = p.Path },
	} {
		req := p
		mutate(&req)
		if _, err := repo.SaveMusicProgress(t.Context(), user, req); !errors.Is(err, store.ErrProgressInvalid) {
			t.Fatal("invalid progress accepted", req, err)
		}
	}
	if got, err := repo.MusicProgress(t.Context(), user); err != nil || got.Revision != 0 {
		t.Fatal("invalid submission wrote state", err)
	}
}

func TestMusicProgressRechecksEpochAndDeletesAtAcceptance(t *testing.T) {
	for _, action := range []string{"account-delete", "admin-user-delete"} {
		t.Run(action, func(t *testing.T) {
			db, user, p := progressFixture(t, true)
			ctx := t.Context()
			accounts := db.Karaoke()
			repo := accounts.(store.MusicProgressRepository)
			if _, err := repo.SaveMusicProgress(ctx, user, p); err != nil {
				t.Fatal(err)
			}
			control := progressUser(t, db, strings.Repeat("2", 32), "other")
			if got, err := repo.MusicProgress(ctx, control); err != nil || got.Revision != 0 {
				t.Fatal("new user inherited progress", err)
			}
			other := p
			other.PositionMS = 1273
			if _, err := repo.SaveMusicProgress(ctx, control, other); err != nil {
				t.Fatal(err)
			}
			rejected := func(stale store.KaraokeUser) {
				t.Helper()
				if _, err := repo.MusicProgress(ctx, stale); !errors.Is(err, store.ErrAccountConflict) {
					t.Fatal("stale identity read progress", err)
				}
				if _, err := repo.SaveMusicProgress(ctx, stale, p); !errors.Is(err, store.ErrAccountConflict) {
					t.Fatal("late callback restored progress", err)
				}
			}
			auth, err := accounts.AuthState(ctx, user.ID)
			if err != nil {
				t.Fatal(err)
			}
			auth.Epoch++
			if err = accounts.UpdateAuth(ctx, user, auth, "", store.KaraokeAudit{Action: "logout-all"}); err != nil {
				t.Fatal(err)
			}
			rejected(user)
			if _, err = accounts.StageUserDeletion(ctx, user.ID, &user, store.KaraokeAudit{Action: "account-delete"}); !errors.Is(err, store.ErrAccountConflict) {
				t.Fatal("accepted stale deletion", err)
			}
			user.SessionEpoch = auth.Epoch
			var expected *store.KaraokeUser
			if action == "account-delete" {
				expected = &user
			}
			if _, err = accounts.StageUserDeletion(ctx, user.ID, expected, store.KaraokeAudit{Action: action, RequestID: strings.Repeat("x", 129)}); err == nil {
				t.Fatal("failed audit committed")
			}
			if got, err := repo.MusicProgress(ctx, user); err != nil || got.PositionMS != p.PositionMS {
				t.Fatal("rejected deletion lost bookmark", err)
			}
			audit := store.KaraokeAudit{Action: action}
			if ok, err := accounts.StageUserDeletion(ctx, user.ID, expected, audit); err != nil || !ok {
				t.Fatal("stage deletion", ok, err)
			}
			rejected(user)
			var n int
			if err = db.Database().QueryRow("SELECT COUNT(*) FROM music_progress WHERE user_id=?", user.ID).Scan(&n); err != nil || n != 0 {
				t.Fatal("private progress survived staging", n, err)
			}
			if done, err := accounts.FinishUserDeletion(ctx, user.ID, audit); err != nil || !done {
				t.Fatal("finish deletion", done, err)
			}
			rejected(user)
			replacement := progressUser(t, db, strings.Repeat("3", 32), user.NameKey)
			if got, err := repo.MusicProgress(ctx, replacement); err != nil || got.Revision != 0 {
				t.Fatal("re-registration inherited progress", err)
			}
			if got, err := repo.MusicProgress(ctx, control); err != nil || got.PositionMS != other.PositionMS {
				t.Fatal("unrelated user changed", err)
			}
		})
	}
}

func BenchmarkMusicProgressMasterWrite(b *testing.B) {
	db, user, p := progressFixture(b, true)
	repo := db.Karaoke().(store.MusicProgressRepository)
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		current, err := repo.SaveMusicProgress(ctx, user, p)
		if err != nil {
			b.Fatal(err)
		}
		p.Generation = current.Generation
		p.Sequence++
		p.PositionMS = (p.PositionMS + 1000) % p.DurationMS
	}
}
