package portpolicy

import "testing"

func TestScope(t *testing.T) {
	rs := Rules{{"0.0.0.0", "tcp", 443}, {"::", "udp", 443}, {"192.0.2.1", "udp", 53}}
	if !rs.Valid() || !rs.Matches("192.0.2.2", "tcp", 443) || !rs.Matches("2001:db8::1", "udp", 443) || !rs.Matches("192.0.2.1", "udp", 53) || rs.Matches("192.0.2.2", "udp", 53) || rs.Matches("192.0.2.2", "udp", 443) || rs.Matches("2001:db8::1", "tcp", 443) || rs.Matches("192.0.2.1", "udp", 54) {
		t.Fatal("wrong scope")
	}
	for _, r := range []Rule{rs[0], {"::ffff:192.0.2.1", "tcp", 1}, {"::", "udp", 0}, {"::", "all", 1}, {"192.0.2.1/24", "tcp", 1}} {
		if append(rs, r).Valid() {
			t.Fatal(r)
		}
	}
}
