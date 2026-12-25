//go:build linux

package hostsecurity

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
)

// Read the Docker-owned iptables NAT chain in the host network namespace.
// Unsupported or missing chains disable classification for the whole snapshot.
func dockerNATPorts(ctx context.Context, ipv6 bool) ([]Listener, error) {
	family := "iptables"
	if ipv6 {
		family = "ip6tables"
	}
	cmd := exec.CommandContext(ctx, family, "-w", "2", "-t", "nat", "-S", "DOCKER")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ports, err := parseDockerNAT(out, ipv6)
	_ = out.Close()
	waitErr := cmd.Wait()
	if err != nil {
		return nil, err
	}
	return ports, waitErr
}

func parseDockerNAT(input io.Reader, ipv6 bool) ([]Listener, error) {
	invalid := errors.New("unsupported Docker NAT publication rules")
	s := bufio.NewScanner(input)
	if !s.Scan() || s.Text() != "-N DOCKER" {
		return nil, invalid
	}
	var ports []Listener
	for count := 0; s.Scan(); count++ {
		fields := strings.Fields(s.Text())
		if count >= 4096 || len(fields) < 4 || fields[0] != "-A" || fields[1] != "DOCKER" {
			return nil, invalid
		}
		if fields[len(fields)-2] == "-j" && fields[len(fields)-1] == "RETURN" {
			continue
		}
		addr := netip.IPv4Unspecified()
		if ipv6 {
			addr = netip.IPv6Unspecified()
		}
		var protocol, action, target string
		var port uint64
		for i := 2; i < len(fields); {
			if fields[i] == "!" {
				if i+2 >= len(fields) || fields[i+1] != "-i" {
					return nil, invalid
				}
				i += 3
				continue
			}
			if i+1 >= len(fields) {
				return nil, invalid
			}
			key, val := fields[i], fields[i+1]
			switch key {
			case "-d":
				prefix, err := netip.ParsePrefix(val)
				if err != nil || prefix.Addr().Is6() != ipv6 || prefix.Bits() != prefix.Addr().BitLen() {
					return nil, invalid
				}
				addr = prefix.Addr()
			case "-p":
				protocol = val
			case "-m":
				if val != "tcp" && val != "udp" {
					return nil, invalid
				}
			case "--dport":
				n, err := strconv.ParseUint(val, 10, 16)
				if err != nil || n == 0 {
					return nil, invalid
				}
				port = n
			case "-j":
				action = val
			case "--to-destination":
				target = val
			default:
				return nil, invalid
			}
			i += 2
		}
		if action != "DNAT" || target == "" || port == 0 || protocol != "tcp" && protocol != "udp" {
			return nil, invalid
		}
		ports = append(ports, Listener{Protocol: protocol, Address: addr, Port: uint16(port), familySpecific: true})
	}
	return ports, s.Err()
}
