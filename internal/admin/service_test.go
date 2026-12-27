package admin

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type memoryCache struct {
	mu        sync.Mutex
	fail      bool
	attempts  map[string]int64
	sessions  map[string]map[string]string
	temporary map[string]string
	refreshes int
	lock      string
}

func newCache() *memoryCache {
	return &memoryCache{attempts: map[string]int64{}, sessions: map[string]map[string]string{}, temporary: map[string]string{}}
}
func (c *memoryCache) ReserveAttempt(_ context.Context, key string, _ int) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return 0, errors.New("offline")
	}
	c.attempts[key]++
	return c.attempts[key], nil
}
func (c *memoryCache) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, key)
	delete(c.attempts, key)
	delete(c.temporary, key)
	return nil
}
func (c *memoryCache) TakeTemporary(_ context.Context, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value := c.temporary[key]
	delete(c.temporary, key)
	return value, nil
}
func (c *memoryCache) PutTemporary(_ context.Context, sessionKey, ownerHash, key, value string, _ int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v := c.sessions[sessionKey]; v["credential_kind"] != "persistent" || v["key_hash"] != ownerHash {
		return false, errIssuerEnded
	}
	if _, exists := c.temporary[key]; exists {
		return false, nil
	}
	c.temporary[key] = value
	return true, nil
}
func (c *memoryCache) SaveSession(_ context.Context, key string, values map[string]string, _ int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions[key] = values
	return nil
}
func (c *memoryCache) Session(_ context.Context, key string) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return nil, errors.New("offline")
	}
	values := map[string]string{}
	for k, v := range c.sessions[key] {
		values[k] = v
	}
	return values, nil
}
func (c *memoryCache) Refresh(_ context.Context, key string, _ int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshes++
	return c.sessions[key] != nil, nil
}
func (c *memoryCache) RotationLock(_ context.Context, token string, _ int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lock != "" {
		return false, nil
	}
	c.lock = token
	return true, nil
}
func (c *memoryCache) RotationUnlock(_ context.Context, token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lock == token {
		c.lock = ""
	}
	return nil
}
func (c *memoryCache) ReplaceSessions(_ context.Context, current, oldHash, keyHash string, _ int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.sessions {
		if key != current {
			delete(c.sessions, key)
		}
	}
	clear(c.temporary)
	if v := c.sessions[current]; v["credential_kind"] == "persistent" && v["key_hash"] == oldHash {
		v["key_hash"] = keyHash
	}
	return nil
}

type auditRecorder struct {
	mu      sync.Mutex
	entries []store.AdminAudit
}

func (a *auditRecorder) AppendAudit(_ context.Context, e store.AdminAudit) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return nil
}
func fixture(t *testing.T, cache Cache) (*Service, *auditRecorder, string) {
	t.Helper()
	dir := t.TempDir()
	key := "test-persistent-key-long-enough"
	if err := os.WriteFile(filepath.Join(dir, "admin_key"), []byte(key), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(func(key string) string {
		if key == "SECRETS_DIR" {
			return dir
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	repo := &auditRecorder{}
	service, err := New(cfg, cache, repo)
	if err != nil {
		t.Fatal(err)
	}
	return service, repo, key
}
func expectStatus(t *testing.T, err error, status int) {
	t.Helper()
	var rejected *Error
	if !errors.As(err, &rejected) || rejected.Status != status {
		t.Fatalf("want status %d: %v", status, err)
	}
}

func TestAdminSessionCSRFPassiveAndFileRevocation(t *testing.T) {
	cache := newCache()
	s, _, key := fixture(t, cache)
	ctx := context.Background()
	info := RequestInfo{IP: "192.0.2.1"}
	session, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Cookie) != 43 || len(session.CSRF) != 43 || session.Kind != "persistent" {
		t.Fatalf("session: %+v", session)
	}
	_, err = s.Authenticate(ctx, session.Cookie, "", "", "POST", "")
	expectStatus(t, err, 403)
	_, err = s.Authenticate(ctx, session.Cookie, session.CSRF, "wrong", "DELETE", "")
	expectStatus(t, err, 403)
	got, err := s.Authenticate(ctx, session.Cookie, session.CSRF, session.CSRF, "POST", "passive")
	if err != nil || got.Refresh || cache.refreshes != 0 {
		t.Fatalf("passive: %+v %v", got, err)
	}
	_, err = s.Authenticate(ctx, session.Cookie, session.CSRF, "", "GET", "")
	if err != nil || cache.refreshes != 1 {
		t.Fatalf("refresh: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.settings.SecretsDirectory, "admin_key"), []byte("changed-persistent-key"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Authenticate(ctx, session.Cookie, session.CSRF, "", "GET", "")
	expectStatus(t, err, 401)
	if cache.sessions["admin:session:"+session.Hash] != nil {
		t.Fatal("stale session not removed")
	}
}

func TestAdminRateLimitAndRedisFailClosed(t *testing.T) {
	cache := newCache()
	s, _, key := fixture(t, cache)
	ctx := context.Background()
	info := RequestInfo{IP: "192.0.2.2"}
	for i := 0; i < 11; i++ {
		_, err := s.Login(ctx, "wrong", info)
		want := 403
		if i == 10 {
			want = 429
		}
		expectStatus(t, err, want)
	}
	_, err := s.Login(ctx, key, RequestInfo{IP: "192.0.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	if cache.attempts["admin:fail:192.0.2.3"] != 0 {
		t.Fatal("success did not reset limiter")
	}
	cache.fail = true
	if _, err := s.Login(ctx, key, info); err == nil {
		t.Fatal("offline Redis accepted credentials")
	}
}

func TestTemporaryKeyOneUseAndPrivilegeBoundary(t *testing.T) {
	cache := newCache()
	s, _, key := fixture(t, cache)
	ctx := context.Background()
	owner, err := s.Login(ctx, key, RequestInfo{IP: "192.0.2.4"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.TemporaryKey(ctx, owner, 15, RequestInfo{})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan Session, 12)
	errs := make(chan error, 12)
	for range 12 {
		wg.Go(func() {
			session, err := s.Login(ctx, token, RequestInfo{IP: "192.0.2.5"})
			if err == nil {
				results <- session
			} else {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	count := 0
	var temporary Session
	for value := range results {
		count++
		temporary = value
	}
	if count != 1 || temporary.Kind != "temporary" || temporary.IdleTTL != 900 {
		t.Fatalf("redeemed %d sessions: %+v", count, temporary)
	}
	_, err = s.TemporaryKey(ctx, temporary, 15, RequestInfo{})
	expectStatus(t, err, 403)
	_, err = s.Rotate(ctx, temporary, "random", "", "", RequestInfo{})
	expectStatus(t, err, 403)
	_, err = s.TemporaryKey(ctx, owner, 17, RequestInfo{})
	expectStatus(t, err, 400)
}

func TestKeyRotationKeepsInitiatorAndRevokesOthers(t *testing.T) {
	cache := newCache()
	s, repo, key := fixture(t, cache)
	ctx := context.Background()
	info := RequestInfo{IP: "192.0.2.6"}
	first, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.TemporaryKey(ctx, first, 15, info)
	if err != nil {
		t.Fatal(err)
	}
	newKey, err := s.Rotate(ctx, first, "random", "", "", info)
	if err != nil || len(newKey) != 64 {
		t.Fatalf("rotate: %v", err)
	}
	if len(cache.temporary) != 0 {
		t.Fatal("temporary keys survived rotation")
	}
	_, err = s.Authenticate(ctx, first.Cookie, first.CSRF, first.CSRF, "GET", "")
	if err != nil {
		t.Fatal("initiating session revoked", err)
	}
	_, err = s.Authenticate(ctx, other.Cookie, other.CSRF, "", "GET", "")
	expectStatus(t, err, 401)
	if len(repo.entries) < 5 {
		t.Fatal("audit evidence missing")
	}
	if err := s.Logout(ctx, first, info); err != nil {
		t.Fatal(err)
	}
	_, err = s.Authenticate(ctx, first.Cookie, "", "", "GET", "")
	expectStatus(t, err, 401)
}

func TestRedisCacheIntegration(t *testing.T) {
	url := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if url == "" {
		t.Skip("disposable Redis integration URL not configured")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	defer client.Close()
	cache := NewRedisCache(client)
	s, _, key := fixture(t, cache)
	ctx := context.Background()
	info := RequestInfo{IP: "192.0.2.200"}
	first, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Delete(ctx, "admin:session:"+first.Hash)
	ttl, err := client.TTL(ctx, "admin:session:"+first.Hash).Result()
	if err != nil || ttl < time.Duration(s.settings.AdminSessionTTL-2)*time.Second {
		t.Fatalf("TTL: %v %v", ttl, err)
	}
	values, err := cache.Session(ctx, "admin:session:"+first.Hash)
	if err != nil || values["key_hash"] != hash(key) {
		t.Fatalf("hash format: %v %v", values, err)
	}
	temporary, err := s.TemporaryKey(ctx, first, 15, info)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Login(ctx, temporary, info)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Delete(ctx, "admin:session:"+second.Hash)
	_, err = s.Login(ctx, temporary, info)
	expectStatus(t, err, 403)
	defer cache.Delete(ctx, "admin:fail:"+info.IP)
	_, err = s.Rotate(ctx, first, "random", "", "", info)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Authenticate(ctx, first.Cookie, first.CSRF, first.CSRF, "POST", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Authenticate(ctx, second.Cookie, second.CSRF, "", "GET", "")
	expectStatus(t, err, 401)
	t.Run("passive refresh during rotation", func(t *testing.T) {
		checkPassiveRefreshDuringRotation(t, cache)
	})
	for _, reason := range []string{"logout", "expiry"} {
		t.Run(reason+" before reconciliation", func(t *testing.T) {
			var expire func(context.Context, string) error
			if reason == "expiry" {
				expire = func(ctx context.Context, key string) error {
					return client.Expire(ctx, key, 0).Err()
				}
			}
			checkSessionEndDuringRotation(t, cache, expire)
		})
	}
}

type failedAudit struct{ event store.AdminAudit }

func (repo *failedAudit) AppendAudit(_ context.Context, e store.AdminAudit) error {
	repo.event = e
	return errors.New("private database location")
}

func TestAuditFailureDoesNotLogSessionHash(t *testing.T) {
	repo := &failedAudit{}
	service := &Service{repository: repo}
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(previous)
	service.auditBestEffort(t.Context(), "private hash", "admin_login", "private source", "failed", "private details", 1, RequestInfo{RequestID: "request-1"})
	if repo.event.SessionHash != "private hash" || strings.Contains(log.String(), "private") || !strings.Contains(log.String(), "request_id=request-1") {
		t.Fatalf("lost audit identity or unsafe diagnostic %q", log.String())
	}
}

func TestAdminGrantBoundToAuthenticatedSession(t *testing.T) {
	cache := newCache()
	s, _, key := fixture(t, cache)
	ctx := t.Context()
	info := RequestInfo{IP: "192.0.2.77"}
	owner, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rotate(ctx, owner, "random", "", "", info); err != nil {
		t.Fatal(err)
	}
	for _, stale := range []Session{owner, other} {
		_, err := s.TemporaryKey(ctx, stale, 15, info)
		expectStatus(t, err, 401)
	}
	_, err = s.Rotate(ctx, owner, "random", "", "", info)
	expectStatus(t, err, 401)
	current, err := s.Authenticate(ctx, owner.Cookie, owner.CSRF, owner.CSRF, "POST", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.TemporaryKey(ctx, current, 15, info); err != nil {
		t.Fatal(err)
	}
	if err = s.Logout(ctx, current, info); err != nil {
		t.Fatal(err)
	}
	_, err = s.TemporaryKey(ctx, current, 15, info)
	expectStatus(t, err, 401)
}

func TestAdminSessionRequiresExplicitCredentialKind(t *testing.T) {
	cache := newCache()
	s, _, key := fixture(t, cache)
	ctx := t.Context()
	user, err := s.Login(ctx, key, RequestInfo{})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"", "unknown"} {
		cache.sessions["admin:session:"+user.Hash] = map[string]string{"key_hash": hash(key), "credential_kind": kind}
		_, err := s.Authenticate(ctx, user.Cookie, user.CSRF, user.CSRF, "POST", "")
		expectStatus(t, err, 401)
	}
}

// End the initiating session between durable publication and cache
// reconciliation, without timing sleeps or a second running application.
type rotationBarrier struct {
	Cache
	afterPublication func()
}

func (cache *rotationBarrier) ReplaceSessions(ctx context.Context, current, oldHash, newHash string, ttl int) error {
	cache.afterPublication()
	return cache.Cache.ReplaceSessions(ctx, current, oldHash, newHash, ttl)
}

func TestLogoutDuringKeyRotation(t *testing.T) {
	checkSessionEndDuringRotation(t, newCache(), nil)
}

func checkSessionEndDuringRotation(t *testing.T, cache Cache, expire func(context.Context, string) error) {
	t.Helper()
	ctx := t.Context()
	barrier := &rotationBarrier{Cache: cache}
	s, _, key := fixture(t, barrier)
	info := RequestInfo{IP: "192.0.2.78"}
	user, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	sessionKey := "admin:session:" + user.Hash
	defer cache.Delete(ctx, sessionKey)
	ended := false
	barrier.afterPublication = func() {
		if expire != nil {
			if err := expire(ctx, sessionKey); err != nil {
				t.Fatal(err)
			}
		} else if err := s.Logout(ctx, user, info); err != nil {
			t.Fatal(err)
		}
		if v, err := cache.Session(ctx, sessionKey); err != nil || len(v) != 0 {
			t.Fatal("session still active before reconciliation", err)
		}
		ended = true
	}
	next, err := s.Rotate(ctx, user, "random", "", "", info)
	if err != nil || !ended {
		t.Fatal("rotation did not cross the session barrier", err)
	}
	if v, err := cache.Session(ctx, sessionKey); err != nil || len(v) != 0 {
		t.Fatal("session recreated by key rotation", err)
	}
	_, err = s.Authenticate(ctx, user.Cookie, user.CSRF, user.CSRF, "POST", "")
	expectStatus(t, err, 401)
	fresh, err := s.Login(ctx, next, info)
	if err != nil {
		t.Fatal("new key was not retained", err)
	}
	defer cache.Delete(ctx, "admin:session:"+fresh.Hash)
	if err := s.Logout(ctx, fresh, info); err != nil {
		t.Fatal(err)
	}
	_, err = s.TemporaryKey(ctx, fresh, 15, info)
	expectStatus(t, err, 401)
}

func TestPassiveRefreshDuringKeyRotation(t *testing.T) {
	checkPassiveRefreshDuringRotation(t, newCache())
}

func checkPassiveRefreshDuringRotation(t *testing.T, cache Cache) {
	t.Helper()
	ctx := t.Context()
	barrier := &rotationBarrier{Cache: cache}
	s, _, key := fixture(t, barrier)
	info := RequestInfo{IP: "192.0.2.79"}
	user, err := s.Login(ctx, key, info)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Delete(ctx, "admin:session:"+user.Hash)

	// The admin page polls in the background. A 401 here navigates away
	// before the browser can show the newly generated key.
	var refresh Session
	var refreshErr error
	done := make(chan struct{})
	barrier.afterPublication = func() {
		started := make(chan struct{})
		go func() {
			close(started)
			refresh, refreshErr = s.Authenticate(ctx, user.Cookie, user.CSRF, "", "GET", "passive")
			close(done)
		}()
		<-started
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
	}
	next, err := s.Rotate(ctx, user, "random", "", "", info)
	if err != nil || next == "" || next == key {
		t.Fatal("failed to publish the new random key", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("passive refresh remained blocked after publication")
	}
	if refreshErr != nil || refresh.Hash != user.Hash || refresh.ownerHash != hash(next) || refresh.Refresh {
		t.Errorf("passive refresh interrupted the admin page during key rotation: %v", refreshErr)
	}
	active, err := s.Authenticate(ctx, user.Cookie, user.CSRF, user.CSRF, "POST", "")
	if err != nil || active.ownerHash != hash(next) {
		t.Fatal("initiating session no longer valid under the new key", err)
	}
}
