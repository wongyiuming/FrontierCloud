package business

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

const authColumns = `a.revision,a.epoch,a.factor,a.seed,a.last_step,a.codes,a.grant_digest,a.grant_until,
	a.last_login,a.password_changed,a.failures,a.failed_at,a.locked_until,
	EXISTS(SELECT 1 FROM password_accounts p WHERE p.user_id=a.user_id)`

func validAuthState(v store.AuthState) bool {
	if v.Revision < 1 || v.Epoch < 1 || v.LastLogin < 0 {
		return false
	}
	switch v.Factor {
	case "password", "unbound":
		return (v.Factor == "password" || v.LastLogin == 0) && v.Seed == "" && v.LastStep == 0 &&
			v.Codes == "[]" && v.GrantDigest == "" && v.GrantUntil == 0
	case "bound", "recovering":
		return v.Seed != "" && json.Valid([]byte(v.Codes))
	}
	return false
}

func scanAuthState(row rowScanner, leading ...any) (store.AuthState, error) {
	var v store.AuthState
	var eligible bool
	err := row.Scan(append(leading, &v.Revision, &v.Epoch, &v.Factor, &v.Seed, &v.LastStep, &v.Codes, &v.GrantDigest, &v.GrantUntil,
		&v.LastLogin, &v.PasswordChanged, &v.Failures, &v.FailedAt, &v.LockedUntil, &eligible)...)
	if err != nil {
		return v, err
	}
	// Never infer eligibility from an empty or partially restored binding.
	if eligible && v.Factor == "unbound" {
		v.Factor = "password"
	} else if eligible || v.Factor == "password" {
		return store.AuthState{}, errors.New("invalid public account enrollment")
	}
	if !validAuthState(v) {
		return store.AuthState{}, errors.New("invalid public account authentication state")
	}
	return v, nil
}

func (r *Repository) AuthState(ctx context.Context, id string) (store.AuthState, error) {
	return scanAuthState(r.db.QueryRowContext(ctx, "SELECT "+authColumns+" FROM public_auth a WHERE a.user_id=?", id))
}

func (r *Repository) HasFactors(ctx context.Context) (bool, error) {
	var present bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM public_auth WHERE factor <> 'unbound')").Scan(&present)
	return present, err
}

// Serialize every credential transition with the account, a single-use
// authenticator step and the audit event. Recording quota updates do not
// participate in the credential revision.
func (r *Repository) UpdateAuth(ctx context.Context, user store.KaraokeUser, v store.AuthState, password string, audit store.KaraokeAudit) error {
	return r.write(ctx, func(q queryer) error {
		if err := r.identityAuthority(ctx, q); err != nil {
			return err
		}
		var status, hash string
		current, err := scanAuthState(q.QueryRowContext(ctx, `SELECT u.status,u.password_hash,`+authColumns+`
			FROM karaoke_users u JOIN public_auth a ON a.user_id=u.user_id WHERE u.user_id=?`+r.lock(), user.ID), &status, &hash)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrUserMissing
		}
		if err != nil {
			return err
		}
		if status != user.Status || hash != user.PasswordHash || (status != "active" && !(status == "banned" && audit.Action == "admin-user-unlock")) {
			return store.ErrAccountConflict
		}
		if !validAuthState(v) || v.Epoch < current.Epoch || v.Revision != current.Revision {
			return store.ErrAccountConflict
		}
		// Only registration can grant password access. Enrollment consumes
		// the grant and invalidates every session that depended on it.
		if v.Factor != current.Factor {
			if v.Factor == "password" || v.Factor == "unbound" {
				return store.ErrAccountConflict
			}
			if current.Factor == "password" {
				if v.Factor != "bound" || v.Epoch == current.Epoch {
					return store.ErrAccountConflict
				}
				if _, err := q.ExecContext(ctx, "DELETE FROM password_accounts WHERE user_id=?", user.ID); err != nil {
					return err
				}
			}
		}
		factor := v.Factor
		if factor == "password" {
			factor = "unbound"
		}
		change, err := q.ExecContext(ctx, "UPDATE public_auth SET revision=revision+1,epoch=?,factor=?,seed=?,last_step=?,codes=?,grant_digest=?,grant_until=?,last_login=?,password_changed=?,failures=?,failed_at=?,locked_until=? WHERE user_id=? AND revision=?",
			v.Epoch, factor, v.Seed, v.LastStep, v.Codes, v.GrantDigest, v.GrantUntil, v.LastLogin, v.PasswordChanged, v.Failures, v.FailedAt, v.LockedUntil, user.ID, v.Revision)
		if err != nil {
			return err
		}
		n, err := change.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return store.ErrAccountConflict
		}
		if password != "" {
			if _, err = q.ExecContext(ctx, "UPDATE karaoke_users SET password_hash=?,updated_at=? WHERE user_id=?", password, time.Now().Unix(), user.ID); err != nil {
				return err
			}
		}
		audit.UserID = user.ID
		return r.karaokeAudit(ctx, q, audit)
	})
}

func (r *Repository) AccountEvents(ctx context.Context, id string) ([]store.AccountEvent, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT action,result,created_at,COALESCE(request_id,''),detail FROM karaoke_audit_log WHERE user_id=? ORDER BY created_at DESC,id DESC LIMIT 50", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []store.AccountEvent{}
	for rows.Next() {
		var entry store.AccountEvent
		var ts int64
		var raw []byte
		if err := rows.Scan(&entry.Action, &entry.Result, &ts, &entry.RequestID, &raw); err != nil {
			return nil, err
		}
		var fields struct{ Reason, Actor string }
		if json.Unmarshal(raw, &fields) == nil {
			entry.Reason, entry.Actor = fields.Reason, fields.Actor
		}
		entry.CreatedAt = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		events = append(events, entry)
	}
	return events, rows.Err()
}
