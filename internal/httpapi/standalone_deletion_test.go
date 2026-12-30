package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/recording"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func TestStandaloneAccountDeletion(t *testing.T) {
	ctx := t.Context()
	router, db, dir, p := publicFixtureWithUser(t, false, false)
	p.settings.TLSEnabled = true
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	volume, err := recording.New(root, db.Recordings(), db.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	service := p.accounts.service
	accounts := RegisterKaraokeAccounts(router, service, p, nil, p.accounts.resolver)
	manager := recording.NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), p.control, volume)
	RegisterKaraokeRecordings(router, accounts, manager, volume)
	info := karaoke.RequestInfo{IP: "192.0.2.193"}
	password := "Aa8!" + rand.Text()
	encoded, err := karaoke.HashPassword(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	owner := store.KaraokeUser{ID: strings.Repeat("c", 32), Username: "owner", NameKey: "owner", PasswordHash: encoded, Quota: karaoke.DefaultQuota}
	if err = db.Karaoke().RegisterUser(ctx, owner, info.IP, "20261001", store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	flow, _, err := service.StartFlow(ctx, info.IP)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Login(ctx, flow, owner.Username, password, "", "", info); err != nil {
		t.Fatal(err)
	}
	seed, _, err := service.Enrollment(ctx, flow)
	if err != nil {
		t.Fatal(err)
	}
	code := func(at time.Time) string {
		t.Helper()
		v, err := totp.GenerateCode(seed, at)
		if err != nil {
			t.Fatal("generate test proof")
		}
		return v
	}
	verified, err := service.Verify(ctx, flow, code(time.Now()), info)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		const origin = "https://standalone.test"
		r := httptest.NewRequest(method, origin+"/api/v1/karaoke/account"+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.AddCookie(&http.Cookie{Name: "__Host-karaoke_session", Value: verified.Session.Token})
		r.AddCookie(&http.Cookie{Name: "__Host-karaoke_csrf", Value: verified.Session.CSRF})
		r.Header.Set("X-Karaoke-CSRF", verified.Session.CSRF)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/profile", nil); w.Code != 200 {
		t.Fatal("standalone profile", w.Code)
	}
	if _, err = manager.Ticket(ctx, owner, 8, "audio/webm", store.RecordingMetadata{}, store.KaraokeAudit{}); !errors.Is(err, store.ErrNodeState) {
		t.Fatal("standalone issued a recording ticket", err)
	}
	proof, _ := json.Marshal(map[string]string{"current_password": password, "code": code(time.Now().Add(30 * time.Second))})
	if w := request("DELETE", "", proof); w.Code != 200 || w.Body.String() != `{"status":"deleted"}` {
		t.Fatal("standalone deletion did not finish", w.Code, w.Body.String())
	}
	if w := request("GET", "/profile", nil); w.Code != 401 {
		t.Fatal("deleted session accepted", w.Code)
	}
	checkRemoved := func(db *sqlite.Store) {
		t.Helper()
		if user, err := db.Karaoke().UserByID(ctx, owner.ID); err != nil || user != nil {
			t.Fatal("account remained", err)
		}
		if _, err := db.Karaoke().AuthState(ctx, owner.ID); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("credential state remained", err)
		}
	}
	checkRemoved(db)

	// Simulate shutdown after the durable deletion stage, before finalization.
	owner.ID = strings.Repeat("d", 32)
	if err = db.Karaoke().RegisterUser(ctx, owner, info.IP, "20261001", store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	current, err := db.Karaoke().UserByID(ctx, owner.ID)
	if err != nil || current == nil {
		t.Fatal("second account missing", err)
	}
	state, err := db.Karaoke().AuthState(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	state.Factor, state.Seed, state.LastLogin = "bound", "fixture-sealed-seed", 1
	if err = db.Karaoke().UpdateAuth(ctx, *current, state, "", store.KaraokeAudit{Action: "test", Result: "success"}); err != nil {
		t.Fatal(err)
	}
	current.SessionEpoch, current.SessionProof = state.Epoch, "totp"
	if found, err := db.Karaoke().StageUserDeletion(ctx, owner.ID, current, store.KaraokeAudit{Action: "account-delete"}); err != nil || !found {
		t.Fatal("stage interrupted deletion", err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.OpenExisting(ctx, filepath.Join(dir, "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	volume, err = recording.New(root, reopened.Recordings(), reopened.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	retry := recording.NewManager(reopened.Recordings(), reopened.Karaoke(), reopened.Nodes(), reopened.Pool(), nil, volume)
	run, cancel := context.WithTimeout(ctx, 5*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); retry.Run(run) }()
	defer func() { cancel(); <-done }()
	for {
		user, err := reopened.Karaoke().UserByID(run, owner.ID)
		if err != nil {
			t.Fatal("startup did not finish interrupted deletion", err)
		}
		if user == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	checkRemoved(reopened)
}
