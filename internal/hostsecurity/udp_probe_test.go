package hostsecurity

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func TestParseUnverifiedUDP(t *testing.T) {
	packet := make([]byte, 28)
	packet[0], packet[9] = 0x45, 17
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	copy(packet[12:16], []byte{192, 0, 2, 3})
	copy(packet[16:20], []byte{198, 51, 100, 1})
	binary.BigEndian.PutUint16(packet[20:22], 1234)
	binary.BigEndian.PutUint16(packet[22:24], 3478)
	binary.BigEndian.PutUint16(packet[24:26], 8)
	want := UDPProbe{Source: netip.MustParseAddrPort("192.0.2.3:1234"), Destination: netip.MustParseAddrPort("198.51.100.1:3478")}
	if got, ok := ParseUnverifiedUDP(packet); !ok || got != want {
		t.Fatalf("IPv4 UDP: %+v %v", got, ok)
	}
	bad := append([]byte(nil), packet...)
	binary.BigEndian.PutUint16(bad[24:26], 9)
	if _, ok := ParseUnverifiedUDP(bad); ok {
		t.Fatal("UDP length exceeding the IP datagram was accepted")
	}
	bad = append([]byte(nil), packet...)
	bad[6] = 0x20
	if _, ok := ParseUnverifiedUDP(bad); ok {
		t.Fatal("fragmented UDP was classified")
	}
	v6 := make([]byte, 48)
	v6[0], v6[6] = 0x60, 17
	binary.BigEndian.PutUint16(v6[4:6], 8)
	copy(v6[8:24], netip.MustParseAddr("2001:db8::3").AsSlice())
	copy(v6[24:40], netip.MustParseAddr("2001:db8::1").AsSlice())
	copy(v6[40:], packet[20:])
	want.Source = netip.MustParseAddrPort("[2001:db8::3]:1234")
	want.Destination = netip.MustParseAddrPort("[2001:db8::1]:3478")
	if got, ok := ParseUnverifiedUDP(v6); !ok || got != want {
		t.Fatalf("IPv6 UDP: %+v %v", got, ok)
	}
}
