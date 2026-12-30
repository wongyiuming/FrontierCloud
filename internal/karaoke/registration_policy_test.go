package karaoke

import (
	"crypto/rand"
	"testing"
)

func TestPublicOptionalEnrollmentDoesNotDowngradeExistingUsers(t *testing.T) {
	a := newAuthFixture(t)
	ctx := t.Context()
	p, err := a.RegistrationPolicy(ctx)
	if err != nil || !p.Require2FA || p.Revision != 0 {
		t.Fatal("missing secure default", err)
	}
	p.Require2FA = false
	if _, err := a.SetRegistrationPolicy(ctx, p, a.info, ""); err == nil {
		t.Fatal("missing administrator accepted")
	}
	p, err = a.SetRegistrationPolicy(ctx, p, a.info, "fixture")
	if err != nil || p.Require2FA {
		t.Fatal("policy update", err)
	}
	if a.login().Step != "bind" {
		t.Fatal("an earlier registration lost its enrollment requirement")
	}
	name := "pw" + hash(rand.Text())[:14]
	signup := a.start()
	id, answer := a.captcha(signup, "register")
	if err := a.Register(ctx, signup, name, a.password, a.password, id, answer, a.info); err != nil {
		t.Fatal(err)
	}
	user, err := a.repo.UserByName(ctx, name)
	if err != nil || user == nil {
		t.Fatal("registration", err)
	}
	a.user = *user
	state, err := a.repo.AuthState(ctx, user.ID)
	if err != nil || state.Factor != "password" || state.LastLogin != 0 || state.Seed != "" {
		t.Fatal("registration produced a login or a factor", err)
	}
	p.Require2FA = true
	if _, err = a.SetRegistrationPolicy(ctx, p, a.info, "fixture"); err != nil {
		t.Fatal(err)
	}
	s, err := a.Login(ctx, a.start(), name, a.password, "", "", a.info)
	if err != nil || s.Token == "" {
		t.Fatal("prior registration lost its password login", err)
	}
	owner, err := a.CurrentUser(ctx, s.Token, s.CSRF, s.CSRF, true, false)
	if err != nil || owner == nil {
		t.Fatal(err)
	}
	if _, err = a.ManageSecurity(ctx, user.ID, "rebind", a.info, "fixture"); err == nil {
		t.Fatal("administrator issued a grant without a binding")
	}
	if _, err = a.Sensitive(ctx, *owner, "recovery-codes", a.password, "", "", "", nil, a.info); err == nil {
		t.Fatal("issued recovery material without a binding")
	}
	info := a.info
	info.SessionScope = SessionScope(s.Token)
	start := func() *Flow {
		f := a.start()
		if _, err := a.Sensitive(ctx, *owner, "rebind", a.password, "", "", "", f, info); err != nil || f.Holder != info.SessionScope {
			t.Fatal("account enrollment did not pin the original session", err)
		}
		return f
	}
	f := start()
	if err = a.Cancel(ctx, f); err != nil {
		t.Fatal(err)
	}
	a.active(s.Token, true)
	f, stale := start(), start()
	_, v := a.enroll(f)
	if !v.Relogin || len(v.Codes) != 8 {
		t.Fatal("voluntary enrollment must require a fresh login")
	}
	a.active(s.Token, false)
	if _, _, err = a.Enrollment(ctx, stale); err == nil {
		t.Fatal("an older password session could still enroll")
	}
	if _, err = a.Sensitive(ctx, *owner, "account-delete", a.password, "", "", "", nil, a.info); err == nil {
		t.Fatal("stale password session could authorize deletion")
	}
	if a.login().Step != "verify" {
		t.Fatal("enrolled account no longer requires its authenticator")
	}
	state, err = a.repo.AuthState(ctx, user.ID)
	if err != nil || state.Factor != "bound" || state.Epoch <= owner.SessionEpoch {
		t.Fatal("binding did not advance the account epoch", err)
	}
	if _, err = a.MusicProgress(ctx, *owner); err == nil {
		t.Fatal("an old session could still access the bookmark")
	}
}
