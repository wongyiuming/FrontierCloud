//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/security"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	storeSQLite "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

// This test must run only in a disposable Linux network namespace. It refuses
// to install any firewall rule when it sees the host's PID 1 network namespace.
func TestConsumeNFLogInIsolatedNetworkNamespace(t *testing.T) {
	if os.Getenv("FRONTIERCLOUD_TEST_NFLOG_NAMESPACE") != "1" {
		t.Skip("disposable network namespace not configured")
	}
	host, err := os.Readlink("/proc/1/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Readlink("/proc/self/ns/net")
	if err != nil || host == current {
		t.Fatalf("refusing firewall test outside isolated namespace: host=%q current=%q err=%v", host, current, err)
	}
	args := []string{"-w", "2", "-t", "raw", "-A", "PREROUTING", "-p", "tcp", "--dport", "39999", "--syn", "-j", "NFLOG", "--nflog-group", "57001"}
	if out, err := exec.Command("iptables", args...).CombinedOutput(); err != nil {
		t.Fatalf("isolated NFLOG rule: %v %s", err, out)
	}
	if listing, err := exec.Command("iptables", "-w", "2", "-t", "raw", "-S", "PREROUTING").Output(); err == nil {
		t.Logf("isolated capture rule: %s", listing)
	}
	t.Cleanup(func() {
		args[4] = "-D"
		_ = exec.Command("iptables", args...).Run()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	packets := make(chan TCPAttempt, 1)
	done := make(chan error, 1)
	go func() {
		done <- ConsumeNFLog(ctx, 57001, func(packet NFLogPacket) error {
			if attempt, ok := ParseInitialSYN(packet.Payload); ok && attempt.Destination.Port() == 39999 {
				select {
				case packets <- attempt:
				default:
				}
			}
			return nil
		})
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case attempt := <-packets:
			if !attempt.Source.Addr().IsLoopback() {
				t.Fatalf("unexpected source: %+v", attempt)
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("collector exit: %v", err)
			}
			return
		case err := <-done:
			t.Fatalf("collector stopped before observing SYN: %v", err)
		case <-ctx.Done():
			t.Fatal("collector did not observe isolated TCP SYN")
		case <-ticker.C:
			conn, _ := net.DialTimeout("tcp4", "127.0.0.1:39999", 100*time.Millisecond)
			if conn != nil {
				_ = conn.Close()
			}
		}
	}
}

func TestPortDetectorWithKernelPacketsInIsolatedNamespace(t *testing.T) {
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
	for _, address := range []string{"192.0.2.3/32", "198.51.100.1/32"} {
		if out, err := exec.Command("ip", "address", "add", address, "dev", "lo").CombinedOutput(); err != nil {
			t.Fatalf("isolated address: %v %s", err, out)
		}
	}
	args := []string{"-w", "2", "-t", "raw", "-A", "PREROUTING", "-p", "tcp", "-m", "multiport", "--dports", "443,39998", "--syn", "-j", "NFLOG", "--nflog-group", "57002"}
	if out, err := exec.Command("iptables", args...).CombinedOutput(); err != nil {
		t.Fatalf("isolated NFLOG rule: %v %s", err, out)
	}
	t.Cleanup(func() { args[4] = "-D"; _ = exec.Command("iptables", args...).Run() })
	monitor := NewExposureMonitor(time.Minute)
	monitor.Update(time.Now(), Exposure{}, nil)
	root := t.TempDir()
	settings, err := config.LoadFrom(func(key string) string {
		if key == "DATA_ROOT" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := storeSQLite.Open(filepath.Join(root, "security.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	securityService, err := security.New(settings, db.Security())
	if err != nil {
		t.Fatal(err)
	}
	defer securityService.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	firewall := NewFirewall(func(address netip.Addr) bool { return securityService.Exempt(address.String()) })
	if err := firewall.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "198.51.100.1:39996")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	dialService := func() error {
		dialer := net.Dialer{Timeout: 400 * time.Millisecond, LocalAddr: &net.TCPAddr{IP: net.ParseIP("192.0.2.3")}}
		conn, err := dialer.DialContext(ctx, "tcp4", "198.51.100.1:39996")
		if conn != nil {
			_ = conn.Close()
		}
		return err
	}
	if err := dialService(); err != nil {
		t.Fatalf("initial legal service: %v", err)
	}
	recorded := make(chan int, 2)
	detector := NewPortDetector(monitor, NewAttemptDeduplicator(time.Minute, 100),
		func(context.Context) (Exposure, error) { return Exposure{}, nil },
		func(_ context.Context, source netip.Addr) (bool, error) {
			return securityService.Exempt(source.String()), nil
		},
		func(ctx context.Context, source netip.Addr, port uint16) error {
			if port != 39998 {
				return errors.New("unexpected destination port")
			}
			count, err := securityService.InvalidPort(ctx, source.String(), port, store.AdminAudit{})
			if err == nil && count > 1 {
				err = firewall.Block(ctx, source)
			}
			if err == nil {
				recorded <- count
			}
			return err
		}, nil, nil)
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- consumeNFLog(ctx, 57002, func() { close(ready) }, func(packet NFLogPacket) error { return detector.Observe(ctx, packet) })
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("collector startup: %v", err)
	case <-ctx.Done():
		t.Fatal("collector was not ready")
	}
	dialer := net.Dialer{Timeout: 200 * time.Millisecond, LocalAddr: &net.TCPAddr{IP: net.ParseIP("192.0.2.3")}}
	for range 2 {
		if conn, err := dialer.DialContext(ctx, "tcp4", "198.51.100.1:443"); err == nil {
			conn.Close()
			t.Fatal("expected the HTTPS listener to be offline")
		}
	}
	for attempt := 1; attempt <= 2; attempt++ {
		conn, _ := dialer.DialContext(ctx, "tcp4", "198.51.100.1:39998")
		if conn != nil {
			_ = conn.Close()
		}
		select {
		case count := <-recorded:
			if count != attempt {
				t.Fatalf("attempt %d counted as %d", attempt, count)
			}
			ban, err := securityService.Block(ctx, "192.0.2.3")
			if err != nil || (ban != nil) != (attempt == 2) {
				t.Fatalf("attempt %d ban: %+v %v", attempt, ban, err)
			}
			if err := dialService(); (err != nil) != (attempt == 2) {
				t.Fatalf("attempt %d actual service access: %v", attempt, err)
			}
		case err := <-done:
			t.Fatalf("collector stopped early: %v", err)
		case <-ctx.Done():
			t.Fatal("two distinct TCP attempts were not recorded")
		}
	}
	if err := firewall.Unblock(ctx, netip.MustParseAddr("192.0.2.3")); err != nil {
		t.Fatal(err)
	}
	if err := dialService(); err != nil {
		t.Fatalf("service after unblock: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("collector exit: %v", err)
	}
}

func TestConsumeNFLogIPv6InIsolatedNetworkNamespace(t *testing.T) {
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
	for _, address := range []string{"2001:db8::7/128", "2001:db8::8/128"} {
		if out, err := exec.Command("ip", "-6", "address", "add", address, "dev", "lo", "nodad").CombinedOutput(); err != nil {
			t.Fatalf("isolated IPv6 address: %v %s", err, out)
		}
	}
	args := []string{"-w", "2", "-t", "raw", "-A", "PREROUTING", "-p", "tcp", "--dport", "39995", "--syn", "-j", "NFLOG", "--nflog-group", "57003"}
	if out, err := exec.Command("ip6tables", args...).CombinedOutput(); err != nil {
		t.Fatalf("isolated IPv6 NFLOG rule: %v %s", err, out)
	}
	t.Cleanup(func() { args[4] = "-D"; _ = exec.Command("ip6tables", args...).Run() })
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	ready, done, packets := make(chan struct{}), make(chan error, 1), make(chan TCPAttempt, 1)
	go func() {
		done <- consumeNFLog(ctx, 57003, func() { close(ready) }, func(packet NFLogPacket) error {
			if attempt, ok := ParseInitialSYN(packet.Payload); ok && attempt.Destination.Port() == 39995 {
				select {
				case packets <- attempt:
				default:
				}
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
	dialer := net.Dialer{Timeout: 200 * time.Millisecond, LocalAddr: &net.TCPAddr{IP: net.ParseIP("2001:db8::7")}}
	conn, _ := dialer.DialContext(ctx, "tcp6", "[2001:db8::8]:39995")
	if conn != nil {
		_ = conn.Close()
	}
	select {
	case attempt := <-packets:
		if attempt.Source.Addr().String() != "2001:db8::7" || attempt.Destination.Addr().String() != "2001:db8::8" {
			t.Fatalf("incorrect IPv6 packet: %+v", attempt)
		}
	case err := <-done:
		t.Fatalf("collector stopped early: %v", err)
	case <-ctx.Done():
		t.Fatal("IPv6 SYN not observed")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("collector exit: %v", err)
	}
}

func TestUnverifiedUDPWithKernelPacketInIsolatedNamespace(t *testing.T) {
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
	for _, address := range []string{"192.0.2.11/32", "198.51.100.11/32"} {
		if out, err := exec.Command("ip", "address", "add", address, "dev", "lo").CombinedOutput(); err != nil {
			t.Fatalf("isolated address: %v %s", err, out)
		}
	}
	args := []string{"-w", "2", "-t", "raw", "-A", "PREROUTING", "-p", "udp", "--dport", "39994", "-j", "NFLOG", "--nflog-group", "57004"}
	if out, err := exec.Command("iptables", args...).CombinedOutput(); err != nil {
		t.Fatalf("isolated UDP rule: %v %s", err, out)
	}
	t.Cleanup(func() { args[4] = "-D"; _ = exec.Command("iptables", args...).Run() })
	root := t.TempDir()
	db, err := storeSQLite.Open(filepath.Join(root, "security.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	udp := db.Security().(store.UnverifiedUDPRepository)
	monitor := NewExposureMonitor(time.Minute)
	monitor.Update(time.Now(), Exposure{}, nil)
	recorded := make(chan struct{}, 1)
	detector := NewPortDetector(monitor, NewAttemptDeduplicator(time.Minute, 100),
		func(context.Context) (Exposure, error) { return Exposure{}, nil },
		func(context.Context, netip.Addr) (bool, error) { return false, nil },
		func(context.Context, netip.Addr, uint16) error { return errors.New("UDP reached TCP ban path") },
		NewUDPSampler(time.Minute, time.Millisecond, 10),
		func(ctx context.Context, probe UDPProbe) error {
			if err := udp.RecordUnverifiedUDPPort(ctx, probe.Source.Addr().String(), probe.Destination.Port(), strings.Repeat("a", 32), store.AdminAudit{}); err != nil {
				return err
			}
			recorded <- struct{}{}
			return nil
		})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- consumeNFLog(ctx, 57004, func() { close(ready) }, func(packet NFLogPacket) error { return detector.Observe(ctx, packet) })
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("collector startup: %v", err)
	case <-ctx.Done():
		t.Fatal("collector was not ready")
	}
	conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: net.ParseIP("192.0.2.11")}, &net.UDPAddr{IP: net.ParseIP("198.51.100.11"), Port: 39994})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("probe")); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	_ = conn.Close()
	select {
	case <-recorded:
	case err := <-done:
		t.Fatalf("collector stopped early: %v", err)
	case <-ctx.Done():
		t.Fatal("unverified UDP was not observed")
	}
	if ban, err := db.Security().IPBlock(ctx, "192.0.2.11"); err != nil || ban != nil {
		t.Fatalf("unverified UDP caused a ban: %+v %v", ban, err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("collector exit: %v", err)
	}
}
