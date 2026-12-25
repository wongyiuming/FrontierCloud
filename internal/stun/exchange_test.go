package stun

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestAuthenticatedCheckExchange(t *testing.T) {
	now := time.Now()
	e := exchange{nodeUser: "node", browserUser: "browser", nodePassword: "node password", browserPassword: "browser password", expires: now.Add(3 * time.Second), tieBreaker: 5}
	from := netip.MustParseAddrPort("192.0.2.10:50000")
	node := netip.MustParseAddrPort("198.51.100.10:3478")
	request, tx := returnCheck("node:browser", e.nodePassword, 42)
	answer, check, ok := e.receive(request, from, now)
	if ok || !authenticatedReply(answer, node, node, tx, e.nodePassword) || len(check) == 0 {
		t.Fatal("initial exchange")
	}
	reply := answerCheck(check, net.UDPAddrFromAddrPort(node), "browser:node", e.browserPassword)
	if _, _, ok := e.receive(reply, node, now); ok {
		t.Fatal("accepted different UDP endpoint")
	}
	if _, _, ok := e.receive(reply, from, e.expires); ok {
		t.Fatal("accepted expired result")
	}
	if _, _, ok := e.receive(reply, from, now); !ok {
		t.Fatal("valid result rejected")
	}
	if _, _, ok := e.receive(reply, from, now); ok {
		t.Fatal("second observation from same challenge")
	}
}

func TestRealUDPAuthenticatedProbe(t *testing.T) {
	loop := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}
	server, err := net.ListenUDP("udp4", loop)
	if err != nil {
		t.Fatal(err)
	}
	client, err := net.ListenUDP("udp4", loop)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	defer client.Close()
	probes := NewProbes()
	id, owner, key, peerKey := strings.Repeat("a", 64), strings.Repeat("b", 32), strings.Repeat("N", 24), strings.Repeat("C", 24)
	if err := probes.Prepare(id, owner, "node", key, "browser", peerKey); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeProbes(ctx, server, probes) }()
	defer func() { cancel(); <-done }()
	addr := server.LocalAddr().(*net.UDPAddr)
	req, tx := returnCheck("node:browser", key, 42)
	if _, err = client.WriteToUDP(req, addr); err != nil {
		t.Fatal(err)
	}
	client.SetReadDeadline(time.Now().Add(2 * time.Second))
	var buf [513]byte
	n, from, err := client.ReadFromUDP(buf[:])
	if err != nil || !authenticatedReply(buf[:n], from.AddrPort(), addr.AddrPort(), tx, key) {
		t.Fatalf("answer %v", err)
	}
	n, _, err = client.ReadFromUDP(buf[:])
	if err != nil {
		t.Fatal(err)
	}
	response := answerCheck(buf[:n], addr, "browser:node", peerKey)
	if response == nil {
		t.Fatal("invalid return check")
	}
	if _, err = client.WriteToUDP(response, addr); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-probes.Results():
		if r.ProbeID != id || r.Relationship != owner || r.Source != client.LocalAddr().(*net.UDPAddr).AddrPort() {
			t.Fatalf("unexpected receipt %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing receipt")
	}
}
