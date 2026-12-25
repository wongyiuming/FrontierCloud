package network

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuiltinEdgeSocketIdentity(t *testing.T) {
	resolver, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Supply exactly the connection metadata net/http sets on accepted
	// requests, without binding a test process to the deployment's socket.
	local := &net.UnixAddr{Net: "unix", Name: BuiltinEdgeSocket}
	ctx := context.WithValue(context.Background(), http.LocalAddrContextKey, local)
	const real = "192.0.2.7"
	for _, tc := range []struct {
		name        string
		ips, protos []string
		missing     bool
		secure      bool
	}{
		{"HTTPS", []string{real}, []string{"https"}, false, true},
		{"HTTP", []string{real}, []string{"http"}, false, false},
		{"missing protocol", []string{real}, nil, false, false},
		{"duplicate protocol", []string{real}, []string{"https", "https"}, false, false},
		{"missing address", nil, []string{"https"}, true, false},
		{"invalid address", []string{"not-an-ip"}, []string{"https"}, true, false},
		{"joined addresses", []string{real + ",127.0.0.1"}, []string{"https"}, true, false},
		{"duplicate address", []string{real, real}, []string{"https"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(ctx, "GET", "http://example.test/", nil)
			req.RemoteAddr = "@"
			for _, ip := range tc.ips {
				req.Header.Add("X-Real-IP", ip)
			}
			for _, proto := range tc.protos {
				req.Header.Add("X-Forwarded-Proto", proto)
			}
			want := Identity{IP: real, PeerIP: "0.0.0.0", FromTrustedProxy: true}
			if tc.missing {
				want = Identity{IP: "0.0.0.0", PeerIP: "0.0.0.0", TrustedHeaderMissing: true}
			}
			if id := resolver.Resolve(req); id != want || resolver.SecureAdmin(req) != tc.secure {
				t.Fatalf("identity=%+v secure=%v", id, resolver.SecureAdmin(req))
			}
		})
	}
	source := AuthenticatedIngress{NodeID: strings.Repeat("a", 32), Generation: 1, PublicOrigin: "https://entry.example", ClientIP: "203.0.113.8"}
	ctx, err = WithAuthenticatedIngress(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(ctx, "GET", "http://example.test/", nil)
	req.Header.Set("X-Real-IP", real)
	req.Header.Set("X-Forwarded-Proto", "https")
	want := Identity{IP: source.ClientIP, PeerIP: "0.0.0.0", FromAuthenticatedIngress: true}
	if got := resolver.Resolve(req); got != want || resolver.SecureAdmin(req) {
		t.Fatalf("proxy headers took precedence over authenticated ingress: %+v", got)
	}
}

func TestBuiltinEdgeTrustRequiresTheExactLocalListener(t *testing.T) {
	for _, tc := range []struct {
		name   string
		local  net.Addr
		remote string
		cidrs  []string
	}{
		{"unconfigured TCP", &net.TCPAddr{Port: 8000}, "172.18.0.5:123", nil},
		{"socket name in RemoteAddr", &net.TCPAddr{Port: 8000}, BuiltinEdgeSocket, nil},
		{"other Unix listener", &net.UnixAddr{Net: "unix", Name: BuiltinEdgeSocket + ".other"}, "172.18.0.5:123", []string{"172.18.0.0/16"}},
		{"wrong socket type", &net.UnixAddr{Net: "unixgram", Name: BuiltinEdgeSocket}, "@", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver, err := New(tc.cidrs)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.WithValue(context.Background(), http.LocalAddrContextKey, tc.local)
			req := httptest.NewRequestWithContext(ctx, "GET", "http://example.test/", nil)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-Real-IP", "192.0.2.7")
			req.Header.Set("X-Forwarded-Proto", "https")
			if id := resolver.Resolve(req); id.FromTrustedProxy || id.IP == "192.0.2.7" || resolver.SecureAdmin(req) {
				t.Fatalf("untrusted listener accepted forwarded identity: %+v", id)
			}
		})
	}
}

func TestAdminTransportAndClientIdentity(t *testing.T) {
	resolver, err := New([]string{"172.16.0.0/12"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, peer, real, proto      string
		duplicate, tls, secure, from bool
		ip                           string
	}{
		{name: "untrusted spoof", peer: "192.0.2.1:123", real: "127.0.0.1", proto: "https", ip: "192.0.2.1"},
		{name: "direct loopback", peer: "127.0.0.1:123", secure: true, ip: "127.0.0.1"},
		{name: "loopback proxy header", peer: "127.0.0.1:123", proto: "https", ip: "127.0.0.1"},
		{name: "trusted HTTPS", peer: "172.20.0.2:123", real: "2001:db8::1", proto: "https", secure: true, from: true, ip: "2001:db8::1"},
		{name: "trusted HTTP", peer: "172.20.0.2:123", real: "192.0.2.1", proto: "http", from: true, ip: "192.0.2.1"},
		{name: "trusted missing verified IP", peer: "172.20.0.2:123", proto: "https", ip: "172.20.0.2"},
		{name: "duplicate verified IP", peer: "172.20.0.2:123", real: "192.0.2.1", proto: "https", duplicate: true, ip: "172.20.0.2"},
		{name: "direct TLS", peer: "192.0.2.1:123", tls: true, secure: true, ip: "192.0.2.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest("GET", "http://example.com/admin", nil)
			request.RemoteAddr = tc.peer
			if tc.real != "" {
				request.Header.Set("X-Real-IP", tc.real)
			}
			if tc.proto != "" {
				request.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			if tc.duplicate {
				request.Header.Add("X-Real-IP", tc.real)
			}
			if tc.tls {
				request.TLS = &tls.ConnectionState{}
			}
			id := resolver.Resolve(request)
			if id.IP != tc.ip || id.FromTrustedProxy != tc.from || resolver.SecureAdmin(request) != tc.secure {
				t.Fatalf("identity=%+v secure=%v", id, resolver.SecureAdmin(request))
			}
		})
	}
}

func TestIPNormalizationMatchesReference(t *testing.T) {
	for raw, want := range map[string]string{" 2001:0DB8:0:0::1 ": "2001:db8::1", "::ffff:192.168.1.1": "::ffff:c0a8:101", "192.0.2.1": "192.0.2.1"} {
		actual, err := Normalize(raw)
		if err != nil || actual != want {
			t.Fatalf("canonical IP %q: %s %v", raw, actual, err)
		}
	}
	for _, raw := range []string{"192.168.001.1", "fe80::1%eth0", "127.0.0.1,192.0.2.1", ""} {
		if _, err := Normalize(raw); err == nil {
			t.Fatalf("invalid IP accepted %q", raw)
		}
	}
}

func TestAuthenticatedIngressIsDistinctFromProxyHeaders(t *testing.T) {
	resolver, err := New([]string{"10.0.0.0/8", "127.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "https://example.com", nil)
	req.RemoteAddr = "127.0.0.1:9090"
	req.Header.Set("X-Real-IP", "203.0.113.99")
	source := AuthenticatedIngress{NodeID: strings.Repeat("a", 32), Generation: 7, PublicOrigin: "https://entry.example", ClientIP: "10.1.2.3"}
	ctx, err := WithAuthenticatedIngress(req.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	req = req.WithContext(ctx)
	id := resolver.Resolve(req)
	if id.IP != "10.1.2.3" || id.PeerIP != "127.0.0.1" || !id.FromAuthenticatedIngress || id.FromTrustedProxy || id.TrustedHeaderMissing {
		t.Fatalf("wrong authenticated identity: %+v", id)
	}
	got, ok := AuthenticatedIngressFromContext(req.Context())
	if !ok || got != source {
		t.Fatalf("missing ingress assertion: %+v", got)
	}
	plain := httptest.NewRequest("GET", "https://example.com", nil)
	plain.RemoteAddr = "198.51.100.1:80"
	plain.Header.Set("X-Real-IP", "10.1.2.3")
	if id = resolver.Resolve(plain); id.IP != "198.51.100.1" || id.FromAuthenticatedIngress {
		t.Fatalf("forged header trusted: %+v", id)
	}
	if _, ok = AuthenticatedIngressFromContext(plain.Context()); ok {
		t.Fatal("plain request got ingress context")
	}
	// External context values, including similarly named string keys, cannot
	// impersonate the package-private key holding the verified assertion.
	type foreignKey string
	forged := context.WithValue(plain.Context(), foreignKey("authenticated_ingress"), source)
	if _, ok = AuthenticatedIngressFromContext(forged); ok {
		t.Fatal("foreign context value impersonated authenticated ingress")
	}
	for _, bad := range []AuthenticatedIngress{
		{NodeID: strings.Repeat("a", 32), Generation: 0, PublicOrigin: "https://entry.example", ClientIP: "10.1.2.3"},
		{NodeID: strings.Repeat("a", 32), Generation: 1, PublicOrigin: "http://entry.example", ClientIP: "10.1.2.3"},
		{NodeID: strings.Repeat("a", 32), Generation: 1, PublicOrigin: "https://entry.example/path", ClientIP: "10.1.2.3"},
		{NodeID: strings.Repeat("a", 32), Generation: 1, PublicOrigin: "https://entry.example", ClientIP: "0.0.0.0"},
		{NodeID: strings.Repeat("a", 32), Generation: 1, PublicOrigin: "https://entry.example", ClientIP: "::ffff:0:0"},
		{NodeID: "invalid", Generation: 1, PublicOrigin: "https://entry.example", ClientIP: "10.1.2.3"},
	} {
		if _, err := WithAuthenticatedIngress(context.Background(), bad); err == nil {
			t.Errorf("invalid ingress assertion accepted: %+v", bad)
		}
	}
}
