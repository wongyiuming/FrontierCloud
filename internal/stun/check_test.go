package stun

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/netip"
	"testing"
)

func TestAuthenticatedCheckRFC5769(t *testing.T) {
	// RFC 5769 section 2.1, including the three space padding bytes.
	const wire = "000100582112a442b7e7a701bc34d686fa87dfae802200105354554e207465737420636c69656e74002400046e0001ff80290008932ff9b151263b36000600096576746a3a68367659202020000800149aeaa70cbfd8cb56781ef2b5b2d3f249c1b571a280280004e57a3bcf"
	packet, err := hex.DecodeString(wire)
	if err != nil {
		t.Fatal(err)
	}
	const user, key = "evtj:h6vY", "VOkJxbRl1RmTxUk/WvJxBt"
	if !authenticatedCheck(packet, user, key) {
		t.Fatal("standard ICE request rejected")
	}
	if authenticatedCheck(packet, user, key+"x") || authenticatedCheck(packet, user+"x", key) {
		t.Fatal("unrelated credentials accepted")
	}
	for i := range packet {
		if authenticatedCheck(packet[:i], user, key) {
			t.Fatalf("truncation at byte %d accepted", i)
		}
	}
}

func TestAuthenticatedCheckResponseRFC5769(t *testing.T) {
	const wire = "0101003c2112a442b7e7a701bc34d686fa87dfae8022000b7465737420766563746f7220002000080001a147e112a643000800142b91f599fd9e90c38c7489f92af9ba53f06be7d780280004c07d4c96"
	packet, err := hex.DecodeString(wire)
	if err != nil {
		t.Fatal(err)
	}
	const key = "VOkJxbRl1RmTxUk/WvJxBt"
	addr := netip.MustParseAddrPort("192.0.2.9:4070")
	tx := [12]byte(packet[8:20])
	if !authenticatedReply(packet, addr, addr, tx, key) {
		t.Fatal("signed success response rejected")
	}
	if authenticatedReply(packet, netip.AddrPortFrom(addr.Addr(), 4071), addr, tx, key) || authenticatedReply(packet, addr, addr, tx, key+"x") {
		t.Fatal("wrong socket or key accepted")
	}
	tx[0] ^= 1
	if authenticatedReply(packet, addr, addr, tx, key) {
		t.Fatal("different transaction accepted")
	}
}
func TestAuthenticatedCheckNodeChallenge(t *testing.T) {
	const user, password = "browser:storage", "test-only-browser-password"
	first, tx := returnCheck(user, password, 1234)
	second, other := returnCheck(user, password, 1234)
	if tx == other || [12]byte(first[8:20]) != tx || [12]byte(second[8:20]) != other {
		t.Fatal("challenge transaction identity")
	}
	if !authenticatedCheck(first, user, password) || !authenticatedCheck(second, user, password) {
		t.Fatal("node challenge failed credential check")
	}
}
func TestAuthenticatedCheckMappedAnswer(t *testing.T) {
	const user, key = "storage:browser", "test-only-node-password"
	for _, endpoint := range []string{"192.0.2.18:32000", "[2001:db8::18]:32001"} {
		peer := netip.MustParseAddrPort(endpoint)
		req, tx := returnCheck(user, key, 1)
		answer := answerCheck(req, net.UDPAddrFromAddrPort(peer), user, key)
		if !authenticatedReply(answer, peer, peer, tx, key) {
			t.Fatal("signed answer invalid")
		}
		if got := binary.BigEndian.Uint16(answer[26:]) ^ uint16(cookie>>16); got != peer.Port() {
			t.Fatal("mapped port mismatch")
		}
		for i, b := range peer.Addr().AsSlice() {
			if answer[28+i]^req[4+i] != b {
				t.Fatal("mapped address mismatch")
			}
		}
		if answerCheck(req, net.UDPAddrFromAddrPort(peer), user, key+"x") != nil {
			t.Fatal("invalid check answered")
		}
	}
}
