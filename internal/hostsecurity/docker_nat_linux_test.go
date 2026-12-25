//go:build linux

package hostsecurity

import (
	"net/netip"
	"strings"
	"testing"
)

func TestDockerNATUsesPublishedAddressAndPort(t *testing.T) {
	for _, tc := range []struct {
		ipv6                 bool
		rule, dest, protocol string
		port                 uint16
	}{
		{false, "! -i br-example -p tcp -m tcp --dport 7788 -j DNAT --to-destination 172.31.0.2:8787", "0.0.0.0", "tcp", 7788},
		{false, "-d 127.0.0.1/32 ! -i br-example -p tcp -m tcp --dport 17379 -j DNAT --to-destination 172.30.0.2:6379", "127.0.0.1", "tcp", 17379},
		{true, "-d 2001:db8::2/128 -p udp -m udp --dport 3478 -j DNAT --to-destination [fd00::2]:4000", "2001:db8::2", "udp", 3478},
	} {
		ports, err := parseDockerNAT(strings.NewReader("-N DOCKER\n-A DOCKER "+tc.rule+"\n"), tc.ipv6)
		want := Listener{Protocol: tc.protocol, Address: netip.MustParseAddr(tc.dest), Port: tc.port, familySpecific: true}
		if err != nil || len(ports) != 1 || ports[0] != want {
			t.Fatalf("published ports %v, error %v", ports, err)
		}
	}
	for _, raw := range []string{"", "-N DOCKER\n-A DOCKER -j UNKNOWN", "-N DOCKER\n-A DOCKER -p tcp --dport 8000:8010 -j DNAT --to-destination 172.30.0.1"} {
		if _, err := parseDockerNAT(strings.NewReader(raw), false); err == nil {
			t.Fatal("incomplete snapshot accepted", raw)
		}
	}
}
