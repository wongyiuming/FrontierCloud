package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

const HostPolicyPath = "/internal/v1/host-ip-policy"

func (s *Service) SignHostPolicy(ctx context.Context, r store.Relationship, challenge, snapshot, known string, generation int64) (Envelope, error) {
	identity, err := s.repo.ReadIdentity(ctx)
	if err != nil || identity.Role != "Master" || !ValidIdentifier(challenge) || generation < 0 || len(snapshot) > 1<<20 {
		return Envelope{}, ErrCapability
	}
	current, err := s.repo.Relationship(ctx, r.ID)
	if err != nil || current.Direction != "downstream" || current.State != "active" || current.Protocol != protocol.Version || opaqueRelationshipBinding(current) != opaqueRelationshipBinding(r) {
		return Envelope{}, ErrCapability
	}
	payload := map[string]any{"kind": "host-ip-policy-v1", "master_id": identity.ID, "owner_id": r.PeerID, "relationship_id": r.ID, "nonce": challenge, "generation": generation}
	// Include the port rules as well as bans. Port edits need not advance
	// the SQL generation and a restored installation can reuse a generation.
	if known != "" && known == policyDigest(snapshot) {
		payload["unchanged_sha256"] = known
	} else {
		payload["snapshot"] = snapshot
	}
	return s.identity.signed(identity, payload)
}

func policyDigest(snapshot string) string {
	sum := sha256.Sum256([]byte(snapshot))
	return hex.EncodeToString(sum[:])
}

func (s *Service) FetchHostPolicy(ctx context.Context, previous string) (string, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	r, err := s.DiagnosticUpstream(ctx)
	if err != nil || r == nil || r.Protocol != protocol.Version {
		return "", 0, ErrCapability
	}
	challenge, err := randomNodeID()
	if err != nil {
		return "", 0, err
	}
	request := map[string]any{"challenge": challenge}
	var known string
	if previous != "" {
		known = policyDigest(previous)
		request["known_sha256"] = known
	}
	response, err := s.Call(ctx, *r, HostPolicyPath, request)
	if err != nil {
		return "", 0, err
	}
	signed, err := envelope(response)
	if err != nil || protocol.Verify(r.PublicKey, signed.Payload, signed.Signature) != nil {
		return "", 0, ErrCapability
	}
	p := signed.Payload
	id, err := s.repo.ReadIdentity(ctx)
	generation, ok := intField(p, "generation")
	snapshot := textField(p, "snapshot")
	if digest, same := p["unchanged_sha256"]; same {
		if _, full := p["snapshot"]; full || known == "" || digest != known {
			return "", 0, ErrCapability
		}
		snapshot = previous
	}
	if err != nil || id.Role != "Follower" || !ok || generation < 0 || len(snapshot) == 0 || len(snapshot) > 1<<20 || textField(p, "kind") != "host-ip-policy-v1" || textField(p, "master_id") != r.PeerID || textField(p, "owner_id") != id.ID || textField(p, "relationship_id") != r.ID || textField(p, "nonce") != challenge {
		return "", 0, ErrCapability
	}
	current, err := s.repo.Relationship(ctx, r.ID)
	if err != nil || current.State != "active" || current.Direction != "upstream" || opaqueRelationshipBinding(current) != opaqueRelationshipBinding(*r) || ctx.Err() != nil {
		return "", 0, ErrCapability
	}
	return snapshot, generation, nil
}

func (s *Service) ReportHostObservation(ctx context.Context, transport string, source netip.Addr, port uint16) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	r, err := s.DiagnosticUpstream(ctx)
	if err != nil || r == nil || r.Protocol != protocol.Version {
		return ErrCapability
	}
	if transport != "tcp" && transport != "udp" {
		return ErrCapability
	}
	reply, err := s.Call(ctx, *r, "/internal/v1/host-port-observation", map[string]any{"protocol": transport, "source": source.Unmap().String(), "port": int(port)})
	if err != nil {
		return err
	}
	if recorded, _ := reply["recorded"].(bool); !recorded {
		return ErrCapability
	}
	return nil
}
