package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/frontiercloud/internal/karaoke"
	"github.com/wongyiuming/frontiercloud/internal/store"
	"github.com/wongyiuming/frontiercloud/internal/store/sqlite"
)

const positionEndpoint = "/api/v1/karaoke/account/listening-position"

type delayedPositionBody struct {
	io.ReadCloser
	beforeRead func()
}

func (b *delayedPositionBody) Read(dst []byte) (int, error) {
	if b.beforeRead != nil {
		b.beforeRead()
		b.beforeRead = nil
	}
	return b.ReadCloser.Read(dst)
}

func TestListeningPosition(t *testing.T) {
	for _, master := range []bool{false, true} {
		name := "standalone"
		if master {
			name = "master"
		}
		t.Run(name, func(t *testing.T) { testListeningPosition(t, master) })
	}
}

func TestListeningPositionServiceRestart(t *testing.T) {
	ctx := t.Context()
	const origin = "https://restart.test"
	_, db, dir, _, control := clusterFixture(t, origin, &clusterHTTP{routers: map[string]*gin.Engine{}}, false)
	if _, err := control.Promote(ctx, "Master", origin, 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	tracks, err := db.Pool().Resources(ctx, "music/artist/song.mp3", true)
	if err != nil || len(tracks) != 1 {
		t.Fatal("missing track", err)
	}
	user, err := db.Karaoke().UserByID(ctx, strings.Repeat("8", 32))
	if err != nil || user == nil {
		t.Fatal("missing viewer", err)
	}
	cache := &recordingTestCache{sessions: map[string]map[string]string{}}
	desktop := karaoke.Session{Token: strings.Repeat("p", 43), CSRF: strings.Repeat("a", 32)}
	mobile := karaoke.Session{Token: strings.Repeat("m", 43), CSRF: strings.Repeat("b", 32)}
	for _, session := range []karaoke.Session{desktop, mobile} {
		seedPublicSession(t, db.Karaoke(), cache, *user, session.Token, session.CSRF)
	}
	svc := karaoke.New(db.Karaoke(), db.Nodes(), cache)
	current := func(session karaoke.Session) store.KaraokeUser {
		t.Helper()
		u, err := svc.CurrentUser(ctx, session.Token, session.CSRF, session.CSRF, true, false)
		if err != nil || u == nil {
			t.Fatal("session rejected", err)
		}
		return *u
	}
	report := store.MusicProgress{
		ResourceID: tracks[0].ID, Path: tracks[0].Path, Version: store.GlobalMusicVersion(tracks[0]),
		State: "playing", PositionMS: 137420, DurationMS: 275000, Sequence: 1,
		Writer: "ce49de76-bc46-40c8-ba48-41c54bf7c055",
	}
	ack, err := svc.SaveMusicProgress(ctx, current(desktop), desktop, report)
	if err != nil {
		t.Fatal(err)
	}
	// Keep only the external session cache across the account service restart.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.OpenExisting(ctx, filepath.Join(dir, "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	svc = karaoke.New(reopened.Karaoke(), reopened.Nodes(), cache)
	viewer := current(mobile)
	restored, err := svc.MusicProgress(ctx, viewer)
	if err != nil || restored.PositionMS != report.PositionMS || restored.ResourceID != report.ResourceID ||
		restored.Generation != ack.Generation || restored.Revision != ack.Revision || restored.State != "playing" {
		t.Fatal("restart lost last acknowledged position", restored, err)
	}
	report.Generation = restored.Generation
	next, err := svc.SaveMusicProgress(ctx, viewer, mobile, report)
	if err != nil || next.Generation <= ack.Generation {
		t.Fatal("new session could not take over", err)
	}
	report.Sequence, report.PositionMS = 2, 0
	if _, err := svc.SaveMusicProgress(ctx, current(desktop), desktop, report); !errors.Is(err, store.ErrProgressConflict) {
		t.Fatal("old session reset progress", err)
	}
	if latest, err := svc.MusicProgress(ctx, viewer); err != nil || latest.PositionMS != 137420 || latest.Revision != next.Revision {
		t.Fatal("stale write changed progress", latest, err)
	}
	if found, done, err := svc.DeleteUser(ctx, user.ID, karaoke.RequestInfo{}, "fixture-admin", nil); err != nil || !found || !done {
		t.Fatal("delete after restart", err)
	}
	var count int
	if err := reopened.Database().QueryRowContext(ctx, "SELECT count(*) FROM music_progress WHERE user_id=?", user.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("progress survived deletion", count, err)
	}
}

func testListeningPosition(t *testing.T, master bool) {
	ctx := t.Context()
	const origin = "https://progress.test"
	router, db, dir, public, control := clusterFixture(t, origin, &clusterHTTP{routers: map[string]*gin.Engine{}}, false)
	if err := os.WriteFile(filepath.Join(dir, "media/music/artist/first.mp3"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if master {
		if _, err := control.Promote(ctx, "Master", origin, 10*store.GiB, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
	}
	cache := &recordingTestCache{sessions: map[string]map[string]string{}}
	accounts := RegisterKaraokeAccounts(router, karaoke.New(db.Karaoke(), db.Nodes(), cache), public, nil, public.accounts.resolver)
	viewer, err := db.Karaoke().UserByID(ctx, strings.Repeat("8", 32))
	if err != nil || viewer == nil {
		t.Fatal("viewer missing", err)
	}
	other := store.KaraokeUser{ID: strings.Repeat("c", 32), Username: "other", NameKey: "other", PasswordHash: "fixture", Quota: karaoke.DefaultQuota}
	if err := db.Karaoke().RegisterUser(ctx, other, "192.0.2.179", "20261225", store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	token := []string{strings.Repeat("p", 43), strings.Repeat("m", 43), strings.Repeat("o", 43)}
	csrf := []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}
	for i, user := range []store.KaraokeUser{*viewer, *viewer, other} {
		seedPublicSession(t, db.Karaoke(), cache, user, token[i], csrf[i])
	}
	// Exercise a second HTTPS origin through the signed ingress transport.
	// The synthetic ingress lease does not change the actual node topology.
	var peer http.Handler
	if master {
		ingress := store.PublicIngress{NodeID: strings.Repeat("a", 32), PublicOrigin: "https://entry.test", Generation: 9}
		peer = karaokeIngressProxy(t, router, &relayFixtureCurrent{value: ingress}, ingress)
	}
	call := func(device int, target string, body gin.H, want int, mutate ...func(*http.Request)) gin.H {
		t.Helper()
		method := http.MethodGet
		var payload []byte
		if body != nil {
			method = http.MethodPost
			payload, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, origin+target, bytes.NewReader(payload))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		if device >= 0 {
			r.AddCookie(&http.Cookie{Name: "__Host-karaoke_session", Value: token[device]})
			r.AddCookie(&http.Cookie{Name: "__Host-karaoke_csrf", Value: csrf[device]})
			r.Header.Set("X-Karaoke-CSRF", csrf[device])
		}
		for _, modify := range mutate {
			modify(r)
		}
		w := httptest.NewRecorder()
		if peer != nil && device == 1 {
			r.URL.Scheme, r.URL.Host, r.Host = "", "", "entry.test"
			r.Header.Set("Origin", "https://entry.test")
			peer.ServeHTTP(karaokeIngressRecorder{w}, r)
		} else {
			router.ServeHTTP(w, r)
		}
		if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s %s: status %d, want %d with no-store", method, target, w.Code, want)
		}
		if strings.HasPrefix(target, positionEndpoint) && len(w.Result().Cookies()) > 0 {
			t.Fatal("position operation modified session cookies")
		}
		var v gin.H
		if want == 200 && json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal("invalid response")
		}
		return v
	}
	get := func(device int) gin.H {
		t.Helper()
		return call(device, positionEndpoint, nil, 200)
	}
	save := func(device int, body gin.H, want int) gin.H {
		t.Helper()
		return call(device, positionEndpoint, body, want)
	}
	call(-1, positionEndpoint, nil, 401)
	call(-1, positionEndpoint, gin.H{}, 401)
	call(0, positionEndpoint+"?user_id=other", nil, 400)
	initial := get(0)
	if initial["position"] != nil || initial["generation"] != float64(0) || initial["scope"] != karaoke.SessionScope(token[0]) || initial["unavailable"] != false {
		t.Fatal("unexpected initial state")
	}
	prompt, _ := initial["prompt_scope"].(string)
	if len(prompt) != 32 || prompt == viewer.ID || prompt == initial["scope"] || prompt != get(1)["prompt_scope"] || prompt == get(2)["prompt_scope"] {
		t.Fatal("expected an opaque per-account prompt scope shared only by the same user")
	}
	catalog := call(0, "/api/v1/media/catalog/media?media_type=music&path=music/artist&playback_session_id=test", nil, 200)
	track := catalog["entries"].([]any)[1].(map[string]any)
	if ver, _ := track["content_version"].(string); len(ver) != 64 {
		t.Fatal("missing catalog revision")
	}
	write := gin.H{
		"scope": karaoke.SessionScope(token[0]), "writer": "ce49de76-bc46-40c8-ba48-41c54bf7c055",
		"resource_id": track["media_id"], "content_version": track["content_version"],
		"generation": 0, "sequence": 1, "state": "playing", "position_ms": 137420, "duration_ms": 275000,
	}
	call(0, positionEndpoint, write, 403, func(r *http.Request) { r.Header.Set("Origin", "https://other.test") })
	call(0, positionEndpoint, write, 403, func(r *http.Request) { r.Header.Set("X-Karaoke-CSRF", csrf[1]) })
	save(1, write, 409)
	wrongScope := maps.Clone(write)
	wrongScope["scope"] = prompt
	save(0, wrongScope, 409)
	for key, bad := range (gin.H{"user_id": other.ID, "path": "music/other", "state": "ended", "position_ms": 275000, "duration_ms": -1, "sequence": 1.5, "writer": "invalid"}) {
		payload := maps.Clone(write)
		payload[key] = bad
		save(0, payload, 400)
	}
	stale := maps.Clone(write)
	stale["content_version"] = strings.Repeat("f", 64)
	save(0, stale, 404)
	video := call(0, "/api/v1/media/catalog/media?media_type=video&path=vido/director&playback_session_id=test", nil, 200)["entries"].([]any)[0].(map[string]any)
	stale["resource_id"], stale["content_version"] = video["media_id"], track["content_version"]
	save(0, stale, 404)
	first := save(0, write, 200)
	if first["generation"] != float64(1) || first["revision"] != float64(1) || first["sequence"] != float64(1) || first["scope"] != write["scope"] || first["updated_ms"] == nil {
		t.Fatal("missing commit receipt")
	}
	if replay := save(0, write, 200); replay["revision"] != first["revision"] || replay["updated_ms"] != first["updated_ms"] {
		t.Fatal("identical retry made a second commit")
	}
	if get(2)["position"] != nil {
		t.Fatal("other account could read position")
	}
	read := get(1)
	spot := read["position"].(map[string]any)
	if spot["path"] != "music/artist" || spot["title"] != "song" || spot["track_number"] != float64(2) || spot["position_ms"] != float64(137420) || spot["resource_id"] != track["media_id"] || spot["content_version"] != track["content_version"] || spot["url"] != nil || read["writer"] != nil {
		t.Fatal("incomplete or excessive private metadata")
	}
	// Another heartbeat can arrive between a preview and the new device's actual start.
	write["generation"], write["sequence"], write["position_ms"] = first["generation"], 2, 148600
	save(0, write, 200)
	mobile := maps.Clone(write)
	mobile["scope"], mobile["generation"], mobile["sequence"] = read["scope"], read["generation"], 1
	mobile["writer"], mobile["position_ms"] = "0a0db54b-3639-44e0-8c93-db8cd2bc4737", 188600
	accepted := save(1, mobile, 200)
	write["state"], write["sequence"] = "paused", 3
	save(0, write, 409)
	mobile["generation"], mobile["sequence"], mobile["state"], mobile["position_ms"] = accepted["generation"], 2, "paused", 42300
	save(1, mobile, 200)
	if get(0)["position"].(map[string]any)["position_ms"] != float64(42300) {
		t.Fatal("backward seek lost")
	}
	if err := db.Media().SetHidden(ctx, []string{"music/artist"}, true, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	if hidden := get(1); hidden["position"] != nil || hidden["unavailable"] != true {
		t.Fatal("hidden song disclosed")
	}
	mobile["sequence"] = 3
	save(1, mobile, 404)
	if err := db.Media().SetHidden(ctx, []string{"music/artist"}, false, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	// Revoke the session after admission, while the last POST body is in transit.
	call(1, positionEndpoint, mobile, 401, func(r *http.Request) {
		r.Body = &delayedPositionBody{ReadCloser: r.Body, beforeRead: func() {
			call(1, "/api/v1/karaoke/account/logout", gin.H{}, 200)
		}}
	})
	save(1, mobile, 401)
	if get(0)["position"] == nil {
		t.Fatal("logout destroyed the account position")
	}
	write["sequence"], write["generation"], write["position_ms"] = 1, accepted["generation"], 274999
	write["writer"] = "6006374d-fc0c-4161-af70-2e1bf50c3338"
	last := save(0, write, 200)
	if get(0)["position"] == nil {
		t.Fatal("position just before end lost")
	}
	write["sequence"], write["generation"], write["state"], write["position_ms"] = 2, last["generation"], "completed", 275000
	save(0, write, 200)
	if done := get(0); done["position"] != nil || done["unavailable"] != false {
		t.Fatal("completed track offered for replay")
	}
	stats, err := db.Media().Stats(ctx, []string{track["media_id"].(string)})
	if err != nil || stats[track["media_id"].(string)].PlayScore != 0 {
		t.Fatal("progress changed play count", err)
	}
	if _, err := public.media.Rename(ctx, "music/artist", "moved", store.AdminAudit{Action: "directory_rename"}); err != nil {
		t.Fatal("rename", err)
	}
	write["writer"], write["sequence"], write["state"], write["position_ms"] = "39d31197-8d66-452c-8177-1dc57159ee9a", 1, "playing", 500
	save(0, write, 200)
	if moved, ok := get(0)["position"].(map[string]any); !ok || moved["path"] != "music/moved" {
		t.Fatal("unchanged resource did not follow rename")
	}
	if err := os.WriteFile(filepath.Join(dir, "media/music/moved/song.mp3"), []byte("replaced bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if replaced := get(0); replaced["position"] != nil || replaced["unavailable"] != true {
		t.Fatal("replacement inherited the position")
	}
	save(0, write, 404)
	if master {
		if found, complete, err := accounts.service.DeleteUser(ctx, viewer.ID, karaoke.RequestInfo{}, "fixture-admin", nil); err != nil || !found || !complete {
			t.Fatal("delete", err)
		}
		call(0, positionEndpoint, nil, 401)
		save(0, write, 401)
	}
}
