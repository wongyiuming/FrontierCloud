//go:build linux

package hostsecurity

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
)

// PublishedPort describes one protocol and destination that should bypass
// closed-port capture. Prefixes are either a single address or a wildcard.
type PublishedPort struct {
	Protocol    string
	Destination netip.Prefix
	Port        uint16
}

// CapturePlan derives kernel capture exemptions from the complete current
// host-and-Docker observation. It never turns a loopback-only binding into a
// public exemption. A possibly dual-stack IPv6 wildcard is conservatively
// exempted on IPv4 as well until IPV6_V6ONLY can be verified.
func (e Exposure) CapturePlan() (ipv4, ipv6 []PublishedPort, err error) {
	if len(e.listeners) > 4096 {
		return nil, nil, errors.New("published port snapshot exceeds capture limit")
	}
	seen := make(map[PublishedPort]bool, len(e.listeners))
	add := func(value PublishedPort) {
		if seen[value] {
			return
		}
		seen[value] = true
		if value.Destination.Addr().Is4() {
			ipv4 = append(ipv4, value)
		} else {
			ipv6 = append(ipv6, value)
		}
	}
	for _, listener := range e.listeners {
		address := listener.Address.Unmap()
		if !address.IsValid() || address.Zone() != "" || listener.Port == 0 || listener.Protocol != "tcp" && listener.Protocol != "udp" {
			return nil, nil, errors.New("invalid published port snapshot")
		}
		bits := address.BitLen()
		if address.IsUnspecified() {
			bits = 0
		}
		add(PublishedPort{Protocol: listener.Protocol, Destination: netip.PrefixFrom(address, bits).Masked(), Port: listener.Port})
		if !listener.familySpecific && address.Is6() && address.IsUnspecified() {
			add(PublishedPort{Protocol: listener.Protocol, Destination: netip.MustParsePrefix("0.0.0.0/0"), Port: listener.Port})
		}
	}
	compare := func(a, b PublishedPort) int {
		if value := strings.Compare(a.Protocol, b.Protocol); value != 0 {
			return value
		}
		if a.Port < b.Port {
			return -1
		}
		if a.Port > b.Port {
			return 1
		}
		if value := a.Destination.Addr().Compare(b.Destination.Addr()); value != 0 {
			return value
		}
		return a.Destination.Bits() - b.Destination.Bits()
	}
	slices.SortFunc(ipv4, compare)
	slices.SortFunc(ipv6, compare)
	return ipv4, ipv6, nil
}
