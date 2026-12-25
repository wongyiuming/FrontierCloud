package observation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"sync"
	"time"
)

// Pending probes live on the single Master. A restart discards unfinished probes.
type probeSessions struct {
	mu     sync.Mutex
	active map[string]pendingProbe
}

const probeLifetime = 5 * time.Second

type pendingProbe struct {
	httpPeer netip.Addr
	node     string
	expires  time.Time
	writing  bool
}

func (p *probeSessions) issue(httpPeer netip.Addr, node string, now time.Time) (string, error) {
	if !httpPeer.IsValid() || node == "" {
		return "", ErrObservation
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, probe := range p.active {
		if !now.Before(probe.expires) {
			delete(p.active, id)
		}
	}
	if len(p.active) >= 128 {
		return "", ErrRateLimit
	}
	if p.active == nil {
		p.active = make(map[string]pendingProbe)
	}
	var token [32]byte
	rand.Read(token[:])
	id := hex.EncodeToString(token[:])
	p.active[id] = pendingProbe{httpPeer: httpPeer.Unmap(), node: node, expires: now.Add(probeLifetime)}
	return id, nil
}

// The caller authenticates the reporting node and verifies the endpoint's
// return-path proof before consuming the associated HTTP observation.
func (p *probeSessions) consume(id, authenticatedNode string, observed, now time.Time, persist func(netip.Addr) error) error {
	p.mu.Lock()
	probe, found := p.active[id]
	if !found || probe.node != authenticatedNode || probe.writing || observed.Before(probe.expires.Add(-probeLifetime)) || observed.After(now) || !now.Before(probe.expires) {
		p.mu.Unlock()
		return ErrObservation
	}
	probe.writing = true
	p.active[id] = probe
	p.mu.Unlock()

	// Persistence must key its transaction by probe ID so a lost commit
	// acknowledgement can be retried without duplicating the observation.
	err := persist(probe.httpPeer)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		delete(p.active, id)
	} else if _, active := p.active[id]; active {
		probe.writing = false
		p.active[id] = probe
	}
	return err
}

// CompleteNodeProbe is for the authenticated node control channel after the
// node has checked UDP return reachability. Browser declarations use Record.
func (s *Service) CompleteNodeProbe(ctx context.Context, id, authenticatedNode string, source netip.AddrPort, observed time.Time) error {
	repository, ok := s.repository.(interface {
		RecordVerifiedProbe(context.Context, string, string, netip.Addr, netip.AddrPort, time.Time) error
	})
	if !ok {
		return ErrObservation
	}
	return s.probes.consume(id, authenticatedNode, observed, time.Now(), func(client netip.Addr) error {
		return repository.RecordVerifiedProbe(ctx, id, authenticatedNode, client, source, observed)
	})
}

// BeginNodeProbe binds an HTTP peer resolved by the Master to the paired node
// selected for this measurement. The caller applies the browser probe cooldown.
func (s *Service) BeginNodeProbe(peer netip.Addr, node string) (string, error) {
	raw, err := hex.DecodeString(node)
	if err != nil || len(raw) != 16 || peer.Zone() != "" || peer.Unmap().IsUnspecified() || peer.Unmap().IsMulticast() {
		return "", ErrObservation
	}
	return s.probes.issue(peer, node, time.Now())
}

// ReserveNodeProbe limits preparation per HTTP source and paired node. On
// cache failure skip diagnostics so the optional path cannot overload Storage.
func (s *Service) ReserveNodeProbe(ctx context.Context, peer netip.Addr, node string) error {
	if s.cache == nil {
		return ErrRateLimit
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ok, err := s.cache.SetNX(ctx, "webrtc:prepare:"+node+":"+peer.Unmap().String(), "1", time.Duration(max(30, s.cooldown))*time.Second).Result()
	if err != nil || !ok {
		return ErrRateLimit
	}
	return nil
}
