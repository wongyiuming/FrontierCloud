package security

import (
	"context"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	storeSQLite "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortAllowScopeAndReplica(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := storeSQLite.Open(filepath.Join(root, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DataRoot: root, SecurityInvalidWindow: 3600, SecurityInvalidLimit: 1}
	s, err := New(cfg, db.Security())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const ip = "198.51.100.11"
	audit := store.AdminAudit{Action: "port_whitelist_add"}
	rule := portpolicy.Rule{IP: "0.0.0.0", Protocol: "tcp", Port: 8443}
	for range 2 {
		if err = s.SetPortRule(ctx, rule, false, audit); err != nil {
			t.Fatal(err)
		}
		if n, e := s.InvalidPort(ctx, ip, 8443, audit); e != nil || n != 0 {
			t.Fatal(n, e)
		}
	}
	for n := 1; n <= 2; n++ {
		if got, e := s.InvalidPort(ctx, ip, 22, audit); got != n || e != nil {
			t.Fatal(got, e)
		}
	}
	if b, e := s.Block(ctx, ip); e != nil || b == nil {
		t.Fatal("host exception erased ban", e)
	}
	if err = s.Publish(ctx, true); err != nil {
		t.Fatal(err)
	}
	wire, _, err := s.PublishedHostPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	replica, err := openPolicyRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer replica.Close()
	if err = installReplica(replica, wire); err != nil {
		t.Fatal(err)
	}
	bans, err := replica.ReadFile(".ip-security/active-bans.tsv")
	if err != nil || strings.Contains(string(bans), "host-ports") || !strings.Contains(string(bans), ip) {
		t.Fatal("HTTP ban projection changed")
	}
	rs, err := portpolicy.Read(replica, portFile)
	if err != nil || len(rs) != 1 || !rs.Matches(ip, "tcp", 8443) || rs.Matches("2001:db8::1", "tcp", 8443) || rs.Matches(ip, "udp", 8443) {
		t.Fatal(rs, err)
	}
	again, e := New(cfg, db.Security())
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	if !again.portExempt(ip, "tcp", 8443) {
		t.Fatal("lost rule")
	}
	if err = s.SetPortRule(ctx, rule, true, audit); err != nil {
		t.Fatal(err)
	}
	wire, _, err = s.PublishedHostPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = installReplica(replica, wire); err != nil {
		t.Fatal(err)
	}
	if rs, e := portpolicy.Read(replica, portFile); e != nil || len(rs) != 0 {
		t.Fatal("replica retained rule")
	}
	rule = portpolicy.Rule{IP: "2001:0db8::1", Protocol: "udp", Port: 53}
	if err = s.SetPortRule(ctx, rule, false, audit); err != nil {
		t.Fatal(err)
	}
	if s.portExempt("2001:db8::2", "udp", 53) || !s.portExempt("2001:db8::1", "udp", 53) {
		t.Fatal("wrong ipv6 scope")
	}
	if e = s.RecordUDPObservation(ctx, netip.MustParseAddr("2001:db8::1"), 53, ""); e != nil {
		t.Fatal(e)
	}
	for _, invalid := range []string{"", "*", "::ffff:0.0.0.0", "192.0.2.1/24", "fe80::1%eth0", "ff00::1"} {
		rule.IP = invalid
		if s.SetPortRule(ctx, rule, false, audit) == nil {
			t.Fatal("accepted", invalid)
		}
	}
}
