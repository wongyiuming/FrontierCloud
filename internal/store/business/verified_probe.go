package business

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// RecordVerifiedProbe is called only after node authentication and session proof.
// A retried commit is successful only when every observed field is identical.
func (r *Repository) RecordVerifiedProbe(ctx context.Context, id, node string, client netip.Addr, source netip.AddrPort, observed time.Time) error {
	token, err := hex.DecodeString(id)
	if err != nil || len(token) != 32 || !nodeIDPattern.MatchString(node) || !client.IsValid() || !source.IsValid() || source.Port() == 0 || observed.IsZero() {
		return store.ErrPolicy
	}
	for _, addr := range []netip.Addr{client, source.Addr()} {
		if addr.Zone() != "" || addr.Unmap().IsUnspecified() || addr.Unmap().IsMulticast() {
			return store.ErrPolicy
		}
	}
	key := sha256.Sum256(token)
	clientIP, udpIP, when := client.Unmap().String(), source.Addr().Unmap().String(), timestamp(observed)
	return r.write(ctx, func(q queryer) error {
		result, err := q.ExecContext(ctx, "INSERT INTO webrtc_verified_observations(probe_digest,client_ip,node_id,udp_ip,udp_port,observed_at) VALUES(?,?,?,?,?,?) ON CONFLICT(probe_digest) DO NOTHING", key[:], clientIP, node, udpIP, source.Port(), when)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if inserted == 1 {
			_, err = q.ExecContext(ctx, "INSERT INTO webrtc_verified_summary(client_ip,webrtc_ip,node_id,observation_count,first_seen,last_seen) VALUES(?,?,?,1,?,?) ON CONFLICT(client_ip,webrtc_ip,node_id) DO UPDATE SET observation_count=observation_count+1, first_seen=MIN(first_seen,excluded.first_seen), last_seen=MAX(last_seen,excluded.last_seen)", clientIP, udpIP, node, when, when)
			return err
		}
		var same bool
		if err := q.QueryRowContext(ctx, "SELECT client_ip=? AND node_id=? AND udp_ip=? AND udp_port=? AND observed_at=? FROM webrtc_verified_observations WHERE probe_digest=?", clientIP, node, udpIP, source.Port(), when, key[:]).Scan(&same); err != nil {
			return err
		}
		if !same {
			return store.ErrPolicy
		}
		return nil
	})
}

// RecordClientEvidenceAttempt retains the HTTP peer and timing only. Values
// supplied as supposed server evidence may be arbitrary and are discarded.
func (r *Repository) RecordClientEvidenceAttempt(ctx context.Context, peer netip.Addr) error {
	peer = peer.Unmap()
	if !peer.IsValid() || peer.Zone() != "" || peer.IsUnspecified() || peer.IsMulticast() {
		return store.ErrPolicy
	}
	return r.write(ctx, func(q queryer) error {
		now := timestamp(time.Now())
		_, err := q.ExecContext(ctx, "INSERT INTO webrtc_client_evidence_attempts(client_ip,first_seen,last_seen,sampled_count) VALUES(?,?,?,1) ON CONFLICT(client_ip) DO UPDATE SET last_seen=MAX(last_seen,excluded.last_seen),sampled_count=sampled_count+1", peer.String(), now, now)
		return err
	})
}
