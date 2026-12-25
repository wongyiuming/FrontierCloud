package hostsecurity

import (
	"net/netip"
	"sync"
	"time"
)

// TCPAttempt identifies one initial TCP SYN as observed by the host. Sequence
// number and both ports distinguish a new attempt from a retransmitted SYN.
type TCPAttempt struct {
	Source      netip.AddrPort
	Destination netip.AddrPort
	Sequence    uint32
}

// AttemptDeduplicator only suppresses repeated packet observations. It does not
// decide whether a port is exposed, keep strike counts, or impose IP bans.
// Its bounded state fails closed to new observations when full, rather than
// allowing duplicate packets to be counted after arbitrary eviction.
type AttemptDeduplicator struct {
	mu       sync.Mutex
	lifetime time.Duration
	limit    int
	seen     map[TCPAttempt]time.Time
	nextReap time.Time
}

func NewAttemptDeduplicator(lifetime time.Duration, limit int) *AttemptDeduplicator {
	if lifetime <= 0 || limit <= 0 {
		return nil
	}
	return &AttemptDeduplicator{lifetime: lifetime, limit: limit, seen: make(map[TCPAttempt]time.Time)}
}

// Accept reports a new attempt. saturated indicates the observation was not
// accepted because retaining it would exceed the configured memory bound.
func (d *AttemptDeduplicator) Accept(attempt TCPAttempt, now time.Time) (accepted, saturated bool) {
	if d == nil || now.IsZero() || !attempt.Source.IsValid() || !attempt.Destination.IsValid() || attempt.Source.Port() == 0 || attempt.Destination.Port() == 0 {
		return false, false
	}
	attempt.Source = netip.AddrPortFrom(attempt.Source.Addr().Unmap(), attempt.Source.Port())
	attempt.Destination = netip.AddrPortFrom(attempt.Destination.Addr().Unmap(), attempt.Destination.Port())
	if attempt.Source.Addr().IsUnspecified() || attempt.Source.Addr().IsMulticast() || attempt.Source.Addr().Is4() != attempt.Destination.Addr().Is4() {
		return false, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if expiry, ok := d.seen[attempt]; ok {
		if now.Before(expiry) {
			return false, false
		}
		delete(d.seen, attempt)
	}
	if len(d.seen) >= d.limit {
		if now.Before(d.nextReap) {
			return false, true
		}
		d.nextReap = time.Time{}
		for key, expiry := range d.seen {
			if !now.Before(expiry) {
				delete(d.seen, key)
			} else if d.nextReap.IsZero() || expiry.Before(d.nextReap) {
				d.nextReap = expiry
			}
		}
		if len(d.seen) >= d.limit {
			return false, true
		}
	}
	d.seen[attempt] = now.Add(d.lifetime)
	return true, false
}
