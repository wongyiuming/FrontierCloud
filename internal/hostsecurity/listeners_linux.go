//go:build linux

// Package hostsecurity identifies host network exposure for IP protection.
package hostsecurity

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Listener is a socket's local address and transport. Wildcard addresses match
// every address of the same IP family.
type Listener struct {
	Protocol string
	Address  netip.Addr
	Port     uint16
	// Docker publishes a specific address family, even for a wildcard.
	familySpecific bool
}

// ReadListeners reads all four kernel socket tables as one snapshot. If a
// table cannot be read, callers must not treat the missing ports as closed.
func ReadListeners(procRoot string) ([]Listener, error) {
	tables := []struct {
		name, protocol string
		ipv6           bool
	}{{"tcp", "tcp", false}, {"tcp6", "tcp", true}, {"udp", "udp", false}, {"udp6", "udp", true}}
	var listeners []Listener
	for _, table := range tables {
		file, err := os.Open(filepath.Join(procRoot, "net", table.name))
		if err != nil {
			return nil, fmt.Errorf("read %s listeners: %w", table.name, err)
		}
		items, parseErr := parseSocketTable(file, table.protocol, table.ipv6)
		closeErr := file.Close()
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s listeners: %w", table.name, parseErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		listeners = append(listeners, items...)
	}
	return listeners, nil
}

func parseSocketTable(input io.Reader, protocol string, ipv6 bool) ([]Listener, error) {
	scanner := bufio.NewScanner(input)
	if !scanner.Scan() {
		return nil, fmt.Errorf("missing table header")
	}
	header := strings.Fields(scanner.Text())
	if len(header) < 4 || header[0] != "sl" || header[1] != "local_address" ||
		(header[2] != "rem_address" && header[2] != "remote_address") || header[3] != "st" {
		return nil, fmt.Errorf("unexpected socket table header")
	}
	var listeners []Listener
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			return nil, fmt.Errorf("malformed socket row")
		}
		state, err := strconv.ParseUint(fields[3], 16, 8)
		if len(fields[3]) != 2 || err != nil {
			return nil, fmt.Errorf("malformed socket state")
		}
		if protocol == "tcp" && state != 0x0a {
			continue
		}
		address, portText, ok := strings.Cut(fields[1], ":")
		if !ok || len(portText) != 4 {
			return nil, fmt.Errorf("malformed local socket")
		}
		raw, err := hex.DecodeString(address)
		if err != nil || (!ipv6 && len(raw) != 4) || (ipv6 && len(raw) != 16) {
			return nil, fmt.Errorf("malformed local address")
		}
		for i := 0; i < len(raw); i += 4 {
			binary.BigEndian.PutUint32(raw[i:i+4], binary.NativeEndian.Uint32(raw[i:i+4]))
		}
		ip, ok := netip.AddrFromSlice(raw)
		port, portErr := strconv.ParseUint(portText, 16, 16)
		if !ok || portErr != nil || port == 0 {
			return nil, fmt.Errorf("invalid local socket")
		}
		listeners = append(listeners, Listener{Protocol: protocol, Address: ip.Unmap(), Port: uint16(port)})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return listeners, nil
}

// Matches reports whether a listener covers the supplied destination. Docker
// DNAT rules and configured ports must be considered separately by the caller.
func (l Listener) Matches(protocol string, address netip.Addr, port uint16) bool {
	address = address.Unmap()
	if l.Protocol != protocol || l.Port != port {
		return false
	}
	// /proc does not report IPV6_V6ONLY. Treat an IPv6 wildcard socket as
	// potentially dual-stack so that a valid IPv4 listener is never banned.
	if !l.familySpecific && l.Address.Is6() && l.Address.IsUnspecified() {
		return true
	}
	return l.Address.Is4() == address.Is4() && (l.Address.IsUnspecified() || l.Address == address)
}
