//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestEdgePolicyRecoversAfterInitialRestoreFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	// An existing IPv4 ban must survive every poll. An empty IPv6 chain
	// forces every successful poll to reapply the IPv6 ban. Record
	// fallback only after two writes with the source missing, so a poll
	// already in flight at removal cannot satisfy the assertion by itself.
	const list = `#!/bin/sh
case "$5:$6" in
    -N:FRONTIERCLOUD_BANS) exit 1 ;;
    -C:FRONTIERCLOUD_BANS|-C:PREROUTING) exit 0 ;;
    -S:FRONTIERCLOUD_BANS)
        echo '-N FRONTIERCLOUD_BANS'
        if [ "${0##*/}" = iptables ]; then
            echo '-A FRONTIERCLOUD_BANS -s 192.0.2.2/32 -m comment --comment frontiercloud-host-bans-v1 -j DROP'
        fi
        echo '-A FRONTIERCLOUD_BANS -m comment --comment frontiercloud-host-bans-v1 -j RETURN' ;;
    *) exit 2 ;;
esac
`
	const restore = `#!/bin/sh
found=no
while IFS= read -r line; do
    case "$line" in *" -s 2001:db8::42 "*" -j DROP") found=yes ;; esac
done
[ "$found" = yes ] || exit 2
if [ ! -f "$PATH/failed" ]; then
    : > "$PATH/failed"
    exit 1
elif [ -f "$PATH/active-bans.tsv" ]; then
    : > "$PATH/applied"
elif [ -f "$PATH/missing" ]; then
    : > "$PATH/fallback"
else
    : > "$PATH/missing"
fi
`
	for name, script := range map[string]string{
		"iptables": list, "ip6tables": list, "ip6tables-restore": restore,
		"iptables-restore": "#!/bin/sh\n: > \"$PATH/replaced-ipv4\"\nexit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const name = "active-bans.tsv"
	if err := root.WriteFile(name, []byte("# frontiercloud-ip-security-v1\n192.0.2.2\t0\n2001:db8::42\t0\n192.0.2.5\t0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var ready atomic.Bool
	unavailable := make(chan struct{}, 1)
	self := map[netip.Addr]bool{netip.MustParseAddr("192.0.2.5"): true}
	f := NewFirewallWithSelfIPs(func() map[netip.Addr]bool {
		if ready.Load() {
			return self
		}
		select {
		case unavailable <- struct{}{}:
		default:
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- f.RunEdgePolicy(ctx, root, 20*time.Millisecond)
	}()
	defer func() { cancel(); <-done }()

	waitForMissingSelfIPs := func() {
		t.Helper()
		// The worker must survive missing self-addresses across multiple polls.
		for range 3 {
			select {
			case <-unavailable:
			case err := <-done:
				t.Fatalf("stopped without self-addresses: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if f.PolicyState(time.Now()) != "unavailable" {
			t.Fatal("healthy without self-addresses")
		}
	}
	wait := func(state, marker string) {
		t.Helper()
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case err := <-done:
				t.Fatalf("policy stopped while waiting for %s: %v", marker, err)
			case <-ctx.Done():
				t.Fatalf("waiting for %s, state %s: %v", marker, f.PolicyState(time.Now()), ctx.Err())
			case <-tick.C:
				if _, err := root.Stat(marker); err == nil && f.PolicyState(time.Now()) == state {
					return
				}
			}
		}
	}
	waitForMissingSelfIPs()
	ready.Store(true)
	wait("healthy", "applied")
	if got := f.PolicyState(time.Now().Add(time.Minute)); got != "stale" {
		t.Fatalf("stale policy reported %q", got)
	}
	if err := root.Rename(name, "saved"); err != nil {
		t.Fatal(err)
	}
	wait("unavailable", "fallback")
	ready.Store(false)
	waitForMissingSelfIPs()
	if err := root.Rename("saved", name); err != nil {
		t.Fatal(err)
	}
	waitForMissingSelfIPs()
	ready.Store(true)
	wait("healthy", "applied")
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("stop: %v", err)
	}
	if got := f.PolicyState(time.Now()); got != "unavailable" {
		t.Fatalf("stopped policy reported %q", got)
	}
	if _, err := root.Stat("replaced-ipv4"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected IPv4 replacement: %v", err)
	}
}
