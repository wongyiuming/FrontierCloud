package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAdminRegistrationPolicy(t *testing.T) {
	const endpoint = "/api/v1/media/admin/site/registration-policy"
	const optional = `{"require_2fa":false,"revision":0}`
	const mandatory = `{"require_2fa":true,"revision":1}`
	run := func(role string) *adminHTTPFixture {
		t.Helper()
		f := newAdminHTTP(t, role)
		RegisterKaraokeAccounts(f.router, f.public.accounts.service, f.public, f.admin, f.public.accounts.resolver)
		return f
	}
	for _, role := range []string{"Standalone", "Follower"} {
		f := run(role)
		if got := f.call("GET", endpoint, "", true, false, true).Code; got != 409 {
			t.Fatalf("read on %s: got %d", role, got)
		}
		if got := f.call("POST", endpoint, optional, true, true, true).Code; got != 409 {
			t.Fatalf("write on %s: got %d", role, got)
		}
	}
	f := run("Master")
	for _, tc := range []struct {
		method, body                string
		authenticated, csrf, secure bool
		want                        int
	}{
		{"GET", "", false, false, true, 401},
		{"POST", optional, false, false, true, 401},
		{"POST", optional, true, true, false, 426},
		{"POST", optional, true, false, true, 403},
		{"POST", `{"revision":0}`, true, true, true, 422},
		{"POST", `{"require_2fa":null,"revision":0}`, true, true, true, 422},
		{"POST", `{"require_2fa":false}`, true, true, true, 422},
		{"POST", `{"require_2fa":false,"revision":-1}`, true, true, true, 422},
		{"POST", `{"require_2fa":false,"revision":0,"actor":"test"}`, true, true, true, 422},
	} {
		if got := f.call(tc.method, endpoint, tc.body, tc.authenticated, tc.csrf, tc.secure).Code; got != tc.want {
			t.Fatalf("%s %q: got %d want %d", tc.method, tc.body, got, tc.want)
		}
	}
	check := func(method, body string, required bool, revision float64) {
		t.Helper()
		w := f.call(method, endpoint, body, true, true, true)
		var response map[string]any
		if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") ||
			json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response) != 2 ||
			response["require_2fa"] != required || response["revision"] != revision {
			t.Fatalf("%s: got %d %v, want required=%t revision=%v", method, w.Code, response, required, revision)
		}
	}
	check("GET", "", true, 0)
	check("POST", optional, false, 1)
	if got := f.call("POST", endpoint, optional, true, true, true).Code; got != 409 {
		t.Fatalf("stale revision accepted: %d", got)
	}
	check("GET", "", false, 1)
	check("POST", mandatory, true, 2)
	check("GET", "", true, 2)
	var audited int
	err := f.db.Database().QueryRow(`SELECT COUNT(*) FROM karaoke_audit_log
		WHERE action='admin-registration-policy' AND result='success'
		AND length(json_extract(detail,'$.actor'))=16`).Scan(&audited)
	if err != nil || audited != 2 {
		t.Fatalf("policy audit entries: %d, err=%v", audited, err)
	}
}
