package business

import (
	"context"
	"time"

	"github.com/wongyiuming/frontiercloud/internal/store"
)

// ReconcileArchivedRecordings releases only charges backed by a retired
// owner's verified inventory and the Master's own reservation and finalization
// audit. It cannot stage or finish an account deletion, or change pool usage.
func (r *Repository) ReconcileArchivedRecordings(ctx context.Context, master, user string, archived []store.ArchivedRecording) (int64, error) {
	if !nodeIDPattern.MatchString(master) || !nodeIDPattern.MatchString(user) || len(archived) == 0 {
		return 0, store.ErrRecordingUsageMismatch
	}
	var total int64
	err := r.write(ctx, func(q queryer) error {
		n, err := readNode(ctx, q, r.lock())
		if err != nil {
			return err
		}
		if n.ID != master || n.Role != "Master" {
			return store.ErrNodeState
		}
		var used int64
		if err := q.QueryRowContext(ctx, `SELECT used_bytes FROM karaoke_users u
			WHERE user_id=? AND status='deleting'
			  AND EXISTS (SELECT 1 FROM karaoke_audit_log a WHERE a.user_id=u.user_id
			    AND action IN ('account-delete','admin-user-delete') AND result='pending')
			  AND NOT EXISTS (SELECT 1 FROM karaoke_recordings k WHERE k.user_id=u.user_id)`, user).Scan(&used); err != nil {
			return err
		}
		seen := make(map[string]bool)
		for _, item := range archived {
			if seen[item.ID] || !nodeIDPattern.MatchString(item.ID) || !nodeIDPattern.MatchString(item.MemberID) ||
				!nodeHashPattern.MatchString(item.SHA256) || item.Bytes <= 0 || item.Bytes > store.MaxRecordingBytes || item.Bytes > used-total {
				return store.ErrRecordingUsageMismatch
			}
			seen[item.ID] = true
			if err := verifyArchivedCharge(ctx, q, user, item); err != nil {
				return err
			}
			total += item.Bytes
		}
		if total != used {
			return store.ErrRecordingUsageMismatch
		}
		for _, item := range archived {
			if err := r.karaokeAudit(ctx, q, store.KaraokeAudit{
				UserID: user, Action: "recording-archive-reconcile", Result: "success",
				Detail: map[string]any{"recording_id": item.ID, "storage_member_id": item.MemberID, "size_bytes": item.Bytes, "sha256": item.SHA256},
			}); err != nil {
				return err
			}
		}
		_, err = q.ExecContext(ctx, "UPDATE karaoke_users SET used_bytes=used_bytes-?,updated_at=? WHERE user_id=?", total, time.Now().Unix(), user)
		return err
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

func verifyArchivedCharge(ctx context.Context, q queryer, user string, item store.ArchivedRecording) error {
	// Exactly two successful ledger events, in order. A cancellation,
	// deletion, duplicate charge or prior reconciliation invalidates the pair.
	var valid bool
	err := q.QueryRowContext(ctx, `SELECT COUNT(*)=2 AND COALESCE(
		MIN(CASE WHEN action='recording-reserve' AND user_id=? AND json_extract(detail,'$.storage_member_id')=?
		    AND json_extract(detail,'$.size_bytes')=? THEN id END) <
		MAX(CASE WHEN action='recording-finalize' AND user_id=? AND json_extract(detail,'$.sha256')=?
		    AND json_extract(detail,'$.size_bytes')=? THEN id END),0)
		AND NOT EXISTS (SELECT 1 FROM cluster_storage_members WHERE member_id=?)
		AND NOT EXISTS (SELECT 1 FROM karaoke_recordings WHERE recording_id=?)
		FROM karaoke_audit_log WHERE result='success' AND json_extract(detail,'$.recording_id')=?`,
		user, item.MemberID, item.Bytes, user, item.SHA256, item.Bytes, item.MemberID, item.ID, item.ID).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return store.ErrRecordingUsageMismatch
	}
	return nil
}
