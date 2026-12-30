package business

import (
	"context"
	"database/sql"
	"errors"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (r *Repository) registrationPolicy(ctx context.Context, q queryer) (store.RegistrationPolicy, error) {
	var p store.RegistrationPolicy
	if err := r.identityAuthority(ctx, q); err != nil {
		return p, err
	}
	err := q.QueryRowContext(ctx, "SELECT require_2fa,revision FROM registration_policy WHERE id=1").Scan(&p.Require2FA, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return store.RegistrationPolicy{Require2FA: true}, nil
	}
	return p, err
}

func (r *Repository) RegistrationPolicy(ctx context.Context) (store.RegistrationPolicy, error) {
	return r.registrationPolicy(ctx, r.db)
}

func (r *Repository) SetRegistrationPolicy(ctx context.Context, p store.RegistrationPolicy, a store.KaraokeAudit) (store.RegistrationPolicy, error) {
	// BEGIN IMMEDIATE orders this change with registrations and other administrators.
	err := r.writeTx(ctx, false, func(q queryer) error {
		current, err := r.registrationPolicy(ctx, q)
		if err != nil {
			return err
		}
		if p.Revision != current.Revision {
			return store.ErrAccountConflict
		}
		p.Revision++
		if _, err = q.ExecContext(ctx, `INSERT INTO registration_policy(id,require_2fa,revision) VALUES (1,?,?)
			ON CONFLICT(id) DO UPDATE SET require_2fa=excluded.require_2fa, revision=excluded.revision`, p.Require2FA, p.Revision); err != nil {
			return err
		}
		a.UserID, a.Action, a.Result = "", "admin-registration-policy", "success"
		detail := map[string]any{"require_2fa": p.Require2FA, "revision": p.Revision}
		if actor, ok := a.Detail["actor"]; ok {
			detail["actor"] = actor
		}
		a.Detail = detail
		return r.karaokeAudit(ctx, q, a)
	})
	if err != nil {
		return store.RegistrationPolicy{}, err
	}
	return p, nil
}
