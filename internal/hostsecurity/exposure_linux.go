//go:build linux

package hostsecurity

import (
	"context"
	"net/netip"
)

// Exposure combines the host and Docker publication views. A caller must not
// replace its last usable snapshot unless both reads succeed.
type Exposure struct {
	listeners []Listener
}

func ReadExposure(ctx context.Context, procRoot string) (Exposure, error) {
	listeners, err := ReadListeners(procRoot)
	if err != nil {
		return Exposure{}, err
	}
	for _, ipv6 := range []bool{false, true} {
		published, err := dockerNATPorts(ctx, ipv6)
		if err != nil {
			return Exposure{}, err
		}
		listeners = append(listeners, published...)
	}
	return Exposure{listeners: listeners}, nil
}

// Published reports a definite published or unpublished result. A wildcard
// IPv6 socket has unknown IPV6_V6ONLY state in /proc, so an IPv4 match cannot
// be classified unless another listener proves it is published.
func (e Exposure) Published(protocol string, destination netip.Addr, port uint16) (published, known bool) {
	destination = destination.Unmap()
	ambiguous := false
	for _, listener := range e.listeners {
		if !listener.familySpecific && destination.Is4() && listener.Address.Is6() && listener.Address.IsUnspecified() && listener.Protocol == protocol && listener.Port == port {
			ambiguous = true
			continue
		}
		if listener.Matches(protocol, destination, port) {
			return true, true
		}
	}
	return false, !ambiguous
}
