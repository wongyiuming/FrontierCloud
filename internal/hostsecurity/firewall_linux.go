//go:build linux

package hostsecurity

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
	"io"
	"net/netip"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const firewallChain = "FRONTIERCLOUD_BANS"
const firewallMarker = "frontiercloud-host-bans-v1"

var errSelfIPsUnavailable = errors.New("host self-address snapshot unavailable")

type addressProtection func(netip.Addr) bool

// Firewall projects authoritative IP bans onto a dedicated host chain. It
// never flushes or changes unrelated rules. A caller must authenticate policy
// updates, protect node/whitelist addresses and reconcile durable state.
type Firewall struct {
	mu            sync.Mutex
	protection    func() addressProtection
	ready         bool
	needsSync     bool
	policyApplied atomic.Pointer[time.Time]
}

func NewFirewall(protected func(netip.Addr) bool) *Firewall {
	if protected == nil {
		return nil
	}
	return &Firewall{protection: func() addressProtection { return protected }}
}

// NewFirewallWithSelfIPs uses one immutable set of local addresses for both
// families. No policy, including a fallback, may replace rules without it.
func NewFirewallWithSelfIPs(snapshot func() map[netip.Addr]bool) *Firewall {
	if snapshot == nil {
		return nil
	}
	return &Firewall{protection: func() addressProtection {
		ips := snapshot()
		if len(ips) == 0 {
			return nil
		}
		return func(ip netip.Addr) bool { return ips[ip.Unmap()] }
	}}
}

func firewallCommand(ctx context.Context, family string, args ...string) (bool, error) {
	args = append([]string{"-w", "2", "-t", "raw"}, args...)
	cmd := exec.CommandContext(ctx, family, args...)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil {
			return false, nil
		}
		return false, fmt.Errorf("host firewall command failed: %w", err)
	}
	return true, nil
}

func ensureFirewallFamily(ctx context.Context, family string) error {
	created, err := firewallCommand(ctx, family, "-N", firewallChain)
	if err != nil {
		return err
	}
	marker := []string{"-m", "comment", "--comment", firewallMarker, "-j", "RETURN"}
	if created {
		ok, err := firewallCommand(ctx, family, append([]string{"-A", firewallChain}, marker...)...)
		if err != nil || !ok {
			return errors.New("could not initialize host firewall chain")
		}
	} else {
		ok, err := firewallCommand(ctx, family, append([]string{"-C", firewallChain}, marker...)...)
		if err != nil || !ok {
			return errors.New("existing host firewall chain has no ownership marker")
		}
	}
	jump := []string{"-m", "comment", "--comment", firewallMarker, "-j", firewallChain}
	ok, err := firewallCommand(ctx, family, append([]string{"-C", "PREROUTING"}, jump...)...)
	if err != nil {
		return err
	}
	if !ok {
		ok, err = firewallCommand(ctx, family, append([]string{"-I", "PREROUTING", "1"}, jump...)...)
		if err != nil || !ok {
			return errors.New("could not attach host firewall chain")
		}
	}
	return nil
}

// Ensure initializes IPv4 and IPv6 projections before any block is allowed.
func (f *Firewall) Ensure(ctx context.Context) error {
	if f == nil || ctx == nil {
		return errors.New("invalid host firewall")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ready = false
	for _, family := range []string{"iptables", "ip6tables"} {
		if err := ensureFirewallFamily(ctx, family); err != nil {
			return err
		}
	}
	f.ready = true
	f.needsSync = false
	return nil
}

func (f *Firewall) change(ctx context.Context, address netip.Addr, block bool) error {
	if f == nil || ctx == nil || !address.IsValid() || address.Zone() != "" {
		return errors.New("invalid host firewall address")
	}
	address = address.Unmap()
	if address.IsUnspecified() || address.IsMulticast() || address.IsLoopback() {
		return errors.New("host firewall address is protected")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ready || f.needsSync {
		return errors.New("host firewall is not ready")
	}
	protected := f.protection()
	if protected == nil {
		return errSelfIPsUnavailable
	}
	if block && protected(address) {
		return errors.New("host firewall address is protected")
	}
	family := "ip6tables"
	if address.Is4() {
		family = "iptables"
	}
	rule := []string{"-s", address.String(), "-m", "comment", "--comment", firewallMarker, "-j", "DROP"}
	exists, err := firewallCommand(ctx, family, append([]string{"-C", firewallChain}, rule...)...)
	if err != nil {
		return err
	}
	if exists == block {
		return nil
	}
	operation := []string{"-D", firewallChain}
	if block {
		var ports portpolicy.Rules
		if _, err := readChain(ctx, family, &ports); err != nil {
			return err
		}
		operation = []string{"-I", firewallChain, strconv.Itoa(1 + len(ports))}
	}
	ok, err := firewallCommand(ctx, family, append(operation, rule...)...)
	if err != nil || !ok {
		return errors.New("host firewall rule update failed")
	}
	return nil
}

func (f *Firewall) Block(ctx context.Context, address netip.Addr) error {
	return f.change(ctx, address, true)
}

func (f *Firewall) Unblock(ctx context.Context, address netip.Addr) error {
	return f.change(ctx, address, false)
}

type boundedFirewallOutput struct{ bytes.Buffer }

func (b *boundedFirewallOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 4<<20 {
		return 0, errors.New("host firewall chain listing exceeds limit")
	}
	return b.Buffer.Write(p)
}

// verifyOwnedFirewallChain refuses to replace a chain containing a rule that
// is not one of this agent's exact host-address drops or its terminal marker.
func readOwnedFirewallChain(ctx context.Context, family string) ([]netip.Addr, error) {
	return readChain(ctx, family, nil)
}
func readChain(ctx context.Context, family string, ports *portpolicy.Rules) ([]netip.Addr, error) {
	cmd := exec.CommandContext(ctx, family, "-w", "2", "-t", "raw", "-S", firewallChain)
	output := &boundedFirewallOutput{}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("read host firewall chain: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) < 2 || lines[0] != "-N "+firewallChain {
		return nil, errors.New("unexpected host firewall chain")
	}
	marker := "-A " + firewallChain + " -m comment --comment " + firewallMarker + " -j RETURN"
	if lines[len(lines)-1] != marker {
		return nil, errors.New("host firewall marker is absent or not last")
	}
	var addresses []netip.Addr
	for _, line := range lines[1 : len(lines)-1] {
		if strings.HasSuffix(line, " -j RETURN") && len(addresses) == 0 && ports != nil {
			rule, ok := parseReturn(line, family == "iptables")
			if !ok || len(*ports) >= portpolicy.Limit {
				return nil, errors.New("unowned host exception")
			}
			*ports = append(*ports, rule)
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 10 || parts[0] != "-A" || parts[1] != firewallChain || parts[2] != "-s" || parts[4] != "-m" || parts[5] != "comment" || parts[6] != "--comment" || strings.Trim(parts[7], `"`) != firewallMarker || parts[8] != "-j" || parts[9] != "DROP" {
			return nil, errors.New("host firewall chain has an unowned rule")
		}
		prefix, err := netip.ParsePrefix(parts[3])
		if err != nil || prefix.Bits() != prefix.Addr().BitLen() || prefix.Addr().Is4() != (family == "iptables") {
			return nil, errors.New("host firewall chain has a non-host source")
		}
		addresses = append(addresses, prefix.Addr())
	}
	return addresses, nil
}

// ReconcileEdgeSnapshot consumes the Master's existing atomically published
// active-bans.tsv. The caller supplies a trusted local file or authenticated
// node response. Re-reading the same snapshot also releases expired bans.
func (f *Firewall) ReconcileEdgeSnapshot(ctx context.Context, input io.Reader, now time.Time) error {
	return f.reconcileSnapshot(ctx, input, now, nil)
}
func (f *Firewall) reconcileSnapshot(ctx context.Context, input io.Reader, now time.Time, ports portpolicy.Rules) error {
	if input == nil || now.IsZero() {
		return errors.New("invalid edge policy source")
	}
	rows := bufio.NewScanner(input)
	// The publisher terminates every row, including the header. A truncated
	// expiry can still parse as a valid integer and prematurely lift a ban.
	rows.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if atEOF && len(data) > 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	})
	if !rows.Scan() || rows.Text() != "# frontiercloud-ip-security-v1" {
		return errors.New("invalid edge policy header")
	}
	var active []netip.Addr
	for n := 0; rows.Scan(); n++ {
		host, expiry, ok := strings.Cut(rows.Text(), "\t")
		address, addrErr := netip.ParseAddr(host)
		until, timeErr := strconv.ParseInt(expiry, 10, 64)
		if !ok || n >= 10000 || addrErr != nil || address.Zone() != "" || timeErr != nil || until < 0 {
			return errors.New("invalid edge policy row")
		}
		if until == 0 || until > now.Unix() {
			active = append(active, address)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return f.reconcile(ctx, active, ports)
}

func restoreFirewallFamily(ctx context.Context, binary string, addresses []netip.Addr, ports portpolicy.Rules) error {
	var body strings.Builder
	body.WriteString("*raw\n-F " + firewallChain + "\n")
	for _, r := range ports {
		body.WriteString(returnLine(r) + "\n")
	}
	for _, address := range addresses {
		body.WriteString("-A " + firewallChain + " -s " + address.String() + " -m comment --comment " + firewallMarker + " -j DROP\n")
	}
	body.WriteString("-A " + firewallChain + " -m comment --comment " + firewallMarker + " -j RETURN\nCOMMIT\n")
	cmd := exec.CommandContext(ctx, binary, "--wait", "2", "--noflush")
	cmd.Stdin = strings.NewReader(body.String())
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("replace host firewall projection: %w", err)
	}
	return nil
}

// Reconcile replaces only this component's dedicated chains with a verified,
// current authoritative ban snapshot. Callers must authenticate the snapshot
// and reject expired or replayed generations before calling this function.
func (f *Firewall) Reconcile(ctx context.Context, addresses []netip.Addr) error {
	return f.reconcile(ctx, addresses, nil)
}
func (f *Firewall) reconcile(ctx context.Context, addresses []netip.Addr, ports portpolicy.Rules) error {
	if !ports.Valid() {
		return portpolicy.ErrInvalid
	}
	var rules4, rules6, prev4, prev6 portpolicy.Rules
	for _, r := range ports {
		if netip.MustParseAddr(r.IP).Is4() {
			rules4 = append(rules4, r)
		} else {
			rules6 = append(rules6, r)
		}
	}
	if f == nil || ctx == nil || len(addresses) > 10000 {
		return errors.New("invalid host firewall snapshot")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ready {
		return errors.New("host firewall is not ready")
	}
	protected := f.protection()
	if protected == nil {
		return errSelfIPsUnavailable
	}
	var ipv4, ipv6 []netip.Addr
	seen := make(map[netip.Addr]bool, len(addresses))
	for _, address := range addresses {
		if !address.IsValid() || address.Zone() != "" {
			return errors.New("invalid host firewall snapshot address")
		}
		address = address.Unmap()
		if address.IsUnspecified() || address.IsMulticast() || address.IsLoopback() {
			return errors.New("invalid host firewall snapshot address")
		}
		if seen[address] || protected(address) {
			continue
		}
		seen[address] = true
		if address.Is4() {
			ipv4 = append(ipv4, address)
		} else {
			ipv6 = append(ipv6, address)
		}
	}
	slices.SortFunc(ipv4, func(a, b netip.Addr) int { return a.Compare(b) })
	slices.SortFunc(ipv6, func(a, b netip.Addr) int { return a.Compare(b) })
	previousIPv4, err := readChain(ctx, "iptables", &prev4)
	if err != nil {
		return err
	}
	previousIPv6, err := readChain(ctx, "ip6tables", &prev6)
	if err != nil {
		return err
	}
	// A failed restore blocks incremental edits. The next full refresh can
	// still recover after verifying ownership of both chains again.
	f.needsSync = false
	changeIPv4 := !slices.Equal(previousIPv4, ipv4) || !slices.Equal(prev4, rules4)
	if changeIPv4 {
		if err := restoreFirewallFamily(ctx, "iptables-restore", ipv4, rules4); err != nil {
			f.needsSync = true
			return err
		}
	}
	if slices.Equal(previousIPv6, ipv6) && slices.Equal(prev6, rules6) {
		return nil
	}
	if err := restoreFirewallFamily(ctx, "ip6tables-restore", ipv6, rules6); err != nil {
		f.needsSync = true
		if !changeIPv4 {
			return err
		}
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if rollbackErr := restoreFirewallFamily(rollback, "iptables-restore", previousIPv4, prev4); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("restore prior IPv4 projection: %w", rollbackErr))
		}
		return err
	}
	return nil
}
