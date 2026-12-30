//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const captureChain = "FRONTIERCLOUD_SCAN"
const captureMarker = "frontiercloud-host-scan-v1"

// CaptureRules installs only a project-owned, bounded NFLOG capture chain.
// This is a host-side component; it must never run inside a product container.
type CaptureRules struct {
	mu          sync.Mutex
	group       uint16
	initialized bool
}

func NewCaptureRules(group uint16) *CaptureRules {
	if group == 0 {
		return nil
	}
	return &CaptureRules{group: group}
}

func captureListing(ctx context.Context, family string) ([]string, error) {
	cmd := exec.CommandContext(ctx, family, "-w", "2", "-t", "raw", "-S", captureChain)
	output := &boundedFirewallOutput{}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("read host capture chain: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	marker := "-A " + captureChain + " -m comment --comment " + captureMarker + " -j RETURN"
	if len(lines) < 2 || lines[0] != "-N "+captureChain || lines[len(lines)-1] != marker {
		return nil, errors.New("host capture chain has no terminal ownership marker")
	}
	for _, line := range lines[1 : len(lines)-1] {
		parts := strings.Fields(line)
		if len(parts) < 8 || parts[0] != "-A" || parts[1] != captureChain {
			return nil, errors.New("host capture chain contains an unknown rule")
		}
		marked, target := false, ""
		for i := 2; i+1 < len(parts); i++ {
			if parts[i] == "--comment" && strings.Trim(parts[i+1], `"`) == captureMarker {
				marked = true
			}
			if parts[i] == "-j" {
				target = parts[i+1]
			}
		}
		if !marked || target != "RETURN" && target != "NFLOG" {
			return nil, errors.New("host capture chain contains an unowned rule")
		}
	}
	return append([]string(nil), lines[1:]...), nil
}

func ensureCaptureFamily(ctx context.Context, family string) error {
	created, err := firewallCommand(ctx, family, "-N", captureChain)
	if err != nil {
		return err
	}
	marker := []string{"-m", "comment", "--comment", captureMarker, "-j", "RETURN"}
	if created {
		ok, err := firewallCommand(ctx, family, append([]string{"-A", captureChain}, marker...)...)
		if err != nil || !ok {
			return errors.New("could not initialize host capture chain")
		}
	} else if _, err := captureListing(ctx, family); err != nil {
		return err
	}
	banJump := []string{"-m", "comment", "--comment", firewallMarker, "-j", firewallChain}
	if ok, err := firewallCommand(ctx, family, append([]string{"-C", "PREROUTING"}, banJump...)...); err != nil || !ok {
		return errors.New("host ban chain is not attached")
	}
	jump := []string{"-m", "comment", "--comment", captureMarker, "-j", captureChain}
	ok, err := firewallCommand(ctx, family, append([]string{"-C", "PREROUTING"}, jump...)...)
	if err != nil {
		return err
	}
	if !ok {
		ok, err = firewallCommand(ctx, family, append([]string{"-I", "PREROUTING", "2"}, jump...)...)
		if err != nil || !ok {
			return errors.New("could not attach host capture chain")
		}
	}
	return verifyCaptureOrder(ctx, family)
}

func verifyCaptureOrder(ctx context.Context, family string) error {
	// The ban projection must precede capture so already-blocked floods never
	// enter userspace. Refuse to enable on an unexpected host rule order.
	cmd := exec.CommandContext(ctx, family, "-w", "2", "-t", "raw", "-S", "PREROUTING")
	output := &boundedFirewallOutput{}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return err
	}
	var rules []string
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.HasPrefix(line, "-A PREROUTING ") {
			rules = append(rules, line)
		}
	}
	banRule := "-A PREROUTING -m comment --comment " + firewallMarker + " -j " + firewallChain
	scanRule := "-A PREROUTING -m comment --comment " + captureMarker + " -j " + captureChain
	if len(rules) < 2 || rules[0] != banRule || rules[1] != scanRule {
		return errors.New("host firewall capture order is unsafe")
	}
	for _, rule := range rules[2:] {
		fields := strings.Fields(rule)
		for i := 0; i+1 < len(fields); i++ {
			if (fields[i] == "-j" || fields[i] == "-g") && (fields[i+1] == captureChain || fields[i+1] == firewallChain) {
				return errors.New("host firewall contains an additional project chain attachment")
			}
		}
	}
	return nil
}

func (c *CaptureRules) Ensure(ctx context.Context) error {
	if c == nil || ctx == nil {
		return errors.New("invalid host capture rules")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initialized = false
	for _, family := range []string{"iptables", "ip6tables"} {
		if err := ensureCaptureFamily(ctx, family); err != nil {
			return err
		}
	}
	c.initialized = true
	return nil
}

func captureRestore(ctx context.Context, binary string, rules []string) error {
	body := "*raw\n-F " + captureChain + "\n" + strings.Join(rules, "\n") + "\nCOMMIT\n"
	cmd := exec.CommandContext(ctx, binary, "--wait", "2", "--noflush")
	cmd.Stdin = strings.NewReader(body)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("replace host capture rules: %w", err)
	}
	return nil
}

func (c *CaptureRules) captureFamilyPlan(ports []PublishedPort) []string {
	rules := make([]string, 0, len(ports)+3)
	for _, port := range ports {
		rules = append(rules, "-A "+captureChain+" -d "+port.Destination.String()+" -p "+port.Protocol+" --dport "+strconv.Itoa(int(port.Port))+" -m comment --comment "+captureMarker+" -j RETURN")
	}
	for _, protocol := range []string{"tcp", "udp"} {
		match := ""
		if protocol == "tcp" {
			match = " --syn"
		}
		rules = append(rules, "-A "+captureChain+" -p "+protocol+match+" -m addrtype --dst-type LOCAL -m comment --comment "+captureMarker+" -j NFLOG --nflog-group "+strconv.Itoa(int(c.group))+" --nflog-range 512")
	}
	return append(rules, "-A "+captureChain+" -m comment --comment "+captureMarker+" -j RETURN")
}

// Reconcile updates capture exclusions only from a complete current port
// snapshot. Callers must keep their detector disabled on any returned error.
func (c *CaptureRules) Reconcile(ctx context.Context, exposure Exposure) error {
	if c == nil || ctx == nil {
		return errors.New("invalid host capture rules")
	}
	ipv4, ipv6, err := exposure.CapturePlan()
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.initialized {
		return errors.New("host capture rules are not ready")
	}
	// Keep lifecycle state separate from the last refresh. Every periodic
	// attempt verifies both attachments and both chains before any write.
	for _, family := range []string{"iptables", "ip6tables"} {
		if err := verifyCaptureOrder(ctx, family); err != nil {
			return err
		}
	}
	oldIPv4, err := captureListing(ctx, "iptables")
	if err != nil {
		return err
	}
	if _, err := captureListing(ctx, "ip6tables"); err != nil {
		return err
	}
	if err := captureRestore(ctx, "iptables-restore", c.captureFamilyPlan(ipv4)); err != nil {
		return err
	}
	if err := captureRestore(ctx, "ip6tables-restore", c.captureFamilyPlan(ipv6)); err != nil {
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if rollbackErr := captureRestore(rollback, "iptables-restore", oldIPv4); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("restore prior IPv4 capture rules: %w", rollbackErr))
		}
		return err
	}
	return nil
}
