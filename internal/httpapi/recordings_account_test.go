package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/frontiercloud/internal/karaoke"
	"github.com/wongyiuming/frontiercloud/internal/media"
	"github.com/wongyiuming/frontiercloud/internal/network"
	"github.com/wongyiuming/frontiercloud/internal/recording"
	"github.com/wongyiuming/frontiercloud/internal/store"
)

func TestRecordingAccountHTTPRealRedisPrivateCSRFSizeFinalizeAndUserDeletion(t *testing.T) {
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("disposable Redis not configured")
	}
	opts, e := redis.ParseURL(raw)
	if e != nil {
		t.Fatal(e)
	}
	cache := redis.NewClient(opts)
	t.Cleanup(func() { cache.Close() })
	testRecordingAccountHTTP(t, karaoke.NewRedisCache(cache))
}

func TestRecordingAccountHTTPPrivateCSRFSizeFinalizeAndUserDeletion(t *testing.T) {
	testRecordingAccountHTTP(t, &recordingTestCache{sessions: map[string]map[string]string{}})
}

type recordingAccountRequest func(method, target, body string, auth, withCSRF bool) *httptest.ResponseRecorder

const recordingAccountPassword = "Recorded!123"

func recordingAccountSession(t *testing.T, cache karaoke.Cache) (recordingNode, store.KaraokeUser, string, recordingAccountRequest) {
	t.Helper()
	ctx := context.Background()
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	master := nativeRecordingFixture(t, "https://record-master.test", "Master", transport)
	resolver, _ := network.New(nil)
	accountsService := karaoke.New(master.db.Karaoke(), master.db.Nodes(), cache)
	accounts := RegisterKaraokeAccounts(master.router, accountsService, master.public, nil, resolver)
	manager := recording.NewManager(master.db.Recordings(), master.db.Karaoke(), master.db.Nodes(), master.db.Pool(), master.control, master.volume)
	RegisterKaraokeRecordings(master.router, accounts, manager, master.volume)
	const password = recordingAccountPassword
	encoded, err := karaoke.HashPassword(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	u := store.KaraokeUser{ID: strings.Repeat("c", 32), Username: "record_http", NameKey: "record_http", PasswordHash: encoded, Quota: 1024 * 1024}
	if e := master.db.Karaoke().RegisterUser(ctx, u, "192.0.2.181", "20261001", store.KaraokeAudit{}); e != nil {
		t.Fatal(e)
	}
	info := karaoke.RequestInfo{IP: "192.0.2.181"}
	flow, _, err := accountsService.StartFlow(ctx, info.IP)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = accountsService.Login(ctx, flow, u.Username, password, "", "", info); err != nil {
		t.Fatal(err)
	}
	secret, _, err := accountsService.Enrollment(ctx, flow)
	if err != nil {
		t.Fatal(err)
	}
	first, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	verified, err := accountsService.Verify(ctx, flow, first, info)
	if err != nil {
		t.Fatal(err)
	}
	token, csrf := verified.Session.Token, verified.Session.CSRF
	key := karaoke.SessionPrefix + karaokeSessionHash(token)
	t.Cleanup(func() {
		cache.Delete(ctx, key)
		cache.Delete(ctx, "karaoke:user-generation:"+u.ID)
	})
	perform := func(method, target, body string, auth, withCSRF bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://record-master.test"+target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://record-master.test")
		if auth {
			r.AddCookie(&http.Cookie{Name: "__Host-karaoke_session", Value: token})
			r.AddCookie(&http.Cookie{Name: "__Host-karaoke_csrf", Value: csrf})
		}
		if withCSRF {
			r.Header.Set("X-Karaoke-CSRF", csrf)
		}
		if strings.Contains(target, "/stream") {
			r.Header.Set("Range", "bytes=1-3")
		}
		w := httptest.NewRecorder()
		master.router.ServeHTTP(w, r)
		return w
	}
	return master, u, secret, perform
}

func TestAccountDeletionReceiptAfterCommit(t *testing.T) {
	const account = "/api/v1/karaoke/account"
	for _, tc := range []struct {
		name  string
		setup string
		usage int64
	}{
		{"empty inventory with outstanding usage", "UPDATE karaoke_users SET used_bytes=4096", 4096},
		{"final transaction rolled back", "CREATE TRIGGER defer_finish BEFORE DELETE ON karaoke_users BEGIN SELECT RAISE(ABORT, 'test fault'); END", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			master, u, secret, perform := recordingAccountSession(t, &recordingTestCache{sessions: map[string]map[string]string{}})
			db := master.db.Database()
			if _, err := db.Exec(tc.setup); err != nil {
				t.Fatal(err)
			}
			code, err := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			proof, _ := json.Marshal(gin.H{"current_password": recordingAccountPassword, "code": code})
			w := perform("DELETE", account, string(proof), true, true)
			if w.Code != 200 || w.Body.String() != `{"status":"deleting"}` {
				t.Fatal("committed deletion lost its pending receipt", w.Code, w.Body.String())
			}
			cleared := map[string]bool{}
			for _, cookie := range w.Result().Cookies() {
				cleared[cookie.Name] = cookie.MaxAge < 0 && cookie.Value == ""
			}
			if !cleared["__Host-karaoke_session"] || !cleared["__Host-karaoke_csrf"] {
				t.Fatal("deletion did not expire both cookies")
			}
			if w := perform("GET", account+"/profile", "", true, false); w.Code != 401 {
				t.Fatal("old session was still usable", w.Code)
			}
			row, err := master.db.Karaoke().UserByID(t.Context(), u.ID)
			if err != nil || row == nil || row.Status != "deleting" || row.Used != tc.usage {
				t.Fatal("account state or accounting changed", err)
			}
			var pending, success int
			if err := db.QueryRow("SELECT COUNT(*) FILTER (WHERE result='pending'), COUNT(*) FILTER (WHERE result='success') FROM karaoke_audit_log WHERE user_id=? AND action='account-delete'", u.ID).Scan(&pending, &success); err != nil || pending != 1 || success != 0 {
				t.Fatal("incorrect deletion audit", pending, success, err)
			}
			if tc.usage != 0 {
				// An operator retry must preserve the outstanding charge too.
				found, done, err := master.public.accounts.service.DeleteUser(t.Context(), u.ID, karaoke.RequestInfo{Reason: "retry"}, "fixture-admin", nil)
				if err != nil || !found || done {
					t.Fatal("admin retry lost the pending state", found, done, err)
				}
			} else {
				if _, err := db.Exec("DROP TRIGGER defer_finish"); err != nil {
					t.Fatal(err)
				}
				if done, err := master.db.Karaoke().FinishUserDeletion(t.Context(), u.ID, store.KaraokeAudit{Action: "account-delete"}); !done || err != nil {
					t.Fatal("retry after recovery", done, err)
				}
			}
		})
	}
}

func testRecordingAccountHTTP(t *testing.T, cache karaoke.Cache) {
	t.Helper()
	ctx := t.Context()
	master, u, secret, perform := recordingAccountSession(t, cache)
	const password = recordingAccountPassword
	const base = "/api/v1/karaoke/account/recordings"
	if w := perform("GET", base, "", false, false); w.Code != 401 {
		t.Fatal("anonymous private recordings", w.Code, w.Body.String())
	}
	if w := perform("POST", base+"/ticket", `{"size_bytes":8,"content_type":"audio/webm"}`, true, false); w.Code != 403 {
		t.Fatal("missing CSRF", w.Code, w.Body.String())
	}
	ticket := func() recording.Ticket {
		w := perform("POST", base+"/ticket", `{"size_bytes":8,"content_type":"audio/webm","title":"标题/安全"}`, true, true)
		var value recording.Ticket
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &value) != nil || strings.Contains(value.Filename, "/") || value.Direct {
			t.Fatal("ticket", w.Code, w.Body.String())
		}
		return value
	}
	v := ticket()
	if w := perform("PUT", v.URL, "short", true, true); w.Code != 400 {
		t.Fatal("short upload", w.Code, w.Body.String())
	}
	if w := perform("PUT", v.URL, "12345678", true, true); w.Code != 200 {
		t.Fatal("upload", w.Code, w.Body.String())
	}
	for range 2 {
		if w := perform("POST", base+"/"+v.ID+"/finalize", `{"sha256":"forged-client","size_bytes":1}`, true, true); w.Code != 200 {
			t.Fatal("server stat finalize", w.Code, w.Body.String())
		}
	}
	w := perform("GET", base, "", true, false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), v.ID) || strings.Contains(w.Body.String(), u.ID) || strings.Contains(w.Body.String(), "storage_member_id") {
		t.Fatal("private listing", w.Code, w.Body.String())
	}
	for _, method := range []string{"GET", "HEAD"} {
		w = perform(method, base+"/"+v.ID+"/stream", "", true, false)
		if w.Code != 206 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || method == "GET" && w.Body.String() != "234" || method == "HEAD" && w.Body.Len() != 0 {
			t.Fatal(method, w.Code, w.Body.String(), w.Header())
		}
	}
	w = perform("GET", base+"/"+v.ID+"/download", "", true, false)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatal("download", w.Code, w.Header())
	}
	if w = perform("DELETE", base+"/"+v.ID, "", true, false); w.Code != 403 {
		t.Fatal("unauthorized deletion", w.Code)
	}
	for range 2 {
		if w = perform("DELETE", base+"/"+v.ID, "", true, true); w.Code != 200 {
			t.Fatal("delete/replay", w.Code, w.Body.String())
		}
	}
	ready, pending := ticket(), ticket()
	if w = perform("PUT", ready.URL, "12345678", true, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = perform("POST", base+"/"+ready.ID+"/finalize", "", true, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = perform("DELETE", "/api/v1/karaoke/account", "{}", true, true); w.Code != 400 {
		t.Fatal("account removal without reauthentication", w.Code)
	}
	code, err := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	proof, _ := json.Marshal(gin.H{"current_password": password, "code": code})
	if w = perform("DELETE", "/api/v1/karaoke/account", string(proof), true, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"deleted"`) {
		t.Fatal("account physical cleanup", w.Code, w.Body.String())
	}
	for _, id := range []string{ready.ID, pending.ID} {
		row, e := master.db.Recordings().Recording(ctx, id)
		if e != nil || row != nil {
			t.Fatal(row, e)
		}
	}
	row, e := master.db.Karaoke().UserByID(ctx, u.ID)
	if e != nil || row != nil {
		t.Fatal("deleting user not finished", row, e)
	}
	members, e := master.db.Pool().Members(ctx)
	if e != nil || members[0].Reserved != 0 || members[0].Used != 0 {
		t.Fatal("account capacity cleanup", members, e)
	}
}

func TestKaraokeOpaqueContextLyricsStreamAndInvalidHandles(t *testing.T) {
	router, db, _, public := publicFixture(t, false)
	resolver, _ := network.New(nil)
	RegisterKaraokeMedia(router, public, resolver)
	w := request(router, "GET", "/api/v1/media/catalog/media?media_type=music&path=music/artist&playback_session_id=karaoke-test", "")
	var catalog struct{ Entries []media.Track }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || len(catalog.Entries) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	handle := catalog.Entries[0].KaraokeID
	query := url.Values{"media": {handle}}.Encode()
	w = request(router, "GET", "/api/v1/karaoke/context?"+query, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), catalog.Entries[0].MediaID) || !strings.Contains(w.Body.String(), `"title":"song"`) {
		t.Fatal("opaque context", w.Code, w.Body.String())
	}
	for _, route := range []string{"stream", "lyrics"} {
		w = request(router, "GET", "/api/v1/karaoke/"+route+"?"+query, "")
		if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(route, w.Code, w.Body.String(), w.Header())
		}
	}
	for _, suffix := range []string{url.QueryEscape("bad"), url.QueryEscape(handle + "bad")} {
		w = request(router, "GET", "/api/v1/karaoke/context?media="+suffix, "")
		if w.Code != 404 {
			t.Fatal("invalid handle", w.Code)
		}
	}
	w = request(router, "GET", "/api/v1/karaoke/context?"+query+"&"+query, "")
	if w.Code != 422 {
		t.Fatal("duplicate handle", w.Code)
	}
	if err := db.Media().SetHidden(context.Background(), []string{"music/artist"}, true, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"context", "stream", "lyrics"} {
		if w := request(router, "GET", "/api/v1/karaoke/"+route+"?"+query, ""); w.Code != 404 {
			t.Fatal("hidden song accessible", route, w.Code)
		}
	}
}
