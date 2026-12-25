//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestCaptureLifecycleInIsolatedNetworkNamespace(t *testing.T) {
	if os.Getenv("FRONTIERCLOUD_TEST_NFLOG_NAMESPACE") != "1" {
		t.Skip("disposable network namespace not configured")
	}
	host, err := os.Readlink("/proc/1/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Readlink("/proc/self/ns/net")
	if err != nil || host == current {
		t.Fatal("requires a separate network namespace")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := NewFirewall(func(netip.Addr) bool { return false }).Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	monitor := NewExposureMonitor(5 * time.Second)
	d := NewPortDetector(monitor, NewAttemptDeduplicator(time.Minute, 8),
		func(context.Context) (Exposure, error) {
			listeners, err := ReadListeners("/proc")
			return Exposure{listeners: listeners}, err
		},
		func(context.Context, netip.Addr) (bool, error) { return false, nil },
		func(context.Context, netip.Addr, uint16) error { return nil }, nil, nil)
	done := make(chan error, 1)
	go func() { done <- d.RunCapture(ctx, NewCaptureRules(57006), time.Second) }()
	for monitor.Status(time.Now()).State != "healthy" {
		select {
		case err := <-done:
			t.Fatalf("collector stopped before ready: %v", err)
		case <-ctx.Done():
			t.Fatal("collector never became ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("collector exit: %v", err)
	}
	for _, family := range []string{"iptables", "ip6tables"} {
		rules, err := captureListing(context.Background(), family)
		if err != nil || len(rules) != 1 {
			t.Fatalf("capture cleanup on %s: %v %v", family, rules, err)
		}
	}
}

func TestDynamicCaptureRulesInIsolatedNetworkNamespace(t *testing.T) {
	if os.Getenv("FRONTIERCLOUD_TEST_NFLOG_NAMESPACE") != "1" {
		t.Skip("disposable network namespace not configured")
	}
	host, err := os.Readlink("/proc/1/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Readlink("/proc/self/ns/net")
	if err != nil || host == current {
		t.Fatal("refusing firewall test outside isolated namespace")
	}
	for _, address := range []string{"192.0.2.44/32", "198.51.100.44/32"} {
		if out, err := exec.Command("ip", "address", "add", address, "dev", "lo").CombinedOutput(); err != nil {
			t.Fatalf("isolated address: %v %s", err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	firewall := NewFirewall(func(netip.Addr) bool { return false })
	if err := firewall.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	rules := NewCaptureRules(57005)
	if err := rules.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	tcp, err := net.Listen("tcp4", "198.51.100.44:39992")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	udp, err := net.ListenPacket("udp4", "198.51.100.44:39991")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	refresh := func() {
		listeners, err := ReadListeners("/proc")
		if err != nil {
			t.Fatal(err)
		}
		if err := rules.Reconcile(ctx, Exposure{listeners: listeners}); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	type event struct {
		protocol string
		port     uint16
	}
	events := make(chan event, 8)
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- consumeNFLog(ctx, 57005, func() { close(ready) }, func(packet NFLogPacket) error {
			if attempt, ok := ParseInitialSYN(packet.Payload); ok {
				events <- event{"tcp", attempt.Destination.Port()}
			} else if probe, ok := ParseUnverifiedUDP(packet.Payload); ok {
				events <- event{"udp", probe.Destination.Port()}
			}
			return nil
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("collector startup: %v", err)
	case <-ctx.Done():
		t.Fatal("collector was not ready")
	}
	dialTCP := func(port string) {
		d := net.Dialer{Timeout: 200 * time.Millisecond, LocalAddr: &net.TCPAddr{IP: net.ParseIP("192.0.2.44")}}
		conn, _ := d.DialContext(ctx, "tcp4", net.JoinHostPort("198.51.100.44", port))
		if conn != nil {
			_ = conn.Close()
		}
	}
	sendUDP := func(port int) {
		conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: net.ParseIP("192.0.2.44")}, &net.UDPAddr{IP: net.ParseIP("198.51.100.44"), Port: port})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("probe")); err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
		_ = conn.Close()
	}
	expectNone := func() {
		select {
		case got := <-events:
			t.Fatalf("published port was captured: %+v", got)
		case <-time.After(200 * time.Millisecond):
		}
	}
	expect := func(want event) {
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("capture: got %+v want %+v", got, want)
			}
		case err := <-done:
			t.Fatalf("collector stopped early: %v", err)
		case <-ctx.Done():
			t.Fatal("expected capture did not arrive")
		}
	}
	dialTCP("39992")
	sendUDP(39991)
	expectNone()
	dialTCP("39993")
	expect(event{"tcp", 39993})
	sendUDP(39990)
	expect(event{"udp", 39990})
	if err := tcp.Close(); err != nil {
		t.Fatal(err)
	}
	refresh()
	dialTCP("39992")
	expect(event{"tcp", 39992})
	newTCP, err := net.Listen("tcp4", "198.51.100.44:39993")
	if err != nil {
		t.Fatal(err)
	}
	defer newTCP.Close()
	refresh()
	dialTCP("39993")
	expectNone()
	duplicate := []string{"PREROUTING", "-j", captureChain}
	if ok, err := firewallCommand(ctx, "iptables", append([]string{"-A"}, duplicate...)...); !ok || err != nil {
		t.Fatalf("install duplicate attachment: %v", err)
	}
	if err := verifyCaptureOrder(ctx, "iptables"); err == nil {
		t.Fatal("duplicate capture attachment accepted")
	}
	if ok, err := firewallCommand(ctx, "iptables", append([]string{"-D"}, duplicate...)...); !ok || err != nil {
		t.Fatalf("remove duplicate attachment: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("collector exit: %v", err)
	}
}
