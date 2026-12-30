//go:build linux

package hostsecurity

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCaptureReconcileRecoversOnlyAfterBothChainsAreVerified(t *testing.T) {
	// Simulate existing chains and record each restore, including IPv4 rollback.
	// The test process and all children can only find the fixtures on PATH.
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CAPTURE_FAULT", "")
	const list = `#!/bin/sh
case "$5:$6" in
    -N:FRONTIERCLOUD_SCAN) exit 1 ;;
    -C:PREROUTING) exit 0 ;;
    -S:PREROUTING)
        echo '-A PREROUTING -m comment --comment frontiercloud-host-bans-v1 -j FRONTIERCLOUD_BANS'
        echo '-A PREROUTING -m comment --comment frontiercloud-host-scan-v1 -j FRONTIERCLOUD_SCAN'
        if [ "$CAPTURE_FAULT" = duplicate ]; then echo '-A PREROUTING -j FRONTIERCLOUD_SCAN'; fi ;;
    -S:FRONTIERCLOUD_SCAN)
        echo '-N FRONTIERCLOUD_SCAN'
        if [ "$CAPTURE_FAULT" = unowned ] && [ "${0##*/}" = ip6tables ]; then
            echo '-A FRONTIERCLOUD_SCAN -m comment --comment other -j RETURN'
        fi
        echo '-A FRONTIERCLOUD_SCAN -m comment --comment frontiercloud-host-scan-v1 -j RETURN' ;;
    *) exit 2 ;;
esac
`
	const restore = `#!/bin/sh
action=rollback
while IFS= read -r line; do
    case "$line" in *"--nflog-group 55 "*) action=apply ;; esac
done
echo "${0##*/} $action" >> "$PATH/updates"
if [ "$CAPTURE_FAULT" = restore ] && [ "${0##*/}" = ip6tables-restore ]; then exit 1; fi
`
	for name, script := range map[string]string{
		"iptables": list, "ip6tables": list, "iptables-restore": restore, "ip6tables-restore": restore,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	rules := NewCaptureRules(55)
	if err := rules.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	const apply = "iptables-restore apply\nip6tables-restore apply\n"
	updates := filepath.Join(dir, "updates")
	for _, step := range []struct{ fault, want string }{
		{"restore", apply + "iptables-restore rollback\n"},
		{"unowned", ""},
		{"duplicate", ""},
		{"", apply},
	} {
		t.Setenv("CAPTURE_FAULT", step.fault)
		if err := os.WriteFile(updates, nil, 0600); err != nil {
			t.Fatal(err)
		}
		err := rules.Reconcile(t.Context(), Exposure{})
		if (err != nil) != (step.fault != "") {
			t.Fatalf("fault %q: unexpected reconcile result %v", step.fault, err)
		}
		got, err := os.ReadFile(updates)
		if err != nil || string(got) != step.want {
			t.Fatalf("fault %q: got writes %q, want %q, err %v", step.fault, got, step.want, err)
		}
	}
}
