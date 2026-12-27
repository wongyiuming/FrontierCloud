// Package portpolicy defines source and destination-port exceptions for host
// probes and the host ban chain. It grants no HTTP or administrative access.
package portpolicy

import (
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"strings"
)

const File = "port-whitelist.json"
const Limit = 256
const separator = "# host-ports-v1 "

// PublicHTTPS is a normal client destination even while the edge restarts.
// It is excluded from strike accounting, never from enforcement of a ban.
const PublicHTTPS = 443

var ErrInvalid = errors.New("invalid host port whitelist")

type Rule struct {
	IP       string `json:"ip"`
	Protocol string `json:"protocol"`
	Port     uint16 `json:"port"`
}

func (r Rule) Valid() bool {
	a, e := netip.ParseAddr(r.IP)
	return e == nil && a.Zone() == "" && !a.Is4In6() && a.String() == r.IP && !a.IsMulticast() && (r.Protocol == "tcp" || r.Protocol == "udp") && r.Port > 0
}

type Rules []Rule

func (rs Rules) Valid() bool {
	if len(rs) > Limit {
		return false
	}
	seen := map[Rule]bool{}
	for _, r := range rs {
		if !r.Valid() || seen[r] {
			return false
		}
		seen[r] = true
	}
	return true
}
func (rs Rules) Matches(ip, protocol string, port uint16) bool {
	if len(rs) == 0 {
		return false
	}
	a, e := netip.ParseAddr(ip)
	if e != nil || a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	wildcard := "::"
	if a.Is4() {
		wildcard = "0.0.0.0"
	}
	ip = a.String()
	for _, r := range rs {
		if r.Port == port && r.Protocol == protocol && (r.IP == ip || r.IP == wildcard) {
			return true
		}
	}
	return false
}
func decode(raw []byte) (Rules, error) {
	var rs Rules
	if json.Unmarshal(raw, &rs) != nil || rs == nil || !rs.Valid() {
		return nil, ErrInvalid
	}
	return rs, nil
}
func Read(root *os.Root, path string) (Rules, error) {
	info, e := root.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return Rules{}, nil
	}
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > 32768 {
		return nil, ErrInvalid
	}
	f, e := root.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 32769))
	if e != nil || len(b) > 32768 {
		return nil, ErrInvalid
	}
	return decode(b)
}
func (rs Rules) JSON() string {
	if len(rs) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(rs)
	return string(b)
}

// Join is used only on the authenticated host-policy channel. Nginx sees
// only the original ban projection, including bans for illegal API requests.
func Join(bans string, rs Rules) (string, error) {
	if len(rs) > 0 {
		bans = separator + rs.JSON() + "\n" + bans
	}
	if len(bans) > 1<<20 {
		return "", ErrInvalid
	}
	return bans, nil
}
func Split(snapshot string) (string, Rules, error) {
	if !strings.HasPrefix(snapshot, separator) {
		return snapshot, Rules{}, nil
	}
	raw, bans, ok := strings.Cut(strings.TrimPrefix(snapshot, separator), "\n")
	if !ok || !strings.HasPrefix(bans, "# frontiercloud-ip-security-v1\n") {
		return "", nil, ErrInvalid
	}
	rs, e := decode([]byte(raw))
	return bans, rs, e
}
