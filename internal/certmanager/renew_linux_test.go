package certmanager

import (
	"context"
	"net"
	"os"
	"path/filepath"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/certificate"
)

// Use short socket paths even when the test driver's TMPDIR is nested.
func renewalController(t *testing.T, opt options) (*Manager, string) {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "fc-renew-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	opt.runtime, opt.private = filepath.Join(root, "runtime"), filepath.Join(root, "private")
	for _, dir := range []string{opt.runtime, opt.private} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	m, err := open(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- m.Serve() }()
	t.Cleanup(func() {
		m.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	socket := filepath.Join(opt.private, "renew.sock")
	waitView(t, m, func(v certificate.View) bool {
		info, err := os.Stat(socket)
		return err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0600
	})
	return m, socket
}

func TestRenewCLI(t *testing.T) {
	opt, ca, _ := fixture(t, Relay)
	var hold syncatomic.Bool
	checking, resume := make(chan struct{}), make(chan struct{})
	opt.lookup = func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		if hold.Swap(false) {
			close(checking)
			select {
			case <-resume:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
	}
	m, socket := renewalController(t, opt)
	original := waitView(t, m, func(v certificate.View) bool { return v.State == Active })
	client := certificate.UnixClient{Socket: filepath.Join(m.opt.runtime, "control.sock"), Hostname: opt.host}
	if _, err := client.Control(t.Context(), certificate.Request{Action: "renew"}); err == nil {
		t.Fatal("Web control socket accepted a renewal")
	}
	hold.Store(true)
	completed := make(chan RenewalResult, 1)
	go func() {
		result, err := requestRenewal(socket)
		if err != nil {
			t.Errorf("operator renewal failed: %v", err)
		}
		completed <- result
	}()
	select {
	case <-checking:
	case <-time.After(5 * time.Second):
		t.Fatal("renewal did not start")
	}
	if result, err := requestRenewal(socket); err == nil || result.Result != "busy" {
		t.Fatal("duplicate renewal was not rejected", result, err)
	}
	if status, err := client.Control(t.Context(), certificate.Request{Action: "status"}); err != nil || !status.ControllerRunning {
		t.Fatal("renewal blocked the health endpoint", status, err)
	}
	close(resume)
	rotated := <-completed
	if rotated.Result != "verified" || !rotated.HTTPSReady || !rotated.ServingMatches || rotated.Fingerprint == original.Fingerprint || rotated.Fingerprint != rotated.ServingFingerprint || !rotated.AutoRenew {
		t.Fatal("renewal did not prove the new certificate", rotated)
	}
	released(t, opt.challenge)
	ca.mu.Lock()
	ca.problem = "rateLimited"
	ca.mu.Unlock()
	rejected, err := requestRenewal(socket)
	if err == nil || rejected.Result != "issuance_failed" || rejected.LastError != "rate_limited" || rejected.Fingerprint != rotated.Fingerprint || !rejected.HTTPSReady || !rejected.ServingMatches {
		t.Fatal("CA rejection misreported or valid service lost", rejected, err)
	}
	released(t, opt.challenge)
	retry, err := requestRenewal(socket)
	if err == nil || retry.Result != "retry_later" || retry.RetryAt <= time.Now().Unix() {
		t.Fatal("operator request bypassed cooldown", retry, err)
	}
	ca.mu.Lock()
	defer ca.mu.Unlock()
	if ca.issued != 2 || ca.accounts != 1 || len(ca.orders) != 3 {
		t.Fatal("unexpected issuance or orders", ca.issued, ca.accounts, len(ca.orders))
	}
}

func TestRenewCLIRequiresServingProof(t *testing.T) {
	opt, _, _ := fixture(t, Direct)
	// Use the fixture's temporary HTTP-01 listener after it is closed.
	opt.serving = opt.challenge
	m, socket := renewalController(t, opt)
	initial := waitView(t, m, func(v certificate.View) bool { return v.State == Degraded && v.Fingerprint != "" })
	result := make(chan RenewalResult, 1)
	go func() {
		v, err := requestRenewal(socket)
		if err == nil {
			t.Error("reported success without a serving proof")
		}
		result <- v
	}()
	waitView(t, m, func(v certificate.View) bool {
		return v.State == Degraded && v.Fingerprint != initial.Fingerprint && v.LastRenewal == "success"
	})
	// Shutdown must cancel the wait and join the operator worker.
	m.Close()
	if v := <-result; v.Result != "serving_unverified" || v.ServingMatches {
		t.Fatal("unverified replacement reported active", v)
	}
}
