package karaoke

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func authenticatorCode(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, now)
	if err != nil {
		t.Fatal("generate test proof")
	}
	return code
}

func TestAuthenticatorStepWindowAndSingleUseCodes(t *testing.T) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Fixture", AccountName: "test", Secret: []byte("test-only-test-only!")})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	for _, delta := range []int64{-3, -1, 0, 1, 3} {
		at := now.Add(time.Duration(delta) * 30 * time.Second)
		code := authenticatorCode(t, key.Secret(), at)
		counter, ok := acceptedStep(key.Secret(), code, now, 0)
		if ok != (delta >= -1 && delta <= 1) || ok && counter != at.Unix()/30 {
			t.Fatal("incorrect acceptance window", delta)
		}
		if _, ok := acceptedStep(key.Secret(), code, now, now.Unix()/30+1); ok {
			t.Fatal("reused step")
		}
	}
	var state store.AuthState
	codes, err := generateCodes("x", &state)
	if err != nil || len(codes) != 8 {
		t.Fatal("recovery codes")
	}
	for _, code := range codes {
		if strings.Contains(state.Codes, code) || consumeCode("y", &state, code) || !consumeCode("x", &state, code) || consumeCode("x", &state, code) {
			t.Fatal("recovery code scope or reuse")
		}
	}
}

type authFixture struct {
	*Service
	t        *testing.T
	db       *sqlite.Store
	cache    *RedisCache
	info     RequestInfo
	user     store.KaraokeUser
	password string
	dbPath   string
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("disposable Redis not configured")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal("parse disposable Redis URL")
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { client.Close() })
	cache := NewRedisCache(client)
	cache.ratePrefix = "karaoke:test:" + rand.Text() + ":"
	dbPath := filepath.Join(t.TempDir(), "account.db")
	db, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := t.Context()
	if err = db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Nodes().InitializeIdentity(ctx, store.NodeIdentity{ID: strings.Repeat("b", 32), Role: "Standalone", PrivateKey: "synthetic", CreatedAt: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Nodes().PromoteIdentity(ctx, store.NodePromotion{Role: "Master", Endpoint: "https://master.test", Allocation: 5 * store.GiB, PhysicalFree: 10 * store.GiB}, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	s := New(db.Karaoke(), db.Nodes(), cache)
	s.ConfigureFactors(t.TempDir())
	info := RequestInfo{IP: "192.0.2.57", RequestID: "test-auth", Reason: "verified ownership", OwnershipVerified: true}
	password := "Ab7!" + rand.Text()
	encoded, err := HashPassword(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	id := hash(rand.Text())[:32]
	username := "test" + id[:14]
	user := store.KaraokeUser{ID: id, Username: username, NameKey: username, PasswordHash: encoded, Status: "active", Quota: DefaultQuota}
	if err = s.repo.RegisterUser(ctx, user, info.IP, registrationDay(), store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	return &authFixture{Service: s, t: t, db: db, cache: cache, info: info, user: user, password: password, dbPath: dbPath}
}
func (a *authFixture) start() *Flow {
	a.t.Helper()
	f, _, err := a.StartFlow(a.t.Context(), a.info.IP)
	if err != nil {
		a.t.Fatal(err)
	}
	return f
}
func (a *authFixture) login() *Flow {
	a.t.Helper()
	f := a.start()
	if session, err := a.Login(a.t.Context(), f, a.user.Username, a.password, "", "", a.info); err != nil || session != (Session{}) {
		a.t.Fatal("expected a challenge without a session", err)
	}
	return f
}
func (a *authFixture) captcha(f *Flow, purpose string) (string, string) {
	a.t.Helper()
	ctx := a.t.Context()
	id, err := a.Captcha(ctx, f, purpose, a.info.IP)
	if err != nil {
		a.t.Fatal(err)
	}
	answer, err := a.cache.CaptchaImage(ctx, f.key, id)
	if err != nil || len(answer) != 6 {
		a.t.Fatal("challenge creation")
	}
	return id, answer
}
func (a *authFixture) recover(f *Flow, mode, code, recovery string) error {
	id, answer := a.captcha(f, "recover")
	return a.Recover(a.t.Context(), f, mode, a.user.Username, a.password, code, recovery, id, answer, a.info)
}
func (a *authFixture) enroll(f *Flow) (string, Verified) {
	a.t.Helper()
	ctx := a.t.Context()
	secret, qr, err := a.Enrollment(ctx, f)
	if err != nil || !strings.HasPrefix(qr, "data:image/png;base64,") || len(secret) != 32 {
		a.t.Fatal("missing enrollment", err)
	}
	v, err := a.Verify(ctx, f, authenticatorCode(a.t, secret, time.Now()), a.info)
	if err != nil || len(v.Codes) != 8 || v.Relogin != (f.Step == "rebind") || (v.Session.Token == "") != v.Relogin {
		a.t.Fatal("incorrect enrollment transition", err)
	}
	return secret, v
}
func (a *authFixture) active(token string, want bool) {
	a.t.Helper()
	got, err := a.ActiveSessionDigest(a.t.Context(), hash(token))
	if err != nil || got != want {
		a.t.Fatal("session validity", got, err)
	}
}

func TestPublicFlowRevocationBetweenDeletionProofAndStage(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	bind := a.login()
	seed, _, err := a.Enrollment(ctx, bind)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := a.Verify(ctx, bind, authenticatorCode(t, seed, time.Now().Add(-30*time.Second)), a.info)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := a.CurrentUser(ctx, initial.Session.Token, initial.Session.CSRF, initial.Session.CSRF, true, false)
	if err != nil || owner == nil {
		t.Fatal("missing authenticated owner", err)
	}
	if _, err := a.Sensitive(ctx, *owner, "account-delete", a.password, authenticatorCode(t, seed, time.Now()), "", "", nil, a.info); err != nil {
		t.Fatal("deletion proof", err)
	}
	// Another device revokes the proof and signs back in before staging.
	if err := a.LogoutAll(ctx, *owner, a.info); err != nil {
		t.Fatal(err)
	}
	latest, err := a.Verify(ctx, a.login(), authenticatorCode(t, seed, time.Now().Add(30*time.Second)), a.info)
	if err != nil {
		t.Fatal("second login", err)
	}
	var conflict *Error
	if _, _, err := a.DeleteUser(ctx, owner.ID, a.info, "", owner); !errors.As(err, &conflict) || conflict.Status != 409 {
		t.Fatal("stale deletion accepted", err)
	}
	a.active(initial.Session.Token, false)
	a.active(latest.Session.Token, true)
}

func TestPublicFlowConcurrentBindingVerificationAndRevocation(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	first, second := a.login(), a.login()
	state, err := a.repo.AuthState(ctx, a.user.ID)
	if err != nil || state.LastLogin != 0 || state.Factor != "unbound" {
		t.Fatal("password promoted to full authentication")
	}
	// Two independent browsers confirm competing first enrollments. Only one
	// can commit and the other must go back through password verification.
	var secrets [2]string
	var proof [2]string
	var results [2]Verified
	var errs [2]error
	var wg sync.WaitGroup
	flows := [2]*Flow{first, second}
	for i, f := range flows {
		secrets[i], _, err = a.Enrollment(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		proof[i] = authenticatorCode(t, secrets[i], time.Now())
	}
	verify := func() int {
		for i, f := range flows {
			wg.Go(func() { results[i], errs[i] = a.Verify(ctx, f, proof[i], a.info) })
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatal("expected a single winner", errs)
		}
		if errs[0] == nil {
			return 0
		}
		return 1
	}
	win := verify()
	token := results[win].Session.Token
	a.active(token, true)
	sessionKey := SessionPrefix + hash(token)
	if err = a.cache.client.Expire(ctx, sessionKey, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	a.active(token, true)
	if ttl, err := a.cache.client.TTL(ctx, sessionKey).Result(); err != nil || ttl > time.Minute {
		t.Fatal("session renewed on use")
	}
	if _, err := a.CurrentUser(ctx, token, "wrong", "wrong", true, false); err == nil {
		t.Fatal("CSRF bypass")
	}
	secret := secrets[win]
	flows = [2]*Flow{a.login(), a.login()}
	for _, f := range flows {
		if f.Step != "verify" {
			t.Fatal("incorrect stage for existing factor")
		}
		if seed, qr, err := a.Enrollment(ctx, f); err != nil || seed != "" || qr != "" {
			t.Fatal("bound secret redisclosed")
		}
	}
	code := authenticatorCode(t, secret, time.Now().Add(30*time.Second))
	proof = [2]string{code, code}
	i := verify()
	other := results[i].Session.Token
	a.active(other, true)
	if err := a.Logout(ctx, a.user, token, a.info); err != nil {
		t.Fatal(err)
	}
	a.active(token, false)
	a.active(other, true)
	pending := a.login()
	if err := a.LogoutAll(ctx, a.user, a.info); err != nil {
		t.Fatal(err)
	}
	a.active(other, false)
	if _, err := a.Verify(ctx, pending, code, a.info); !IsExpired(err) {
		t.Fatal("challenge survived revocation", err)
	}
}

func TestPublicRecoveryRequiresTwoProofsRotatesAndNeverSignsIn(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	old, bound := a.enroll(a.login())
	state, err := a.repo.AuthState(ctx, a.user.ID)
	if err != nil || strings.Contains(state.Seed, old) || strings.Contains(state.Codes, bound.Codes[0]) {
		t.Fatal("factor protection")
	}
	if _, err := a.openFactor(ctx, "other-user", state.Seed); err == nil {
		t.Fatal("factor moved to other account")
	}
	pending := a.login()
	f := a.start()
	if err = a.recover(f, "lost", "", bound.Codes[0]); err != nil || f.Step != "rebind" {
		t.Fatal("lost device recovery", err)
	}
	a.active(bound.Session.Token, false)
	if _, _, err = a.Enrollment(ctx, pending); !IsExpired(err) {
		t.Fatal("old challenge survived recovery")
	}
	if err = a.recover(a.start(), "lost", "", bound.Codes[0]); err == nil {
		t.Fatal("recovery code reused")
	}
	next, replaced := a.enroll(f)
	if old == next || !replaced.Relogin || replaced.Session.Token != "" {
		t.Fatal("recovery authenticated user")
	}
	if err = a.recover(a.start(), "lost", "", bound.Codes[1]); err == nil {
		t.Fatal("obsolete recovery code accepted")
	}
	reset := a.start()
	code := authenticatorCode(t, next, time.Now().Add(30*time.Second))
	if err = a.recover(reset, "forgot", code, replaced.Codes[0]); err != nil || reset.Step != "reset" {
		t.Fatal("password recovery", err)
	}
	if _, err = a.Verify(ctx, reset, code, a.info); err == nil {
		t.Fatal("reset challenge exchanged for session")
	}
	password := "Ag1!" + rand.Text()
	if err = a.Reset(ctx, reset, password, password, a.info); err != nil {
		t.Fatal(err)
	}
	if err = a.Reset(ctx, reset, password, password, a.info); err == nil {
		t.Fatal("reset challenge reused")
	}
	if _, err = a.Login(ctx, a.start(), a.user.Username, a.password, "", "", a.info); err == nil {
		t.Fatal("old password accepted")
	}
	a.password = password
	if a.login().Step != "verify" {
		t.Fatal("reset allowed bypassing second factor")
	}
}

func TestPublicAssistedRecoveryBanLockAndLostKey(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	_, bound := a.enroll(a.login())
	f := a.login()
	for range MaxAttempts {
		if _, err := a.Verify(ctx, f, "invalid", a.info); err == nil {
			t.Fatal("invalid proof passed")
		}
	}
	var rejection *Error
	if _, err := a.Login(ctx, a.start(), a.user.Username, a.password, "", "", a.info); !errors.As(err, &rejection) || rejection.Status != 429 || rejection.RetryAfter <= 0 {
		t.Fatal("reopening bypassed cooldown", err)
	}
	if err := a.MutateUser(ctx, a.user.ID, "ban", 0, a.info, "fixture-operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ManageSecurity(ctx, a.user.ID, "unlock", a.info, "fixture-operator"); err != nil {
		t.Fatal(err)
	}
	user, err := a.repo.UserByID(ctx, a.user.ID)
	if err != nil || user.Status != "banned" {
		t.Fatal("unlock cleared ban")
	}
	if err := a.MutateUser(ctx, a.user.ID, "unban", 0, a.info, "fixture-operator"); err != nil {
		t.Fatal(err)
	}
	a.active(bound.Session.Token, false)
	grant, err := a.ManageSecurity(ctx, a.user.ID, "rebind", a.info, "fixture-operator")
	if err != nil || grant == "" {
		t.Fatal("grant generation", err)
	}
	events, err := a.AccountEvents(ctx, a.user.ID)
	if err != nil || len(events) == 0 || events[0].Actor == "" || events[0].Reason != a.info.Reason || events[0].RequestID != a.info.RequestID {
		t.Fatal("audit metadata", err)
	}
	raw, _ := json.Marshal(events)
	for _, sensitive := range []string{grant, a.password, "fixture-operator", bound.Session.Token, bound.Codes[0], a.user.PasswordHash} {
		if strings.Contains(string(raw), sensitive) {
			t.Fatal("audit secret exposed")
		}
	}
	g := a.start()
	if err = a.recover(g, "assisted", "", grant); err != nil {
		t.Fatal(err)
	}
	if err = a.recover(a.start(), "assisted", "", grant); err == nil {
		t.Fatal("grant reused")
	}
	_, replaced := a.enroll(g)
	if err = os.Remove(filepath.Join(a.secrets, "auth.key")); err != nil {
		t.Fatal(err)
	}
	if _, err = a.newFactor(ctx, a.user); err == nil {
		t.Fatal("recreated missing key for bound users")
	}
	if err = a.recover(a.start(), "lost", "", replaced.Codes[0]); err == nil {
		t.Fatal("recovery silently bypassed key loss")
	}
}

func TestPublicHumanChallengeScopeRefreshAndSingleConsumption(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	f, other := a.start(), a.start()
	id, answer := a.captcha(f, "login")
	if ok, err := a.consumeCaptcha(ctx, other, "login", id, answer); err != nil || ok {
		t.Fatal("cross-browser challenge", err)
	}
	if ok, err := a.consumeCaptcha(ctx, f, "register", id, answer); err != nil || ok {
		t.Fatal("cross-purpose challenge", err)
	}
	if ok, err := a.consumeCaptcha(ctx, f, "login", id, answer); err != nil || ok {
		t.Fatal("reused challenge", err)
	}
	id, answer = a.captcha(f, "register")
	next, proof := a.captcha(f, "register")
	if ok, err := a.consumeCaptcha(ctx, f, "register", id, answer); err != nil || ok {
		t.Fatal("stale challenge", err)
	}
	if _, _, err := a.CaptchaImage(ctx, f, id, a.info.IP, false); err == nil {
		t.Fatal("stale image")
	}
	results := make(chan bool, 2)
	for range 2 {
		go func() {
			ok, err := a.consumeCaptcha(ctx, f, "register", next, proof)
			if err != nil {
				t.Error(err)
			}
			results <- ok
		}()
	}
	if <-results == <-results {
		t.Fatal("expected exactly one consumption")
	}
}

func TestPublicIndependentAccountsAtOneAddress(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	register := func(name string) error {
		f := a.start()
		id, answer := a.captcha(f, "register")
		return a.Register(ctx, f, name, a.password, a.password, id, answer, a.info)
	}
	// Each request represents a different pre-session at one gateway.
	for _, name := range []string{"second_account", "third_account"} {
		if err := register(name); err != nil {
			t.Fatal("valid registration below the daily quota", err)
		}
	}
	var limit *Error
	if err := register("fourth_account"); !errors.As(err, &limit) || limit.Status != 429 {
		t.Fatal("daily registration quota not enforced", err)
	}
	if user, err := a.repo.UserByName(ctx, "fourth_account"); err != nil || user != nil {
		t.Fatal("rejected registration created an account", err)
	}
	// Registration exhaustion must not affect other accounts signing in.
	second := a.start()
	if _, err := a.Login(ctx, second, "second_account", a.password, "", "", a.info); err != nil {
		t.Fatal("existing account locked by the gateway quota", err)
	}
	_, session := a.enroll(second)
	a.active(session.Session.Token, true)
	_, first := a.enroll(a.login())
	a.active(first.Session.Token, true)
	a.active(session.Session.Token, true)
}

func TestPublicSyntheticBackupAndSerialization(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	seed, bound := a.enroll(a.login())
	user, err := a.CurrentUser(ctx, bound.Session.Token, "", "", false, false)
	if err != nil || user == nil {
		t.Fatal("missing current user", err)
	}
	body, err := json.Marshal(user)
	if err != nil || bytes.Contains(body, []byte(a.user.PasswordHash)) || bytes.Contains(body, []byte("SessionEpoch")) || bytes.Contains(body, []byte("SessionProof")) {
		t.Fatal("private account fields in user representation", err)
	}
	file := filepath.Join(t.TempDir(), "copy.db")
	if _, err := a.db.Database().ExecContext(ctx, "VACUUM INTO ?", file); err != nil {
		t.Fatal("create test snapshot", err)
	}
	backup, err := os.ReadFile(file)
	if err != nil || !bytes.Contains(backup, []byte(a.user.PasswordHash)) {
		t.Fatal("snapshot did not contain the expected verifier", err)
	}
	state, err := a.repo.AuthState(ctx, a.user.ID)
	if err != nil || state.Seed == "" || !bytes.Contains(backup, []byte(state.Seed)) {
		t.Fatal("snapshot did not contain the sealed binding", err)
	}
	proofs := []string{a.password, seed, bound.Session.Token, bound.Session.CSRF}
	for _, value := range append(proofs, bound.Codes...) {
		if value == "" || bytes.Contains(backup, []byte(value)) || bytes.Contains(body, []byte(value)) {
			t.Fatal("unexpected plaintext credential in a synthetic snapshot or account response")
		}
	}
}

func TestPasswordSessionProofAndRevocation(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	if _, err := a.repo.SetRegistrationPolicy(ctx, store.RegistrationPolicy{Require2FA: false}, store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	user := a.user
	user.ID = hash(rand.Text())[:32]
	user.Username, user.NameKey = "pw"+user.ID[:14], "pw"+user.ID[:14]
	if err := a.repo.RegisterUser(ctx, user, a.info.IP, registrationDay(), store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	f := a.start()
	login := func() (Session, error) {
		return a.Login(ctx, f, user.Username, a.password, "", "", a.info)
	}
	session, err := login()
	if err != nil || session.Token == "" || session.CSRF == "" {
		t.Fatal("password login did not create a session", err)
	}
	if next, err := login(); err == nil || next != (Session{}) {
		t.Fatal("consumed login flow reused")
	}
	current, err := a.CurrentUser(ctx, session.Token, session.CSRF, session.CSRF, true, false)
	if err != nil || current == nil || current.ID != user.ID || current.SessionProof != "password" {
		t.Fatal("wrong password session identity", err)
	}
	if _, err := a.CurrentUser(ctx, session.Token, session.CSRF, "", true, false); err == nil {
		t.Fatal("missing CSRF accepted")
	}
	key := SessionPrefix + hash(session.Token)
	fp := CredentialFingerprint(user.PasswordHash, current.SessionEpoch)
	check := func(proof string, want bool) {
		t.Helper()
		valid, err := a.cache.UseSession(ctx, key, user.ID, session.CSRF, fp, proof, false)
		if err != nil || valid != want {
			t.Fatal("incorrect cached session validity", err)
		}
	}
	if u, err := a.RenewSession(ctx, session, session.CSRF); err != nil || u.ID != user.ID || u.SessionProof != "password" {
		t.Fatal("password session failed to renew", err)
	}
	check("password", true)
	check("totp", false)
	for _, proof := range []string{"totp", "invalid", "", "password"} {
		if err := a.cache.client.HSet(ctx, key, "mfa", proof).Err(); err != nil {
			t.Fatal(err)
		}
		a.active(session.Token, proof == "password")
		check("password", proof == "password")
		if proof == "invalid" || proof == "" {
			check(proof, false)
		}
	}
	if err := a.cache.RevokeUser(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	check("password", false)
	a.active(session.Token, false)
	if _, err := a.RenewSession(ctx, session, session.CSRF); err == nil {
		t.Fatal("revoked generation renewed")
	}
}

func TestPublicIdleSession(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	_, login := a.enroll(a.login())
	s := login.Session
	key := SessionPrefix + hash(s.Token)
	client := a.cache.client
	const lifetime = 90 * 24 * time.Hour
	assertDeadline := func(minimum, maximum time.Duration) {
		t.Helper()
		ttl, err := client.PTTL(ctx, key).Result()
		if err != nil || ttl < minimum || ttl > maximum {
			t.Fatal("unexpected idle deadline", ttl, err)
		}
	}
	assertDeadline(lifetime-10*time.Second, lifetime)
	// Age an existing credential without changing either system clock.
	for _, remaining := range []time.Duration{7 * 24 * time.Hour, time.Minute} {
		if ok, err := client.Expire(ctx, key, remaining).Result(); err != nil || !ok {
			t.Fatal("could not shorten fixture lifetime", err)
		}
		a.active(s.Token, true)
		if _, err := a.RenewSession(ctx, s, "wrong"); err == nil {
			t.Fatal("renewal without write proof")
		}
		assertDeadline(remaining-10*time.Second, remaining)
		if user, err := a.RenewSession(ctx, s, s.CSRF); err != nil || user.ID != a.user.ID || user.SessionProof != "totp" {
			t.Fatal("valid session failed to renew", err)
		}
		assertDeadline(lifetime-10*time.Second, lifetime)
	}
	if err := client.Expire(ctx, key, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RenewSession(ctx, s, s.CSRF); err == nil || client.Exists(ctx, key).Val() != 0 {
		t.Fatal("expired session recreated")
	}
}

func TestPublicExpiryMissingProofAndCacheOutage(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	_, bound := a.enroll(a.login())
	token := bound.Session.Token
	key := SessionPrefix + hash(token)
	if err := a.cache.client.HSet(ctx, key, "mfa", "password").Err(); err != nil {
		t.Fatal(err)
	}
	a.active(token, false)
	if err := a.cache.client.HDel(ctx, key, "mfa").Err(); err != nil {
		t.Fatal(err)
	}
	a.active(token, false)
	if err := a.cache.client.HSet(ctx, key, "mfa", "totp").Err(); err != nil {
		t.Fatal(err)
	}
	a.active(token, true)
	if err := a.cache.client.Expire(ctx, key, 0).Err(); err != nil {
		t.Fatal(err)
	}
	a.active(token, false)
	flow, raw, err := a.StartFlow(ctx, a.info.IP)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Login(ctx, flow, a.user.Username, a.password, "", "", a.info); err != nil {
		t.Fatal(err)
	}
	if err = a.cache.client.Expire(ctx, flow.key, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if got, err := a.ReadFlow(ctx, raw); err != nil || got != nil {
		t.Fatal("expired challenge retained", err)
	}
	if _, err := a.db.Database().Exec("UPDATE public_auth SET seed='',factor='unbound' WHERE user_id=?", a.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Login(ctx, a.start(), a.user.Username, a.password, "", "", a.info); err == nil {
		t.Fatal("degraded to first enrollment")
	}
	a.cache.client.Close()
	if user, err := a.CurrentUser(ctx, token, "", "", false, true); user != nil || err == nil || IsExpired(err) {
		t.Fatal("cache outage treated as logout")
	}
	if _, _, err := a.StartFlow(ctx, a.info.IP); err == nil {
		t.Fatal("flow issued without Redis")
	}
}

// Pause only between proof verification and the real database transaction.
// This exercises conflicting writes without sleeps or a mocked verifier.
type authWriteGate struct {
	store.KaraokeRepository
	entered chan struct{}
	release chan struct{}
}

func gateAuthWrites(a *authFixture) (wait, resume func()) {
	g := &authWriteGate{a.repo, make(chan struct{}, 2), make(chan struct{})}
	a.repo = g
	resume = sync.OnceFunc(func() { close(g.release) })
	a.t.Cleanup(resume)
	wait = func() {
		a.t.Helper()
		select {
		case <-g.entered:
		case <-time.After(10 * time.Second):
			a.t.Fatal("account request did not reach its write")
		}
	}
	return
}

func (g *authWriteGate) beforeCommit(ctx context.Context) error {
	g.entered <- struct{}{}
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *authWriteGate) RegisterUser(ctx context.Context, u store.KaraokeUser, ip, day string, event store.KaraokeAudit) error {
	if err := g.beforeCommit(ctx); err != nil {
		return err
	}
	return g.KaraokeRepository.RegisterUser(ctx, u, ip, day, event)
}

func (g *authWriteGate) UpdateAuth(ctx context.Context, u store.KaraokeUser, v store.AuthState, password string, event store.KaraokeAudit) error {
	if event.Action == "login" && event.Result == "success" {
		if err := g.beforeCommit(ctx); err != nil {
			return err
		}
	}
	return g.KaraokeRepository.UpdateAuth(ctx, u, v, password, event)
}

func TestPublicFlowConcurrentNormalizedRegistration(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	wait, resume := gateAuthWrites(a)
	defer resume()
	a.info.IP = "192.0.2.58"
	suffix := a.user.ID[:10]
	key := "account_" + suffix
	done := make(chan error, 2)
	for _, name := range []string{key, "ＡＣＣＯＵＮＴ＿" + suffix} {
		flow := a.start()
		id, answer := a.captcha(flow, "register")
		go func() {
			done <- a.Register(ctx, flow, name, a.password, a.password, id, answer, a.info)
		}()
		// The scrypt budget permits one derivation at a time. Both requests
		// must finish that step before competing for the same username.
		wait()
	}
	resume()
	var success int
	for range 2 {
		err := <-done
		var denied *Error
		if err == nil {
			success++
		} else if !errors.As(err, &denied) || denied.Status != 400 {
			t.Fatal("expected a registration conflict", err)
		}
	}
	var accounts, quota, initial int64
	err := a.db.Database().QueryRowContext(ctx,
		"SELECT COUNT(*),COALESCE(SUM(quota_bytes),0),COUNT(public_auth.user_id) FROM karaoke_users LEFT JOIN public_auth USING(user_id) WHERE username_key=? AND factor='unbound' AND last_login=0", key).Scan(&accounts, &quota, &initial)
	if err != nil || success != 1 || accounts != 1 || quota != DefaultQuota || initial != 1 {
		t.Fatal("duplicate account, quota or factor", err)
	}
	var allowed, denied int
	err = a.db.Database().QueryRowContext(ctx, "SELECT SUM(success_count),SUM(failure_count) FROM karaoke_registration_daily WHERE client_ip=?", a.info.IP).Scan(&allowed, &denied)
	if err != nil || allowed != 1 || denied != 1 {
		t.Fatal("registration totals", allowed, denied, err)
	}
}

func TestPublicFlowResetRacesOldPassword(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	secret, bound := a.enroll(a.login())
	pending := a.login()
	reset := a.start()
	wait, resume := gateAuthWrites(a)
	defer resume()
	proof := authenticatorCode(t, secret, time.Now().Add(30*time.Second))
	type outcome struct {
		v   Verified
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		v, err := a.Verify(ctx, pending, proof, a.info)
		done <- outcome{v, err}
	}()
	wait()
	// The old login has passed both factors, but its SQL write has not
	// committed. Let a competing reset consume the same unused step first.
	if err := a.recover(reset, "forgot", proof, bound.Codes[0]); err != nil {
		t.Fatal(err)
	}
	a.active(bound.Session.Token, false)
	during := a.login()
	if during.Step != "verify" {
		t.Fatal("password-only login during reset")
	}
	password := "New9!" + rand.Text()
	if err := a.Reset(ctx, reset, password, password, a.info); err != nil {
		t.Fatal(err)
	}
	resume()
	losing := <-done
	if losing.err == nil || losing.v.Session.Token != "" {
		t.Fatal("old credential login committed after reset")
	}
	if v, err := a.Verify(ctx, during, proof, a.info); !IsExpired(err) || v.Session.Token != "" {
		t.Fatal("mid-reset challenge survived", err)
	}
	var logins int
	err := a.db.Database().QueryRowContext(ctx, "SELECT COUNT(*) FROM karaoke_audit_log WHERE user_id=? AND action='login' AND result='success'", a.user.ID).Scan(&logins)
	if err != nil || logins != 1 {
		t.Fatal("failed login recorded as successful", logins, err)
	}
	if _, err = a.Login(ctx, a.start(), a.user.Username, a.password, "", "", a.info); err == nil {
		t.Fatal("old password remained valid")
	}
	a.password = password
	if a.login().Step != "verify" {
		t.Fatal("reset disabled second factor")
	}
}

func TestPublicFlowRestartAndMismatchedKey(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	secret, bound := a.enroll(a.login())
	directory := a.secrets
	path := filepath.Join(directory, "auth.key")
	original, err := os.ReadFile(path)
	if err != nil || len(original) != 32 {
		t.Fatal("key unavailable", err)
	}
	if err = a.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.OpenExisting(ctx, a.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.VerifyPreparedRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	a.db = db
	a.Service = New(db.Karaoke(), db.Nodes(), a.cache)
	a.ConfigureFactors(directory)
	reloaded, err := a.repo.AuthState(ctx, a.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if recovered, err := a.openFactor(ctx, a.user.ID, reloaded.Seed); err != nil || recovered != secret {
		t.Fatal("stored binding did not reopen", err)
	}
	a.active(bound.Session.Token, true)
	challenge := a.login()
	if challenge.Step != "verify" {
		t.Fatal("restart lost existing binding")
	}
	proof := authenticatorCode(t, secret, time.Now().Add(30*time.Second))
	replacement := make([]byte, 32)
	if _, err = rand.Read(replacement); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	var failure *Error
	if v, err := a.Verify(ctx, challenge, proof, a.info); !errors.As(err, &failure) || failure.Status != 503 || v.Session.Token != "" {
		t.Fatal("mismatched key accepted")
	}
	state, err := a.repo.AuthState(ctx, a.user.ID)
	if err != nil || state.Factor != "bound" {
		t.Fatal("mismatched key dropped the binding", err)
	}
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	v, err := a.Verify(ctx, challenge, proof, a.info)
	if err != nil || v.Session.Token == "" || len(v.Codes) != 0 {
		t.Fatal("restored key did not recover login", err)
	}
	a.active(v.Session.Token, true)
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, original) {
		t.Fatal("key changed on verification")
	}
}
