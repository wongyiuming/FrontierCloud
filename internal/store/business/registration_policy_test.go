package business_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func policyUser(t *testing.T, repo store.KaraokeRepository, name string) store.KaraokeUser {
	t.Helper()
	u := store.KaraokeUser{ID: strings.Repeat(name, 32), Username: name, NameKey: name, PasswordHash: "fixture", Quota: store.GiB}
	if err := repo.RegisterUser(t.Context(), u, "192.0.2.1", "20261223", store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	current, err := repo.UserByID(t.Context(), u.ID)
	if err != nil || current == nil {
		t.Fatal("missing user", err)
	}
	return *current
}

func TestRegistrationPolicySerializedWithAccounts(t *testing.T) {
	ctx := t.Context()
	db, _, _ := progressFixture(t, true)
	repo := db.Karaoke()
	if got, err := repo.RegistrationPolicy(ctx); err != nil || got != (store.RegistrationPolicy{Require2FA: true}) {
		t.Fatal("initial policy", got, err)
	}
	first := policyUser(t, repo, "a")
	var wg sync.WaitGroup
	var wins atomic.Int32
	for range 8 {
		wg.Go(func() {
			got, err := repo.SetRegistrationPolicy(ctx, store.RegistrationPolicy{}, store.KaraokeAudit{Detail: map[string]any{"actor": "operator"}})
			if err == nil && got.Revision == 1 && !got.Require2FA {
				wins.Add(1)
			} else if !errors.Is(err, store.ErrAccountConflict) {
				t.Error("policy update", got, err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("competing writes", wins.Load())
	}
	required := store.RegistrationPolicy{Require2FA: true, Revision: 1}
	if _, err := repo.SetRegistrationPolicy(ctx, required, store.KaraokeAudit{RequestID: strings.Repeat("x", 129)}); err == nil {
		t.Fatal("policy saved without an audit")
	}
	second := policyUser(t, repo, "b")
	// The registration and the new policy can commit in either order. Their audit
	// records identify which policy the account must have seen.
	for i := range 8 {
		wg.Go(func() {
			name := fmt.Sprintf("racer%d", i)
			v := store.KaraokeUser{ID: fmt.Sprintf("%032x", i+500), Username: name, NameKey: name, PasswordHash: "fixture", Quota: store.GiB}
			if err := repo.RegisterUser(ctx, v, fmt.Sprintf("192.0.2.%d", i+5), "20261223", store.KaraokeAudit{}); err != nil {
				t.Error(err)
			}
		})
	}
	policy, err := repo.SetRegistrationPolicy(ctx, required, store.KaraokeAudit{})
	wg.Wait()
	if err != nil || policy.Revision != 2 || !policy.Require2FA {
		t.Fatal(policy, err)
	}
	third := policyUser(t, repo, "c")
	var mismatch, saves int
	if err := db.Database().QueryRow(`SELECT COUNT(*) FROM karaoke_audit_log r WHERE r.action='register' AND r.result='success'
		AND EXISTS(SELECT 1 FROM password_accounts p WHERE p.user_id=r.user_id)
		<> (r.id BETWEEN (SELECT MIN(id) FROM karaoke_audit_log WHERE action='admin-registration-policy') AND
		                 (SELECT MAX(id) FROM karaoke_audit_log WHERE action='admin-registration-policy'))`).Scan(&mismatch); err != nil || mismatch != 0 {
		t.Fatal("registration order", mismatch, err)
	}
	if err := db.Database().QueryRow("SELECT COUNT(*) FROM karaoke_audit_log WHERE action='admin-registration-policy' AND result='success' AND user_id IS NULL").Scan(&saves); err != nil || saves != 2 {
		t.Fatal("policy audit", saves, err)
	}
	var path string
	if err := db.Database().QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.OpenExisting(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	repo = reopened.Karaoke()
	if got, err := repo.RegistrationPolicy(ctx); err != nil || got != policy {
		t.Fatal("restart lost policy", got, err)
	}
	for id, want := range map[string]string{first.ID: "unbound", second.ID: "password", third.ID: "unbound"} {
		if v, err := repo.AuthState(ctx, id); err != nil || v.Factor != want || v.SessionProof() != "" {
			t.Fatal("unexpected entitlement after restart", want, v.Factor, err)
		}
	}
	v, err := repo.AuthState(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	v.Factor = "password"
	if err := repo.UpdateAuth(ctx, first, v, "", store.KaraokeAudit{}); !errors.Is(err, store.ErrAccountConflict) {
		t.Fatal("required account downgraded", err)
	}
}

func TestRegistrationPolicyFollowerHasNoAuthority(t *testing.T) {
	ctx := t.Context()
	db := database(t)
	if _, err := db.Nodes().InitializeIdentity(ctx, store.NodeIdentity{ID: strings.Repeat("f", 32), Role: "Follower", Endpoint: "https://node.test", PrivateKey: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Karaoke().RegistrationPolicy(ctx); !errors.Is(err, store.ErrNodeState) {
		t.Fatal("follower read policy", err)
	}
	if _, err := db.Karaoke().SetRegistrationPolicy(ctx, store.RegistrationPolicy{}, store.KaraokeAudit{}); !errors.Is(err, store.ErrNodeState) {
		t.Fatal("follower saved policy", err)
	}
}

func TestPasswordAccountProofAndEnrollment(t *testing.T) {
	ctx := t.Context()
	db, _, track := progressFixture(t, false)
	repo := db.Karaoke()
	music := repo.(store.MusicProgressRepository)
	if _, err := repo.SetRegistrationPolicy(ctx, store.RegistrationPolicy{}, store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	login := func(name string) store.KaraokeUser {
		user := policyUser(t, repo, name)
		v, err := repo.AuthState(ctx, user.ID)
		if err != nil || v.Factor != "password" {
			t.Fatal("password account", err)
		}
		user.SessionEpoch, user.SessionProof = v.Epoch, "password"
		if _, err = music.SaveMusicProgress(ctx, user, track); !errors.Is(err, store.ErrAccountConflict) {
			t.Fatal("progress before login", err)
		}
		v.LastLogin = 100
		if err = repo.UpdateAuth(ctx, user, v, "", store.KaraokeAudit{Action: "login", Result: "success"}); err != nil {
			t.Fatal(err)
		}
		if _, err = music.SaveMusicProgress(ctx, user, track); err != nil {
			t.Fatal(err)
		}
		return user
	}
	user := login("b")
	reject := func(stale store.KaraokeUser) {
		t.Helper()
		if _, err := music.MusicProgress(ctx, stale); !errors.Is(err, store.ErrAccountConflict) {
			t.Fatal("wrong proof read progress", err)
		}
		if _, err := music.SaveMusicProgress(ctx, stale, track); !errors.Is(err, store.ErrAccountConflict) {
			t.Fatal("wrong proof wrote progress", err)
		}
		if _, err := repo.StageUserDeletion(ctx, user.ID, &stale, store.KaraokeAudit{Action: "account-delete"}); !errors.Is(err, store.ErrAccountConflict) {
			t.Fatal("wrong proof deleted account", err)
		}
	}
	wrong := user
	wrong.SessionProof = "totp"
	reject(wrong)
	v, err := repo.AuthState(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	v.Factor, v.Seed = "bound", "fixture"
	if err = repo.UpdateAuth(ctx, user, v, "", store.KaraokeAudit{}); !errors.Is(err, store.ErrAccountConflict) {
		t.Fatal("enrollment did not invalidate old sessions", err)
	}
	v.Epoch++
	if err = repo.UpdateAuth(ctx, user, v, "", store.KaraokeAudit{RequestID: strings.Repeat("x", 129)}); err == nil {
		t.Fatal("enrollment without audit")
	}
	if got, err := music.MusicProgress(ctx, user); err != nil || got.PositionMS != track.PositionMS {
		t.Fatal("failed enrollment lost grant", err)
	}
	if err = repo.UpdateAuth(ctx, user, v, "", store.KaraokeAudit{Action: "enrollment"}); err != nil {
		t.Fatal(err)
	}
	reject(user)
	user.SessionEpoch = v.Epoch
	reject(user)
	user.SessionProof = "totp"
	if got, err := music.MusicProgress(ctx, user); err != nil || got.PositionMS != track.PositionMS {
		t.Fatal("enrollment lost progress", err)
	}
	other := login("c")
	audit := store.KaraokeAudit{Action: "account-delete"}
	if ok, err := repo.StageUserDeletion(ctx, other.ID, &other, audit); err != nil || !ok {
		t.Fatal("self deletion", err)
	}
	if ok, err := repo.FinishUserDeletion(ctx, other.ID, audit); err != nil || !ok {
		t.Fatal("cleanup", err)
	}
	var count int
	if err := db.Database().QueryRow("SELECT COUNT(*) FROM password_accounts").Scan(&count); err != nil || count != 0 {
		t.Fatal("orphaned eligibility", count, err)
	}
}

func TestPasswordAccountRejectsInconsistentFactorState(t *testing.T) {
	ctx := t.Context()
	db, bound, _ := progressFixture(t, true)
	repo := db.Karaoke()
	if _, err := db.Database().Exec("INSERT INTO password_accounts(user_id) VALUES(?)", bound.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AuthState(ctx, bound.ID); err == nil {
		t.Fatal("bound account with password eligibility")
	}
	if _, err := repo.SetRegistrationPolicy(ctx, store.RegistrationPolicy{}, store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	for i, clause := range []string{"seed='residue'", "last_step=1", "grant_digest='residue'"} {
		user := policyUser(t, repo, fmt.Sprint(i+3))
		if _, err := db.Database().Exec("UPDATE public_auth SET "+clause+" WHERE user_id=?", user.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.AuthState(ctx, user.ID); err == nil {
			t.Fatal("inconsistent state", clause)
		}
	}
}
