//go:build linux

package hostsecurity

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run on a development host with a stable set of running containers. Only the
// test oracle talks to Docker. The detector uses /proc and the kernel NAT rules.
func TestHostExposureAgainstRunningDocker(t *testing.T) {
	socket := os.Getenv("FRONTIERCLOUD_TEST_HOST_DOCKER_SOCKET")
	if socket == "" {
		t.Skip("requires host network namespace and Docker publication reference")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	want, err := DockerPublished(ctx, socket)
	if err != nil || len(want) == 0 {
		t.Fatalf("no reference publications: %v", err)
	}
	host, err := ReadExposure(ctx, "/proc")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range want {
		if published, known := host.Published(p.Protocol, p.Address, p.Port); !published || !known {
			t.Fatalf("missing Docker publication: %+v", p)
		}
	}
	for _, ipv6 := range []bool{false, true} {
		nat, err := dockerNATPorts(ctx, ipv6)
		if err != nil {
			t.Fatal(err)
		}
		for _, actual := range nat {
			found := false
			for _, published := range want {
				if published == actual {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("unexpected NAT publication: %+v", actual)
			}
		}
	}
	t.Logf("confirmed %d Docker publications", len(want))
}

func TestDockerPublishedPortsExcludeInternalSockets(t *testing.T) {
	input := `[{"Ports":[{"IP":"0.0.0.0","PrivatePort":8000,"PublicPort":443,"Type":"tcp"},{"IP":"::","PrivatePort":3478,"PublicPort":3478,"Type":"udp"},{"IP":"","PrivatePort":6379,"Type":"tcp"},{"IP":"127.0.0.1","PrivatePort":22,"PublicPort":8888,"Type":"tcp"}]}]`
	ports, err := parseDockerPorts(strings.NewReader(input))
	if err != nil || len(ports) != 3 {
		t.Fatalf("ports = %v, %v", ports, err)
	}
	if !ports[0].Matches("tcp", netip.MustParseAddr("192.0.2.1"), 443) ||
		!ports[1].Matches("udp", netip.MustParseAddr("2001:db8::1"), 3478) ||
		ports[1].Matches("udp", netip.MustParseAddr("192.0.2.1"), 3478) ||
		ports[2].Matches("tcp", netip.MustParseAddr("192.0.2.1"), 8888) {
		t.Fatal("incorrect Docker host binding", ports)
	}
}

func TestDockerPublishedPortsRejectMalformedBindings(t *testing.T) {
	for _, input := range []string{`[`, `null`, `[] []`, `[{"Ports":[{"IP":"invalid","PublicPort":443,"Type":"tcp"}]}]`, `[{"Ports":[{"IP":"0.0.0.0","PublicPort":443,"Type":"sctp"}]}]`} {
		if _, err := parseDockerPorts(strings.NewReader(input)); err == nil {
			t.Fatalf("invalid list accepted: %s", input)
		}
	}
}

func TestDockerPublishedUnixSocketAndFailure(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[{"Ports":[{"IP":"0.0.0.0","PublicPort":443,"Type":"tcp"}]}]`))
	}))
	_ = server.Listener.Close()
	server.Listener = listener
	server.Start()
	ports, err := DockerPublished(context.Background(), socket)
	if err != nil || len(ports) != 1 || ports[0].Port != 443 {
		t.Fatalf("published ports = %v, %v", ports, err)
	}
	server.Close()
	if ports, err = DockerPublished(context.Background(), socket); err == nil || ports != nil {
		t.Fatalf("unavailable Docker returned a usable snapshot: %v, %v", ports, err)
	}
}
