package business

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (r *Repository) AuthState(ctx context.Context, id string) (v store.AuthState, err error) {
	err = r.db.QueryRowContext(ctx, "SELECT revision,epoch,factor,seed,last_step,codes,grant_digest,grant_until,last_login,password_changed,failures,failed_at,locked_until FROM public_auth WHERE user_id=?", id).
		Scan(&v.Revision, &v.Epoch, &v.Factor, &v.Seed, &v.LastStep, &v.Codes, &v.GrantDigest, &v.GrantUntil, &v.LastLogin, &v.PasswordChanged, &v.Failures, &v.FailedAt, &v.LockedUntil)
		// Never treat a damaged or partially restored binding as permission to enroll.
	inconsistent := v.Factor == "unbound" && (v.LastLogin != 0 || v.LastStep != 0 || v.Codes != "[]" || v.GrantDigest != "" || v.GrantUntil != 0)
	if err == nil && (inconsistent || v.Epoch < 1 || v.Revision < 1 || (v.Factor == "unbound") != (v.Seed == "") || !json.Valid([]byte(v.Codes))) {
		err = errors.New("invalid public account authentication state")
	}
	return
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
		current, err := scanUser(q.QueryRowContext(ctx, "SELECT "+userColumns+" FROM karaoke_users WHERE user_id=?"+r.lock(), user.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrUserMissing
		}
		if err != nil {
			return err
		}
		if current.Status != user.Status || current.PasswordHash != user.PasswordHash || (current.Status != "active" && !(current.Status == "banned" && audit.Action == "admin-user-unlock")) {
			return store.ErrAccountConflict
		}
		change, err := q.ExecContext(ctx, "UPDATE public_auth SET revision=revision+1,epoch=?,factor=?,seed=?,last_step=?,codes=?,grant_digest=?,grant_until=?,last_login=?,password_changed=?,failures=?,failed_at=?,locked_until=? WHERE user_id=? AND revision=?",
			v.Epoch, v.Factor, v.Seed, v.LastStep, v.Codes, v.GrantDigest, v.GrantUntil, v.LastLogin, v.PasswordChanged, v.Failures, v.FailedAt, v.LockedUntil, user.ID, v.Revision)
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
