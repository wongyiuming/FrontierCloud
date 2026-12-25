package hostsecurity

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func TestParseInitialSYN(t *testing.T) {
	v4 := make([]byte, 40)
	v4[0], v4[9] = 0x45, 6
	binary.BigEndian.PutUint16(v4[2:4], uint16(len(v4)))
	copy(v4[12:16], []byte{192, 0, 2, 3})
	copy(v4[16:20], []byte{198, 51, 100, 1})
	binary.BigEndian.PutUint16(v4[20:22], 1234)
	binary.BigEndian.PutUint16(v4[22:24], 22)
	binary.BigEndian.PutUint32(v4[24:28], 123456)
	v4[32], v4[33] = 0x50, 2
	want := TCPAttempt{Source: netip.MustParseAddrPort("192.0.2.3:1234"), Destination: netip.MustParseAddrPort("198.51.100.1:22"), Sequence: 123456}
	if got, ok := ParseInitialSYN(v4); !ok || got != want {
		t.Fatalf("IPv4 SYN = %+v, %v", got, ok)
	}
	truncatedCapture := append([]byte(nil), v4...)
	binary.BigEndian.PutUint16(truncatedCapture[2:4], 1500)
	if got, ok := ParseInitialSYN(truncatedCapture); !ok || got != want {
		t.Fatal("bounded packet capture lost a complete TCP header")
	}
	for _, change := range []func([]byte){
		func(p []byte) { p[9] = 17 },    // UDP never directly authorizes a ban.
		func(p []byte) { p[33] = 0x12 }, // SYN-ACK is not an inbound attempt.
		func(p []byte) { p[33] = 0x03 }, // SYN+FIN is not a valid initial SYN.
		func(p []byte) { p[6] = 0x20 },  // fragmented IPv4 is not classified.
		func(p []byte) { p[32] = 0x40 }, // malformed TCP header length.
	} {
		packet := append([]byte(nil), v4...)
		change(packet)
		if got, ok := ParseInitialSYN(packet); ok {
			t.Fatalf("invalid packet accepted: %+v", got)
		}
	}
	for n := 0; n < len(v4); n++ {
		if _, ok := ParseInitialSYN(v4[:n]); ok {
			t.Fatalf("truncated IPv4 packet accepted at %d", n)
		}
	}
	v6 := make([]byte, 68)
	v6[0], v6[6] = 0x60, 60 // Destination Options followed by TCP.
	binary.BigEndian.PutUint16(v6[4:6], uint16(len(v6)-40))
	copy(v6[8:24], netip.MustParseAddr("2001:db8::3").AsSlice())
	copy(v6[24:40], netip.MustParseAddr("2001:db8::1").AsSlice())
	v6[40] = 6
	copy(v6[48:], v4[20:])
	want.Source = netip.MustParseAddrPort("[2001:db8::3]:1234")
	want.Destination = netip.MustParseAddrPort("[2001:db8::1]:22")
	if got, ok := ParseInitialSYN(v6); !ok || got != want {
		t.Fatalf("IPv6 SYN = %+v, %v", got, ok)
	}
	v6[6] = 44 // IPv6 fragments are intentionally not classified.
	if _, ok := ParseInitialSYN(v6); ok {
		t.Fatal("IPv6 fragment was accepted")
	}
}
