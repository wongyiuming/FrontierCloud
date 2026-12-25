package node

import (
	"context"
	"net/netip"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

const HostPolicyPath = "/internal/v1/host-ip-policy"

func (s *Service) SignHostPolicy(ctx context.Context, r store.Relationship, challenge, snapshot string, generation int64) (Envelope, error) {
	identity, err := s.repo.ReadIdentity(ctx)
	if err != nil || identity.Role != "Master" || !ValidIdentifier(challenge) || generation < 0 || len(snapshot) > 1<<20 {
		return Envelope{}, ErrCapability
	}
	current, err := s.repo.Relationship(ctx, r.ID)
	if err != nil || current.Direction != "downstream" || current.State != "active" || current.Protocol != protocol.Version || opaqueRelationshipBinding(current) != opaqueRelationshipBinding(r) {
		return Envelope{}, ErrCapability
	}
	return s.identity.signed(identity, map[string]any{"kind": "host-ip-policy-v1", "master_id": identity.ID, "owner_id": r.PeerID, "relationship_id": r.ID, "nonce": challenge, "generation": generation, "snapshot": snapshot})
}

func (s *Service) FetchHostPolicy(ctx context.Context) (string, int64, error) {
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
	response, err := s.Call(ctx, *r, HostPolicyPath, map[string]any{"challenge": challenge})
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
	if transport != "tcp" && transport != "udp" {return ErrCapability}
	reply, err := s.Call(ctx, *r, "/internal/v1/host-port-observation", map[string]any{"protocol":transport,"source": source.Unmap().String(), "port": int(port)})
	if err != nil {
		return err
	}
	if recorded, _ := reply["recorded"].(bool); !recorded {
		return ErrCapability
	}
	return nil
}
