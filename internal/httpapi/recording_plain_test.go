package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/recording"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// Account authorization and business persistence are real in the always-on
// test; the separately gated variant exercises the same path with real Redis.
type recordingTestCache struct {
	karaoke.Cache
	sessions map[string]map[string]string
	flows    map[string]string
}

func (c *recordingTestCache) ReserveRequest(context.Context, string, string, string) (bool, error) {
	return true, nil
}
func (c *recordingTestCache) Read(_ context.Context, key string) (string, error) {
	return c.flows[key], nil
}
func (c *recordingTestCache) Replace(_ context.Context, key, prev, next string, _ int) (bool, error) {
	if c.flows == nil {
		c.flows = make(map[string]string)
	}
	if c.flows[key] != prev {
		return false, nil
	}
	c.flows[key] = next
	return true, nil
}
func (c *recordingTestCache) Counter(context.Context, string) (int64, error) { return 0, nil }
func (c *recordingTestCache) ReserveLogin(context.Context, string, bool) (int64, error) {
	return 1, nil
}
func (c *recordingTestCache) SaveSession(_ context.Context, key, user, csrf, fp, proof string) error {
	c.sessions[key] = map[string]string{"user_id": user, "csrf": csrf, "password_fp": fp, "generation": "0", "mfa": proof}
	return nil
}
func (c *recordingTestCache) Session(_ context.Context, key string) (map[string]string, error) {
	return c.sessions[key], nil
}
func (c *recordingTestCache) UseSession(_ context.Context, key, user, csrf, fp, proof string, _ bool) (bool, error) {
	v := c.sessions[key]
	return v != nil && v["user_id"] == user && v["csrf"] == csrf && v["password_fp"] == fp && v["mfa"] == proof, nil
}
func (c *recordingTestCache) Delete(_ context.Context, key string) error {
	delete(c.sessions, key)
	return nil
}

func (c *recordingTestCache) RevokeUser(_ context.Context, id string) error {
	for k, v := range c.sessions {
		if v["user_id"] == id {
			delete(c.sessions, k)
		}
	}
	return nil
}

func TestRecordingPlainLyricsHTTPAuthorizationAndPersistence(t *testing.T) {
	testRecordingPlainLyricsHTTP(t, &recordingTestCache{sessions: map[string]map[string]string{}}, false)
}

func TestRecordingPlainLyricsHTTPAuthenticatedPeer(t *testing.T) {
	testRecordingPlainLyricsHTTP(t, &recordingTestCache{sessions: map[string]map[string]string{}}, true)
}

func TestRecordingPlainLyricsHTTPRealRedis(t *testing.T) {
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("disposable Redis not configured")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { client.Close() })
	testRecordingPlainLyricsHTTP(t, karaoke.NewRedisCache(client), false)
}

func testRecordingPlainLyricsHTTP(t *testing.T, cache karaoke.Cache, peer bool) {
	t.Helper()
	ctx := context.Background()
	const origin = "https://record-plain.test"
	const base = "/api/v1/karaoke/account/recordings"
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	master := nativeRecordingFixture(t, origin, "Master", transport)
	resolver, _ := network.New(nil)
	accounts := RegisterKaraokeAccounts(master.router, karaoke.New(master.db.Karaoke(), master.db.Nodes(), cache), master.public, nil, resolver)
	manager := recording.NewManager(master.db.Recordings(), master.db.Karaoke(), master.db.Nodes(), master.db.Pool(), master.control, master.volume)
	RegisterKaraokeRecordings(master.router, accounts, manager, master.volume)
	users := []store.KaraokeUser{{ID: strings.Repeat("d", 32), Username: "plain-record-owner", NameKey: "plain-record-owner", PasswordHash: "fixture", Quota: 4 * store.GiB}, {ID: strings.Repeat("e", 32), Username: "plain-record-other", NameKey: "plain-record-other", PasswordHash: "fixture", Quota: 4 * store.GiB}}
	tokens := []string{strings.Repeat("a", 43), strings.Repeat("b", 43)}
	csrf := []string{strings.Repeat("f", 32), strings.Repeat("g", 32)}
	for i, u := range users {
		if err := master.db.Karaoke().RegisterUser(ctx, u, "192.0.2.182", "20261010", store.KaraokeAudit{}); err != nil {
			t.Fatal(err)
		}
		key := karaoke.SessionPrefix + karaokeSessionHash(tokens[i])
		seedPublicSession(t, master.db.Karaoke(), cache, u, tokens[i], csrf[i])
		t.Cleanup(func() {
			if err := cache.Delete(ctx, key); err != nil {
				t.Error(err)
			}
		})
	}
	var proxy http.Handler
	ingress := store.PublicIngress{NodeID: strings.Repeat("a", 32), PublicOrigin: "https://entry.test", Generation: 9}
	if peer {
		proxy = karaokeIngressProxy(t, master.router, &relayFixtureCurrent{value: ingress}, ingress)
	}
	send := func(method, target string, payload []byte, account, cookie, header int) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+target, bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if account >= 0 {
			r.AddCookie(&http.Cookie{Name: "__Host-karaoke_session", Value: tokens[account]})
			r.AddCookie(&http.Cookie{Name: "__Host-karaoke_csrf", Value: csrf[cookie]})
		}
		if header >= 0 {
			r.Header.Set("X-Karaoke-CSRF", csrf[header])
		}
		w := httptest.NewRecorder()
		if peer {
			r.URL.Scheme, r.URL.Host = "", ""
			r.Host, r.TLS = "entry.test", &tls.ConnectionState{}
			r.Header.Set("Origin", ingress.PublicOrigin)
			proxy.ServeHTTP(karaokeIngressRecorder{w}, r)
		} else {
			master.router.ServeHTTP(w, r)
		}
		return w
	}
	perform := func(method, target string, payload []byte, account int, withCSRF bool) *httptest.ResponseRecorder {
		header := -1
		if withCSRF {
			header = account
		}
		return send(method, target, payload, account, account, header)
	}
	jsonRequest := func(target string, payload any, account int, withCSRF bool) *httptest.ResponseRecorder {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return perform("POST", target, raw, account, withCSRF)
	}
	footer := []byte(`{"version":1,"title":"独立录音","lyrics":[{"time":1.25,"text":"录音时的歌词"}]}`)
	data := append([]byte("native voice track"), footer...)
	data = binary.BigEndian.AppendUint64(data, uint64(len(footer)))
	data = append(data, recording.TrailerMagic...)
	claim := gin.H{"size_bytes": len(data), "content_type": "audio/webm;codecs=opus", "title": "独立录音"}
	for _, bad := range []string{"encrypted_lyrics", "encryption", "preparation_token", "cipher_sha256", "user_id"} {
		claim[bad] = "unexpected"
		w := jsonRequest(base+"/ticket", claim, 0, true)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("ticket accepted %s: %d %s", bad, w.Code, w.Body)
		}
		delete(claim, bad)
	}
	if w := jsonRequest(base+"/ticket", claim, 0, false); w.Code != http.StatusForbidden {
		t.Fatal("CSRF bypass", w.Code)
	}
	if w := jsonRequest(base+"/ticket", claim, -1, false); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous ticket", w.Code)
	}
	// A matching double-submit pair from another user must fail even if
	// the holder has a valid session and could legitimately perform the write.
	body, err := json.Marshal(claim)
	if err != nil {
		t.Fatal(err)
	}
	for owner := range users {
		other := 1 - owner
		for _, pair := range [][2]int{{owner, other}, {other, owner}, {other, other}} {
			w := send("POST", base+"/ticket", body, owner, pair[0], pair[1])
			if w.Code != http.StatusForbidden {
				t.Fatal("cross-account CSRF ticket", owner, pair, w.Code)
			}
		}
	}
	var pending, usage int64
	if err := master.db.Database().QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM karaoke_recordings), COALESCE(SUM(used_bytes),0) FROM karaoke_users").Scan(&pending, &usage); err != nil || pending != 0 || usage != 0 {
		t.Fatal("denied request reserved a recording or quota", pending, usage, err)
	}
	w := jsonRequest(base+"/ticket", claim, 0, true)
	var ticket recording.Ticket
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ticket) != nil || ticket.Direct || ticket.ID == "" {
		t.Fatal(w.Code, w.Body)
	}
	path := base + "/" + ticket.ID
	for _, target := range []string{base + "/crypto/prepare", base + "/crypto/audio-prepare", path + "/audio-key", path + "/lyrics-key"} {
		if w := jsonRequest(target, gin.H{}, 0, true); w.Code != 404 {
			t.Fatal("retired endpoint", target, w.Code)
		}
	}
	if w := perform("PUT", ticket.URL, data, 1, true); w.Code != 404 {
		t.Fatal("cross-account upload", w.Code)
	}
	if w := perform("DELETE", path+"/pending", nil, 1, true); w.Code != 404 {
		t.Fatal("cross-account cancellation", w.Code)
	}
	if w := perform("PUT", ticket.URL, data, 0, true); w.Code != 200 {
		t.Fatal("owner upload", w.Code, w.Body)
	}
	if w := perform("POST", path+"/finalize", nil, 1, true); w.Code != 404 {
		t.Fatal("cross-account finalize", w.Code)
	}
	if w := perform("POST", path+"/finalize", nil, 0, true); w.Code != 200 {
		t.Fatal("owner finalize", w.Code, w.Body)
	}
	name, err := recording.Path(master.id, users[0].ID, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(master.dir, "recordings", filepath.FromSlash(name)))
	if err != nil || !bytes.Equal(saved, data) {
		t.Fatal("unexpected recording bytes", err)
	}
	var lyrics string
	if err := master.db.Database().QueryRow("SELECT lyrics FROM karaoke_recordings WHERE recording_id=?", ticket.ID).Scan(&lyrics); err != nil || lyrics != `[{"time":1.25,"text":"录音时的歌词"}]` {
		t.Fatal("unexpected stored lyrics", lyrics, err)
	}
	if w := perform("GET", base, nil, 1, false); w.Code != 200 || w.Body.String() != `{"items":[]}` {
		t.Fatal("cross-account listing", w.Code, w.Body)
	}
	if w := perform("GET", base, nil, 0, false); w.Code != 200 || !strings.Contains(w.Body.String(), lyrics) || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("owner listing", w.Code, w.Body)
	}
	for _, suffix := range []string{"/download", "/stream"} {
		for _, method := range []string{"GET", "HEAD"} {
			for _, viewer := range []struct{ index, status int }{{-1, 401}, {1, 404}, {0, 200}} {
				w := perform(method, path+suffix, nil, viewer.index, false)
				if w.Code != viewer.status || (method == "GET" && viewer.index == 0) != bytes.Equal(w.Body.Bytes(), data) {
					t.Fatalf("viewer %d %s %s: status %d", viewer.index, method, suffix, w.Code)
				}
			}
		}
	}
	if w := send("DELETE", path, nil, 0, 1, 1); w.Code != http.StatusForbidden {
		t.Fatal("cross-account CSRF deletion", w.Code)
	}
	if w := perform("DELETE", path, nil, 1, true); w.Code != 404 {
		t.Fatal("cross-account deletion", w.Code)
	}
	if w := perform("GET", path+"/stream", nil, 0, false); w.Code != 200 {
		t.Fatal("foreign delete modified recording", w.Code)
	}
	if w := perform("DELETE", path, nil, 0, true); w.Code != 200 {
		t.Fatal("owner deletion", w.Code, w.Body)
	}
	if w := perform("GET", path+"/stream", nil, 0, false); w.Code != 404 {
		t.Fatal("stream after deletion", w.Code)
	}
}

func seedPublicSession(t *testing.T, repo store.KaraokeRepository, cache karaoke.Cache, user store.KaraokeUser, token, csrf string, secretDir ...string) {
	t.Helper()
	if len(secretDir) > 0 {
		name := filepath.Join(secretDir[0], "auth.key")
		if _, err := os.Lstat(name); os.IsNotExist(err) {
			secret := make([]byte, 32)
			rand.Read(secret)
			if err = os.WriteFile(name, secret, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx := t.Context()
	saved, err := repo.UserByID(ctx, user.ID)
	if err != nil || saved == nil {
		t.Fatal("account fixture not registered", err)
	}
	v, err := repo.AuthState(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Factor == "unbound" {
		v.Factor, v.Seed, v.LastLogin = "bound", "fixture-sealed-seed", 1
		if err = repo.UpdateAuth(ctx, *saved, v, "", store.KaraokeAudit{Action: "test", Result: "success"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := cache.SaveSession(ctx, karaoke.SessionPrefix+karaokeSessionHash(token), user.ID, csrf, karaoke.CredentialFingerprint(saved.PasswordHash, v.Epoch), "totp"); err != nil {
		t.Fatal(err)
	}
}
