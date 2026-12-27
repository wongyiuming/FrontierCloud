//go:build linux

package certmanager

import (
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
)

func TestBusinessProbeFollowsEdgeLifetime(t *testing.T) {
	// Use a real TLS endpoint as the public origin even while the local
	// edge is absent. Neither a cached pair nor a responding proxy suffices.
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	dir := t.TempDir()
	m := &Manager{ctx: context.Background(), opt: options{profile: Business, host: "127.0.0.1",
		published: dir, serving: server.Listener.Addr().String(), roots: roots, ingress: "http://nginx/"}}
	pending := func() {
		t.Helper()
		for i := 0; i < 3; i++ {
			got, err := m.probeServing()
			if got != "" || !errors.Is(err, errEdgePending) || classifyServingProbe(err) != "serving_edge_pending" {
				t.Fatalf("unexpected public probe with edge absent: %q %v", got, err)
			}
		}
	}
	pending()
	for i := 0; i < 2; i++ {
		fd, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		release, err := filelease.Try(fd, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
		if got, err := m.probeServing(); err != nil || got == "" {
			t.Fatalf("edge did not start: %v", err)
		}
		m.opt.host = "other.invalid"
		if _, err := m.probeServing(); classifyServingProbe(err) != "serving_tls_verification" {
			t.Fatal("edge activity must never authorize another certificate", err)
		}
		m.opt.host = "127.0.0.1"
		release()
		pending()
	}
	m.opt.ingress, m.opt.profile = "", Direct
	if value, err := m.probeServing(); err != nil || value == "" {
		t.Fatal("storage should not depend on nginx", err)
	}
}
