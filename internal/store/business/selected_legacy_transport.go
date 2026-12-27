package business

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// Called in the reservation transaction after identity and before member locks.
// An absent ingress row is the established Master-only deployment default.
func (r *Repository) legacySelectedIngress(ctx context.Context, q queryer, identity store.NodeIdentity, lock string) (store.PublicIngress, error) {
	var ingress store.PublicIngress
	err := q.QueryRowContext(ctx, "SELECT node_id,public_origin,generation FROM public_ingress_config WHERE singleton=1"+lock).Scan(&ingress.NodeID, &ingress.PublicOrigin, &ingress.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		return store.PublicIngress{NodeID: identity.ID}, nil
	}
	if err != nil {
		return ingress, err
	}
	if !nodeIDPattern.MatchString(ingress.NodeID) || !validPublicOrigin(ingress.PublicOrigin) || ingress.Generation < 1 {
		return ingress, store.ErrNodeState
	}
	return ingress, nil
}

// Use the same heartbeat for liveness and operation selection. Disabled
// storage-v2 excludes media writes, not the peer's other operations.
func uploadPeer(ctx context.Context, q queryer, id, lock string, now int64) (store.Relationship, bool, error) {
	rel, err := scanRelation(q.QueryRowContext(ctx, "SELECT "+relationColumns+" FROM node_relationships WHERE relationship_id=?"+lock, id))
	if err != nil || rel.State != "active" || rel.Status != "online" || rel.LastHeartbeat <= 0 || now < rel.LastHeartbeat || now-rel.LastHeartbeat >= 120 {
		return rel, false, err
	}
	_, err = protocol.NegotiateCapabilities(rel.Summary, "storage-v2")
	return rel, err == nil, nil
}

// Upload capabilities address the paired control origin. Reject mismatches
// between the transport policy and the selected member.
func (r *Repository) checkLegacySelectedTransport(ctx context.Context, q queryer, identity store.NodeIdentity, ingress store.PublicIngress, member store.StorageMember, lock string, now int64) error {
	policy, err := r.nativeTransport(ctx, q, identity, ingress, member.ID, lock)
	if err != nil {
		return err
	}
	if member.Kind == "MasterLocal" && member.ID == identity.ID && member.Transport == "Local" {
		return nil
	}
	if policy.LegacyTransport != member.Transport {
		return nodeConflict("selected node relationship and storage transport disagree")
	}
	if member.RelationshipID == nil {
		return store.ErrNodeState
	}
	rel, ready, err := uploadPeer(ctx, q, *member.RelationshipID, lock, now)
	if err != nil {
		return err
	}
	if !ready || rel.Protocol != protocol.Version || len(rel.Credential) == 0 {
		return store.ErrNodeState
	}
	if policy.Revision == 0 {
		if ingress.NodeID == identity.ID {
			return nil
		}
		return nodeConflict("peer ingress uploads require an applied native transport policy")
	}
	if policy.State != "applied" || policy.AppliedTransport != member.Transport || policy.ConfiguredTransport != member.Transport {
		return nodeConflict("selected node transport requires the versioned upload protocol")
	}
	if member.Transport == "Direct" && policy.AppliedOrigin != rel.Endpoint {
		return nodeConflict("selected node resource origin requires the versioned upload protocol")
	}
	return nil
}

// LegacySelectedUploadReady is a read-only UI observation. Only the checks in
// the reservation's write transaction authorize storage capacity or a ticket.
func (r *Repository) LegacySelectedUploadReady(ctx context.Context, memberID string) error {
	identity, err := r.ReadIdentity(ctx)
	if err != nil {
		return err
	}
	if identity.Role != "Master" || !nodeIDPattern.MatchString(memberID) {
		return store.ErrNodeState
	}
	ingress, err := r.legacySelectedIngress(ctx, r.db, identity, "")
	if err != nil {
		return err
	}
	member, err := scanMember(r.db.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM cluster_storage_members WHERE member_id=?", memberID))
	if err != nil {
		return err
	}
	return r.checkLegacySelectedTransport(ctx, r.db, identity, ingress, member, "", time.Now().Unix())
}
