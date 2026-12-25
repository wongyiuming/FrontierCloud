package hostsecurity

import (
	"net/netip"
	"sync"
	"time"
)

// UDPSampleDecision describes bounded handling of an unauthenticated source.
// A sampled packet remains unverified and must never cause a ban by itself.
type UDPSampleDecision string

const (
	UDPSampled       UDPSampleDecision = "sampled"
	UDPSourceLimited UDPSampleDecision = "source_limited"
	UDPGlobalLimited UDPSampleDecision = "global_limited"
	UDPCapacity      UDPSampleDecision = "capacity"
	UDPInvalid       UDPSampleDecision = "invalid"
)

// UDPSampler limits writes caused by spoofable UDP sources both globally and
// per source. Rejected samples are returned as aggregate reasons, not logged
// individually, so a flood cannot create unbounded work or persistent state.
type UDPSampler struct {
	mu             sync.Mutex
	perSource      time.Duration
	globalInterval time.Duration
	limit          int
	nextGlobal     time.Time
	nextReap       time.Time
	nextSource     map[netip.Addr]time.Time
}

func NewUDPSampler(perSource, globalInterval time.Duration, limit int) *UDPSampler {
	if perSource <= 0 || globalInterval <= 0 || limit <= 0 {
		return nil
	}
	return &UDPSampler{perSource: perSource, globalInterval: globalInterval, limit: limit, nextSource: make(map[netip.Addr]time.Time)}
}

func (s *UDPSampler) Accept(source netip.Addr, now time.Time) UDPSampleDecision {
	if s == nil || !source.IsValid() || source.Zone() != "" || now.IsZero() {
		return UDPInvalid
	}
	source = source.Unmap()
	if source.IsUnspecified() || source.IsMulticast() || source.IsLoopback() {
		return UDPInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Before(s.nextSource[source]) {
		return UDPSourceLimited
	}
	if now.Before(s.nextGlobal) {
		return UDPGlobalLimited
	}
	if len(s.nextSource) >= s.limit {
		if now.Before(s.nextReap) {
			return UDPCapacity
		}
		s.nextReap = time.Time{}
		for address, next := range s.nextSource {
			if !now.Before(next) {
				delete(s.nextSource, address)
			} else if s.nextReap.IsZero() || next.Before(s.nextReap) {
				s.nextReap = next
			}
		}
		if len(s.nextSource) >= s.limit {
			return UDPCapacity
		}
	}
	s.nextSource[source] = now.Add(s.perSource)
	s.nextGlobal = now.Add(s.globalInterval)
	return UDPSampled
}
