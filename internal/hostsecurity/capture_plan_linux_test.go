//go:build linux

package hostsecurity

import (
	"net/netip"
	"slices"
	"testing"
)

func TestCapturePlanPreservesBindingAndProtocol(t *testing.T) {
	exposure := Exposure{listeners: []Listener{
		{Protocol: "tcp", Address: netip.MustParseAddr("127.0.0.1"), Port: 22},
		{Protocol: "tcp", Address: netip.IPv4Unspecified(), Port: 443},
		{Protocol: "tcp", Address: netip.IPv4Unspecified(), Port: 443},
		{Protocol: "udp", Address: netip.IPv6Unspecified(), Port: 3478},
	}}
	ipv4, ipv6, err := exposure.CapturePlan()
	if err != nil || len(ipv4) != 3 || len(ipv6) != 1 {
		t.Fatalf("capture plan: %v %v %v", ipv4, ipv6, err)
	}
	for _, want := range []PublishedPort{
		{Protocol: "tcp", Destination: netip.MustParsePrefix("127.0.0.1/32"), Port: 22},
		{Protocol: "tcp", Destination: netip.MustParsePrefix("0.0.0.0/0"), Port: 443},
		{Protocol: "udp", Destination: netip.MustParsePrefix("0.0.0.0/0"), Port: 3478},
	} {
		if !slices.Contains(ipv4, want) {
			t.Fatalf("missing binding: %+v", want)
		}
	}
	if ipv6[0] != (PublishedPort{Protocol: "udp", Destination: netip.MustParsePrefix("::/0"), Port: 3478}) {
		t.Fatalf("IPv6 binding: %+v", ipv6[0])
	}
	if _, _, err := (Exposure{listeners: make([]Listener, 4097)}).CapturePlan(); err == nil {
		t.Fatal("unbounded snapshot accepted")
	}
}
