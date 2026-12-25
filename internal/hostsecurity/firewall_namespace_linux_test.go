//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
)

func TestPolicyExpiryDuringOutageInIsolatedNamespace(t *testing.T) {
	if os.Getenv("FRONTIERCLOUD_TEST_NFLOG_NAMESPACE") != "1" {
		t.Skip("requires isolated network namespace")
	}
	host, err := os.Readlink("/proc/1/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Readlink("/proc/self/ns/net")
	if err != nil || current == host {
		t.Fatal("requires isolated network namespace")
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := filepath.Join(dir, "active-bans.tsv")
	until := time.Now().Unix() + 2
	data := "# frontiercloud-ip-security-v1\n192.0.2.79\t" + strconv.FormatInt(until, 10) + "\n"
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	done := make(chan error, 1)
	go func() {
		done <- NewFirewall(func(netip.Addr) bool { return false }).RunEdgePolicy(ctx, root, 75*time.Millisecond)
	}()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("policy exit: %v", err)
		}
	}()
	wait := func(want int) {
		t.Helper()
		for ctx.Err() == nil {
			rows, err := readOwnedFirewallChain(ctx, "iptables")
			if err == nil && len(rows) == want && (want == 0 || rows[0].String() == "192.0.2.79") {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("expected %d rules", want)
	}
	wait(1)
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	wait(0)
	if time.Now().Unix() < until {
		t.Fatal("unavailable source lifted a ban early")
	}
}

func TestFirewallBlocksBothFamiliesInIsolatedNamespace(t *testing.T) {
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
	for _, args := range [][]string{
		{"address", "add", "192.0.2.33/32", "dev", "lo"},
		{"address", "add", "198.51.100.33/32", "dev", "lo"},
		{"-6", "address", "add", "2001:db8::33/128", "dev", "lo", "nodad"},
		{"-6", "address", "add", "2001:db8::34/128", "dev", "lo", "nodad"},
	} {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("isolated address: %v %s", err, out)
		}
	}
	foreign := make(map[string]string)
	for _, family := range []string{"iptables", "ip6tables"} {
		if out, err := exec.Command(family, "-w", "2", "-t", "raw", "-N", "UNRELATED_TEST").CombinedOutput(); err != nil {
			t.Fatalf("create unrelated rule chain: %v %s", err, out)
		}
		if out, err := exec.Command(family, "-w", "2", "-t", "raw", "-A", "UNRELATED_TEST", "-j", "RETURN").CombinedOutput(); err != nil {
			t.Fatalf("create unrelated rule: %v %s", err, out)
		}
		out, err := exec.Command(family, "-w", "2", "-t", "raw", "-S", "UNRELATED_TEST").Output()
		if err != nil {
			t.Fatal(err)
		}
		foreign[family] = string(out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	firewall := NewFirewall(func(ip netip.Addr) bool { return ip.String() == "192.0.2.99" })
	if err := firewall.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if err := firewall.Ensure(ctx); err != nil {
		t.Fatalf("idempotent setup: %v", err)
	}
	if err := firewall.Block(ctx, netip.MustParseAddr("192.0.2.99")); err == nil {
		t.Fatal("protected address accepted")
	}
	for _, tc := range []struct{ network, source, destination string }{
		{"tcp4", "192.0.2.33", "198.51.100.33:39997"},
		{"tcp6", "2001:db8::34", "[2001:db8::33]:39997"},
	} {
		t.Run(tc.network, func(t *testing.T) {
			listener, err := net.Listen(tc.network, tc.destination)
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
			dial := func() error {
				d := net.Dialer{Timeout: 400 * time.Millisecond, LocalAddr: &net.TCPAddr{IP: net.ParseIP(tc.source)}}
				conn, err := d.DialContext(ctx, tc.network, tc.destination)
				if conn != nil {
					_ = conn.Close()
				}
				return err
			}
			if err := dial(); err != nil {
				t.Fatalf("baseline: %v", err)
			}
			address := netip.MustParseAddr(tc.source)
			if err := firewall.Block(ctx, address); err != nil {
				t.Fatal(err)
			}
			family := "ip6tables"
			if address.Is4() {
				family = "iptables"
			}
			if listing, err := exec.Command(family, "-w", "2", "-t", "raw", "-S", firewallChain).Output(); err != nil {
				t.Fatal(err)
			} else {
				t.Logf("isolated owned chain: %s", listing)
			}
			if err := firewall.Block(ctx, address); err != nil {
				t.Fatalf("idempotent block: %v", err)
			}
			if err := dial(); err == nil {
				t.Fatal("blocked address connected")
			}
			anyIP := "::"
			if address.Is4() {
				anyIP = "0.0.0.0"
			}
			udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(netip.MustParseAddrPort(tc.destination).Addr().String()), Port: 39997})
			if err != nil {
				t.Fatal(err)
			}
			defer udp.Close()
			probeUDP := func() bool {
				c, err := net.DialUDP("udp", &net.UDPAddr{IP: net.ParseIP(tc.source)}, udp.LocalAddr().(*net.UDPAddr))
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				if _, err = c.Write([]byte("test")); err != nil {
					t.Fatal(err)
				}
				udp.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
				_, _, err = udp.ReadFromUDP(make([]byte, 32))
				return err == nil
			}
			for _, ip := range []string{tc.source, anyIP} {
				for _, proto := range []string{"tcp", "udp"} {
					rs := portpolicy.Rules{{IP: ip, Protocol: proto, Port: 39997}}
					for range 2 {
						if err := firewall.reconcile(ctx, []netip.Addr{address}, rs); err != nil {
							t.Fatal(err)
						}
					}
					if (dial() == nil) != (proto == "tcp") || probeUDP() != (proto == "udp") {
						t.Fatalf("incorrect exception for %v", rs)
					}
					rs[0].Port++
					if err := firewall.reconcile(ctx, []netip.Addr{address}, rs); err != nil {
						t.Fatal(err)
					}
					if dial() == nil || probeUDP() {
						t.Fatal("wrong port bypassed ban")
					}
				}
			}
			if err := firewall.Reconcile(ctx, []netip.Addr{address}); err != nil {
				t.Fatal(err)
			}
			if dial() == nil || probeUDP() {
				t.Fatal("removed rule still active")
			}
			if err := firewall.Unblock(ctx, address); err != nil {
				t.Fatal(err)
			}
			if err := dial(); err != nil {
				t.Fatalf("unblocked address did not reconnect: %v", err)
			}
		})
	}
	const snapshot = "# frontiercloud-ip-security-v1\n192.0.2.33\t1010\n2001:db8::34\t0\n192.0.2.99\t0\n"
	if err := firewall.ReconcileEdgeSnapshot(ctx, strings.NewReader(snapshot), time.Unix(1000, 0)); err != nil {
		t.Fatalf("reconcile policy: %v", err)
	}
	if err := firewall.ReconcileEdgeSnapshot(ctx, strings.NewReader(snapshot+"broken"), time.Unix(1010, 0)); err == nil {
		t.Fatal("incomplete snapshot replaced active bans")
	}
	if err := firewall.ReconcileEdgeSnapshot(ctx, strings.NewReader("# frontiercloud-ip-security-v1\n192.0.2.33\t101"), time.Unix(1000, 0)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated numeric expiry: %v", err)
	}
	for _, tc := range []struct{ family, source string }{{"iptables", "192.0.2.33"}, {"ip6tables", "2001:db8::34"}} {
		if err := exec.Command(tc.family, "-w", "2", "-t", "raw", "-C", firewallChain, "-s", tc.source, "-m", "comment", "--comment", firewallMarker, "-j", "DROP").Run(); err != nil {
			t.Fatalf("reconciled rule missing for %s: %v", tc.source, err)
		}
	}
	if err := exec.Command("iptables", "-w", "2", "-t", "raw", "-C", firewallChain, "-s", "192.0.2.99", "-m", "comment", "--comment", firewallMarker, "-j", "DROP").Run(); err == nil {
		t.Fatal("protected address present in reconciled policy")
	}
	if err := firewall.ReconcileEdgeSnapshot(ctx, strings.NewReader(snapshot), time.Unix(1010, 0)); err != nil {
		t.Fatal(err)
	}
	v4, err := readOwnedFirewallChain(ctx, "iptables")
	if err != nil || len(v4) != 0 {
		t.Fatalf("temporary ban at expiry: %v %v", v4, err)
	}
	v6, err := readOwnedFirewallChain(ctx, "ip6tables")
	if err != nil || len(v6) != 1 || v6[0].String() != "2001:db8::34" {
		t.Fatalf("permanent ban after temporary expiry: %v %v", v6, err)
	}
	if err := firewall.Reconcile(ctx, nil); err != nil {
		t.Fatalf("clear prior projection: %v", err)
	}
	if err := exec.Command("iptables", "-w", "2", "-t", "raw", "-C", firewallChain, "-s", "192.0.2.33", "-m", "comment", "--comment", firewallMarker, "-j", "DROP").Run(); err == nil {
		t.Fatal("removed address remained blocked")
	}
	if out, err := exec.Command("iptables", "-w", "2", "-t", "raw", "-I", firewallChain, "1", "-s", "203.0.113.9", "-j", "RETURN").CombinedOutput(); err != nil {
		t.Fatalf("insert isolated unknown rule: %v %s", err, out)
	}
	if err := firewall.Reconcile(ctx, nil); err == nil {
		t.Fatal("reconcile overwrote an unknown rule")
	}
	if err := exec.Command("iptables", "-w", "2", "-t", "raw", "-C", firewallChain, "-s", "203.0.113.9", "-j", "RETURN").Run(); err != nil {
		t.Fatal("unknown rule was changed")
	}
	if out, err := exec.Command("iptables", "-w", "2", "-t", "raw", "-D", firewallChain, "-s", "203.0.113.9", "-j", "RETURN").CombinedOutput(); err != nil {
		t.Fatalf("remove isolated test rule: %v %s", err, out)
	}
	for family, before := range foreign {
		after, err := exec.Command(family, "-w", "2", "-t", "raw", "-S", "UNRELATED_TEST").Output()
		if err != nil || string(after) != before {
			t.Fatalf("unrelated %s rules changed: %v", family, err)
		}
	}
}

func TestPolicyRestartInIsolatedNamespace(t *testing.T) {
	if os.Getenv("FRONTIERCLOUD_TEST_NFLOG_NAMESPACE") != "1" {
		t.Skip("requires isolated network namespace")
	}
	host, err := os.Readlink("/proc/1/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Readlink("/proc/self/ns/net")
	if err != nil || current == host {
		t.Fatal("requires isolated network namespace")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	guard := func(netip.Addr) bool { return false }
	first := NewFirewall(guard)
	temporary := netip.MustParseAddr("192.0.2.80")
	permanent := netip.MustParseAddr("192.0.2.81")
	if err := first.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if err := first.Reconcile(ctx, []netip.Addr{temporary, permanent}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	data := "# frontiercloud-ip-security-v1\n192.0.2.80\t1\n192.0.2.81\t0\n"
	if err := os.WriteFile(filepath.Join(dir, "active-bans.tsv"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	done := make(chan error, 1)
	go func() { done <- NewFirewall(guard).RunEdgePolicy(ctx, root, time.Second) }()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("policy exit: %v", err)
		}
	}()
	for ctx.Err() == nil {
		rows, err := readOwnedFirewallChain(ctx, "iptables")
		if err == nil && len(rows) == 1 && rows[0] == permanent {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("restarted worker did not reconcile expired and permanent rules")
}
