//go:build linux

package hostsecurity

import (
	"net/netip"
	"strings"
	"testing"
)

func TestSocketTableRecognizesListenersAndDestination(t *testing.T) {
	const header = "  sl  local_address rem_address st\n"
	input := header + "0: 00000000:112F 00000000:0000 0A\n" +
		"1: 0100007F:1F90 00000000:0000 0A\n" +
		"2: 00000000:0050 0100007F:1234 01\n"
	items, err := parseSocketTable(strings.NewReader(input), "tcp", false)
	if err != nil || len(items) != 2 {
		t.Fatalf("listeners = %v, %v", items, err)
	}
	public := netip.MustParseAddr("198.51.100.9")
	loopback := netip.MustParseAddr("127.0.0.1")
	if !items[0].Matches("tcp", public, 4399) || items[0].Matches("udp", public, 4399) ||
		items[1].Matches("tcp", public, 8080) || !items[1].Matches("tcp", loopback, 8080) {
		t.Fatal("incorrect IPv4 socket matching", items)
	}
	udp, err := parseSocketTable(strings.NewReader(header+"0: 00000000:0D96 00000000:0000 07\n"), "udp", false)
	if err != nil || len(udp) != 1 || !udp[0].Matches("udp", public, 3478) {
		t.Fatalf("UDP listener = %v, %v", udp, err)
	}
}

func TestSocketTableIPv6WildcardAndMalformedInput(t *testing.T) {
	const header = "  sl  local_address rem_address st\n"
	items, err := parseSocketTable(strings.NewReader(header+"0: 00000000000000000000000000000000:112F 00:0000 0A\n"), "tcp", true)
	if err != nil || len(items) != 1 || !items[0].Matches("tcp", netip.MustParseAddr("2001:db8::1"), 4399) || !items[0].Matches("tcp", netip.MustParseAddr("192.0.2.1"), 4399) {
		t.Fatalf("IPv6 wildcard = %v, %v", items, err)
	}
	for _, valid := range []string{header, " sl local_address remote_address st tx_queue\n"} {
		items, err := parseSocketTable(strings.NewReader(valid), "tcp", true)
		if err != nil || len(items) != 0 {
			t.Fatalf("valid empty table: %v %v", items, err)
		}
	}
	for _, input := range []string{"", "unexpected content\n", "sl st local_address rem_address\n",
		header + "0: 00000000:112F 00000000:0000 XX\n", header + "bad\n", header + "0: 1234:0050 00:0000 0A\n"} {
		if _, err := parseSocketTable(strings.NewReader(input), "tcp", false); err == nil {
			t.Fatalf("malformed table accepted: %q", input)
		}
	}
}
