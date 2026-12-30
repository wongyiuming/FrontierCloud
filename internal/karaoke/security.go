package karaoke

import (
	"context"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (s *Service) LogoutAll(ctx context.Context, user store.KaraokeUser, info RequestInfo) error {
	v, err := s.repo.AuthState(ctx, user.ID)
	if err != nil {
		return unavailable()
	}
	v.Epoch++
	v.GrantDigest, v.GrantUntil = "", 0
	return publicError(s.repo.UpdateAuth(ctx, user, v, "", audit(info, "logout-all", "success")))
}

// Sensitive verifies the current password and, for enrolled accounts, one
// fresh authenticator step against the revision authorizing the change.
func (s *Service) Sensitive(ctx context.Context, user store.KaraokeUser, action, current, code, next, confirm string, f *Flow, info RequestInfo) ([]string, error) {
	if err := s.admit(ctx, "password", info.IP, user.ID); err != nil {
		return nil, err
	}
	state, err := s.repo.AuthState(ctx, user.ID)
	if err != nil {
		return nil, unavailable()
	}
	passwordOnly := state.Factor == "password"
	if (!passwordOnly && state.Factor != "bound") || state.Epoch != user.SessionEpoch {
		return nil, invalidChallenge()
	}
	if err = admitState(state); err != nil {
		return nil, err
	}
	if action == "password" {
		if next != confirm {
			return nil, &Error{Status: 400, Detail: "两次输入的密码不一致"}
		}
		if err = ValidatePassword(next); err != nil {
			return nil, &Error{Status: 400, Detail: err.Error()}
		}
	}
	valid, err := VerifyPassword(ctx, current, user.PasswordHash)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if passwordOnly {
		if action == "recovery-codes" {
			return nil, &Error{Status: 409, Detail: "请先启用两步验证"}
		}
	} else {
		secret, err := s.openFactor(ctx, user.ID, state.Seed)
		if err != nil {
			return nil, err
		}
		counter, ok := acceptedStep(secret, code, now, state.LastStep)
		valid = valid && ok
		state.LastStep = counter
	}
	if !valid {
		if err = s.failedProof(ctx, user, info, action); err != nil {
			return nil, err
		}
		if passwordOnly {
			return nil, &Error{Status: 400, Detail: "当前密码不正确"}
		}
		return nil, badProof()
	}
	state.Failures, state.FailedAt, state.LockedUntil = 0, 0, 0
	var encoded string
	var codes []string
	switch action {
	case "password":
		encoded, err = newPassword(ctx, next, confirm)
		if err != nil {
			return nil, err
		}
		state.PasswordChanged = now.Unix()
		state.Epoch++
		state.GrantDigest, state.GrantUntil = "", 0
	case "recovery-codes":
		codes, err = generateCodes(user.ID, &state)
		if err != nil {
			return nil, err
		}
	case "rebind":
		if f == nil || f.Step != "login" || info.SessionScope == "" {
			return nil, invalidChallenge()
		}
	case "account-delete":
	default:
		return nil, invalidChallenge()
	}
	if err = s.repo.UpdateAuth(ctx, user, state, encoded, audit(info, action+"-authorize", "success")); err != nil {
		return nil, publicError(err)
	}
	if action == "rebind" {
		f.Holder = info.SessionScope
		return nil, s.begin(ctx, f, user, state, "rebind", "")
	}
	return codes, nil
}

func (s *Service) AccountEvents(ctx context.Context, id string) ([]store.AccountEvent, error) {
	if err := s.RequireMaster(ctx); err != nil {
		return nil, err
	}
	if !challengeID.MatchString(id) {
		return nil, publicError(store.ErrUserMissing)
	}
	return s.repo.AccountEvents(ctx, id)
}

func (s *Service) ManageSecurity(ctx context.Context, id, action string, info RequestInfo, actor string) (string, error) {
	if err := s.RequireMaster(ctx); err != nil {
		return "", err
	}
	if actor == "" || info.Reason == "" || action == "rebind" && !info.OwnershipVerified {
		return "", publicError(store.ErrAccountConflict)
	}
	user, err := s.repo.UserByID(ctx, id)
	if err != nil {
		return "", err
	}
	if user == nil {
		return "", publicError(store.ErrUserMissing)
	}
	v, err := s.repo.AuthState(ctx, id)
	if err != nil {
		return "", unavailable()
	}
	a := audit(info, "admin-user-"+action, "success")
	a.Detail = map[string]any{"actor": hash(actor)[:16], "reason": info.Reason}
	var grant string
	switch action {
	case "unlock":
		v.Failures, v.FailedAt, v.LockedUntil = 0, 0, 0
	case "revoke":
		v.Epoch++
		v.GrantDigest, v.GrantUntil = "", 0
	case "rebind":
		if v.Factor != "bound" && v.Factor != "recovering" {
			return "", publicError(store.ErrAccountConflict)
		}
		if _, err = s.openFactor(ctx, id, v.Seed); err != nil {
			return "", err
		}
		grant, err = randomToken(24)
		if err != nil {
			return "", err
		}
		v.Epoch++
		v.Factor = "recovering"
		v.GrantDigest = hash("assist:" + id + ":" + grant)
		v.GrantUntil = time.Now().Add(5 * time.Minute).Unix()
	default:
		return "", publicError(store.ErrAccountConflict)
	}
	if err = s.repo.UpdateAuth(ctx, *user, v, "", a); err != nil {
		return "", publicError(err)
	}
	return grant, nil
}

// Account mutation successes are recorded by the same transaction that
// changes the account. Record rejected operations without their payload.
func (s *Service) RejectedAction(ctx context.Context, id, action string, info RequestInfo, actor string) error {
	if err := s.RequireMaster(ctx); err != nil {
		return err
	}
	if actor == "" || !challengeID.MatchString(id) {
		return nil
	}
	event := audit(info, "admin-user-"+action, "failure")
	event.UserID = id
	event.Detail = map[string]any{"actor": hash(actor)[:16], "reason": info.Reason}
	return s.repo.AccountAudit(ctx, event)
}
