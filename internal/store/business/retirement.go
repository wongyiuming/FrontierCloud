package business

import (
	"context"
	"database/sql"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"time"
)

type retirementQuery struct {
	code, from, id, next string
	args                 []any
}

// The ledger is a read-only diagnostic snapshot. Empty SQL is not proof of
// empty disks, satisfied retention, expired capabilities or safe revocation.
func (r *Repository) RetirementLedger(ctx context.Context, relationship, member string) (store.RetirementLedger, error) {
	result := store.RetirementLedger{MemberID: member, RelationshipID: relationship, RequiresPhysicalVerification: true, Blockers: []store.RetirementBlocker{}}
	if !nodeIDPattern.MatchString(relationship) || !nodeIDPattern.MatchString(member) {
		return result, store.ErrNodeState
	}
	tx, e := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	result, e = r.retirementLedger(ctx, tx, relationship, member)
	if e != nil {
		return result, e
	}
	if e = tx.Commit(); e != nil {
		return result, e
	}
	return result, nil
}

func (r *Repository) retirementLedger(ctx context.Context, q queryer, relationship, member string) (store.RetirementLedger, error) {
	result := store.RetirementLedger{MemberID: member, RelationshipID: relationship, RequiresPhysicalVerification: true, Blockers: []store.RetirementBlocker{}}
	var e error
	var node, role, peer, direction, state string
	var protocol int
	if e = q.QueryRowContext(ctx, "SELECT node_id,role FROM node_identity WHERE singleton=1").Scan(&node, &role); e != nil {
		return result, e
	}
	if e = q.QueryRowContext(ctx, "SELECT peer_id,direction,state,protocol FROM node_relationships WHERE relationship_id=?", relationship).Scan(&peer, &direction, &state, &protocol); e != nil {
		return result, e
	}
	if (state != "active" && state != "retiring") || protocol != 2 || role == "Master" && (member == node || member != peer || direction != "downstream") || role == "Follower" && (member != node || direction != "upstream") || role != "Master" && role != "Follower" {
		return result, store.ErrNodeState
	}
	now := time.Now().Unix()
	result.Role = role
	result.CheckedAt = now
	checks := []retirementQuery{
		{"worker_jobs", "cluster_worker_jobs WHERE (member_id=? OR media_id IN (SELECT media_id FROM global_media_objects WHERE storage_member_id=?) OR ((member_id IS NULL OR member_id='') AND (media_id IS NULL OR media_id='' OR NOT EXISTS (SELECT 1 FROM global_media_objects g WHERE g.media_id=cluster_worker_jobs.media_id)))) AND (state<>'complete' OR lease_expires_at>?)", "job_id", "finish_or_reconcile_worker_jobs", []any{member, member, now}},
		{"recordings", "karaoke_recordings WHERE storage_member_id=? AND state<>'deleted'", "recording_id", "resolve_recordings", []any{member}},
		{"uploads", "cluster_upload_sessions WHERE storage_member_id=? AND state NOT IN ('complete','cancelled')", "upload_id", "finish_or_cancel_uploads", []any{member}},
		{"storage_accounting", "cluster_storage_members WHERE member_id=? AND (used_bytes<>0 OR reserved_bytes<>0)", "member_id", "reconcile_used_and_reserved_bytes", []any{member}},
	}
	if role == "Follower" {
		checks = append(checks,
			retirementQuery{"managed_media", "media_objects WHERE object_kind IN ('audio','video')", "media_id", "resolve_media", nil},
			retirementQuery{"file_transactions", "media_delete_operations WHERE state<>'rename_done'", "operation_id", "finish_native_file_recovery", nil})
	} else {
		checks = append(checks,
			retirementQuery{"managed_media", "global_media_objects WHERE storage_member_id=? AND state<>'deleted'", "media_id", "resolve_media", []any{member}},
			retirementQuery{"node_offline", "cluster_storage_members WHERE member_id=? AND health<>'online'", "member_id", "restore_connectivity_for_final_reconciliation", []any{member}})
	}
	for _, check := range checks {
		var count int64
		if e = q.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+check.from, check.args...).Scan(&count); e != nil {
			return result, e
		}
		if count == 0 {
			continue
		}
		block := store.RetirementBlocker{Code: check.code, Count: count, SampleIDs: []string{}, NextStep: check.next}
		rows, e := q.QueryContext(ctx, "SELECT "+check.id+" FROM "+check.from+" ORDER BY "+check.id+" LIMIT 8", check.args...)
		if e != nil {
			return result, e
		}
		for rows.Next() {
			var id string
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return result, e
			}
			if len(id) > 128 {
				rows.Close()
				return result, store.ErrNodeState
			}
			block.SampleIDs = append(block.SampleIDs, id)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return result, e
		}
		result.Blockers = append(result.Blockers, block)
	}
	if role == "Master" {
		blockers, e := retirementMasterFileTransactions(ctx, q, node, member)
		if e != nil {
			return result, e
		}
		result.Blockers = append(result.Blockers, blockers...)
	}
	result.DatabaseClear = len(result.Blockers) == 0
	return result, nil
}
