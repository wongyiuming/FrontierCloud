package node

import (
	"context"
	"encoding/hex"
	"net/netip"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/stun"
)

// ReportObservation sends a local UDP return-path observation to the Master
// that requested it. No endpoint or reporting identity is supplied by the browser.
func (s *Service) ReportObservation(ctx context.Context, relationshipID, probeID string, source netip.AddrPort, observed time.Time) error {
	token, err := hex.DecodeString(probeID)
	if err != nil || len(token) != 32 || !source.IsValid() || source.Port() == 0 || observed.IsZero() {
		return ErrCapability
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	relation, err := s.repo.Relationship(ctx, relationshipID)
	if err != nil {
		return err
	}
	if relation.Direction != "upstream" || relation.State != "active" || relation.Protocol != protocol.Version {
		return ErrCapability
	}
	reply, err := s.Call(ctx, relation, "/internal/v1/observation-receipt", map[string]any{
		"probe_id": probeID, "udp_source": source.String(), "observed_at": observed.UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}
	if reply["state"] != "recorded" {
		return ErrCapability
	}
	return nil
}

// PrepareObservation registers fresh ICE credentials with the selected storage
// relationship before returning them to the browser for this single check.
func (s *Service) PrepareObservation(ctx context.Context, relationshipID, expectedNode, probeID, browserUser, browserPassword string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	relation, err := s.repo.Relationship(ctx, relationshipID)
	if err != nil {
		return "", "", err
	}
	if relation.Direction != "downstream" || relation.State != "active" || relation.Protocol != protocol.Version || relation.PeerID != expectedNode {
		return "", "", ErrCapability
	}
	user, password := stun.NewICECredentials()
	reply, err := s.Call(ctx, relation, "/internal/v1/observation-prepare", map[string]any{
		"probe_id": probeID, "node_user": user, "node_password": password,
		"browser_user": browserUser, "browser_password": browserPassword,
	})
	if err != nil {
		return "", "", err
	}
	if reply["state"] != "prepared" {
		return "", "", ErrCapability
	}
	return user, password, nil
}
