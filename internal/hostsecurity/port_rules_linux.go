//go:build linux

package hostsecurity

import (
	"fmt"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
	"net/netip"
	"strconv"
	"strings"
)

// RETURN skips only our ban chain. Never ACCEPT traffic on behalf of other
// firewalls. Match the public destination port before Docker DNAT.
func returnLine(r portpolicy.Rule) string {
	a := netip.MustParseAddr(r.IP)
	source := ""
	if !a.IsUnspecified() {
		source = " -s " + netip.PrefixFrom(a, a.BitLen()).String()
	}
	return fmt.Sprintf("-A %s%s -p %s -m %s --dport %d -m addrtype --dst-type LOCAL -m comment --comment %s -j RETURN", firewallChain, source, r.Protocol, r.Protocol, r.Port, firewallMarker)
}

// Require the exact rule shape emitted by this agent, including the local
// destination restriction. Do not adopt unrelated operator firewall rules.
func parseReturn(line string, v4 bool) (portpolicy.Rule, bool) {
	r := portpolicy.Rule{IP: "::"}
	if v4 {
		r.IP = "0.0.0.0"
	}
	parts := strings.Fields(line)
	if len(parts) < 10 {
		return r, false
	}
	if parts[2] == "-s" {
		p, e := netip.ParsePrefix(parts[3])
		if e != nil || p.Addr().Is4() != v4 {
			return r, false
		}
		r.IP = p.Addr().String()
		parts = parts[2:]
	}
	r.Protocol = parts[3]
	n, e := strconv.ParseUint(parts[7], 10, 16)
	if e != nil {
		return r, false
	}
	r.Port = uint16(n)
	return r, r.Valid() && line == returnLine(r)
}
