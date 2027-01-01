package business

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wongyiuming/frontiercloud/internal/store"
)

func (r *Repository) StageUserDeletion(ctx context.Context, id string, expected *store.KaraokeUser, a store.KaraokeAudit) (found bool, err error) {
	if !nodeIDPattern.MatchString(id) {
		return false, store.ErrUserMissing
	}
	err = r.write(ctx, func(q queryer) error {
		if err := r.identityAuthority(ctx, q); err != nil {
			return err
		}
		v, err := scanUser(q.QueryRowContext(ctx, "SELECT "+userColumns+" FROM karaoke_users WHERE user_id=?"+r.lock(), id))
		if errors.Is(err, sql.ErrNoRows) {
			found = false
			return nil
		}
		if err != nil {
			return err
		}
		// The owner may have changed their password or been banned between
		// session verification and this transaction. Validate the same account
		// before staging either the user or any of their private recordings.
		if expected == nil {
			if a.Action != "admin-user-delete" {
				return store.ErrAccountConflict
			}
		} else if expected.ID != v.ID || expected.CreatedAt != v.CreatedAt || expected.PasswordHash != v.PasswordHash || expected.Status != "active" || v.Status != "active" {
			return store.ErrAccountConflict
		}
		found = true
		if v.Status == "deleting" {
			return nil
		}
		// A password match alone does not identify the factor generation.
		// Consume the owner's authenticated epoch in the same transaction
		// that stages the account and recordings. Admin actions use their
		// independent authority and have no public session.
		stmt := "UPDATE public_auth SET revision=revision+1,epoch=epoch+1,grant_digest='',grant_until=0 WHERE user_id=?"
		args := []any{id}
		if expected != nil {
			auth, err := scanAuthState(q.QueryRowContext(ctx, "SELECT "+authColumns+" FROM public_auth a WHERE a.user_id=?", id))
			if err != nil {
				return err
			}
			if expected.SessionProof == "" || expected.SessionProof != auth.SessionProof() {
				return store.ErrAccountConflict
			}
			stmt += " AND epoch=?"
			args = append(args, expected.SessionEpoch)
		}
		change, err := q.ExecContext(ctx, stmt, args...)
		if err != nil {
			return err
		}
		changed, err := change.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return store.ErrAccountConflict
		}
		// Forget the private bookmark at acceptance, even if a remote
		// recording prevents final account cleanup for an extended period.
		if _, err = q.ExecContext(ctx, "DELETE FROM music_progress WHERE user_id=?", id); err != nil {
			return err
		}
		now := time.Now().Unix()
		if _, err := q.ExecContext(ctx, "UPDATE karaoke_users SET status='deleting',updated_at=? WHERE user_id=?", now, id); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, "UPDATE karaoke_recordings SET state='deleting',updated_at=? WHERE user_id=? AND state IN ('pending','ready')", now, id); err != nil {
			return err
		}
		a.UserID, a.Result = id, "pending"
		return r.karaokeAudit(ctx, q, a)
	})
	return
}
func (r *Repository) FinishUserDeletion(ctx context.Context, id string, a store.KaraokeAudit) (complete bool, err error) {
	err = r.write(ctx, func(q queryer) error {
		complete = false
		if err := r.identityAuthority(ctx, q); err != nil {
			return err
		}
		v, err := scanUser(q.QueryRowContext(ctx, "SELECT "+userColumns+" FROM karaoke_users WHERE user_id=?"+r.lock(), id))
		if errors.Is(err, sql.ErrNoRows) {
			complete = true
			return nil
		}
		if err != nil {
			return err
		}
		if v.Status != "deleting" {
			return store.ErrAccountConflict
		}
		var count int
		if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM karaoke_recordings WHERE user_id=?", id).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			_, err = q.ExecContext(ctx, "UPDATE karaoke_users SET updated_at=? WHERE user_id=?", time.Now().Unix(), id)
			return err
		}
		if v.Used != 0 {
			return store.ErrRecordingUsageMismatch
		}
		a.UserID, a.Result = id, "success"
		if err := r.karaokeAudit(ctx, q, a); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM public_auth WHERE user_id=?", id); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM karaoke_users WHERE user_id=?", id); err != nil {
			return err
		}
		complete = true
		return nil
	})
	return
}
func (r *Repository) DeletingUsers(ctx context.Context, limit int) ([]string, error) {
	n, err := r.ReadIdentity(ctx)
	if err != nil {
		return nil, err
	}
	if n.Role != "Master" && n.Role != "Standalone" {
		return nil, nil
	}
	if limit < 1 || limit > 500 {
		limit = 20
	}
	// Recording cleanup runs independently and releases usage when it commits.
	// Charged accounts cannot be finalized. Leave them out of the bounded
	// batch until cleanup or reconciliation releases the last charge.
	rows, err := r.db.QueryContext(ctx, "SELECT user_id FROM karaoke_users WHERE status='deleting' AND used_bytes=0 ORDER BY updated_at,user_id LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
