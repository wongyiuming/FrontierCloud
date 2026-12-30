//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/hostsecurity"
)

const statusDir = "/run/frontiercloud-host-security"

type hostReport struct {
	SelfIPs      []string                     `json:"self_ips,omitempty"`
	State        string                       `json:"state"`
	PolicyState  string                       `json:"policy_state"`
	CaptureState string                       `json:"capture_state"`
	Checked      time.Time                    `json:"checked_at"`
	IPv4         []hostsecurity.PublishedPort `json:"ipv4,omitempty"`
	IPv6         []hostsecurity.PublishedPort `json:"ipv6,omitempty"`
}

// Discovery supplies the web service's self-address protection independently
// of capture. A standalone sample cannot confirm a running collector.
func (r hostReport) encode(monitor *hostsecurity.ExposureMonitor, now time.Time) ([]byte, error) {
	r.CaptureState = "unavailable"
	if monitor != nil && r.State == "healthy" && len(r.SelfIPs) > 0 {
		r.CaptureState = monitor.Status(now).State
	}
	return json.Marshal(r)
}

func sample() (hostReport, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := hostReport{State: "unavailable", PolicyState: "unavailable"}
	exposure, err := hostsecurity.ReadExposure(ctx, "/proc")
	if err == nil {
		result.IPv4, result.IPv6, err = exposure.CapturePlan()
	}
	if err == nil {
		var addresses []net.Addr
		addresses, err = net.InterfaceAddrs()
		for _, addr := range addresses {
			prefix, parseErr := netip.ParsePrefix(addr.String())
			if parseErr != nil {
				continue
			}
			ip := prefix.Addr().Unmap()
			if ip.IsGlobalUnicast() {
				result.SelfIPs = append(result.SelfIPs, ip.String())
			}
		}
		slices.Sort(result.SelfIPs)
		result.SelfIPs = slices.Compact(result.SelfIPs)
	}
	result.Checked = time.Now().UTC()
	if err == nil {
		result.State = "healthy"
	}
	return result, err
}

func publish(data []byte) error {
	f, err := os.CreateTemp(statusDir, ".status-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0644)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(statusDir, "status.json"))
}

func watch(parent context.Context) error {
	// On a container restart the volume can outlive a killed watcher.
	status := filepath.Join(statusDir, "status.json")
	if err := os.Remove(status); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer os.Remove(status)
	policy, err := os.OpenRoot("/run/frontiercloud-host-policy")
	if err != nil {
		return err
	}
	defer policy.Close()
	socket, err := hostsecurity.ListenObservations(filepath.Join(statusDir, "events.sock"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan error, 4)
	start := func(task func() error) { go func() { done <- task() }() }
	start(func() error { return socket.Serve(ctx, 10001) })
	var own atomic.Pointer[map[netip.Addr]bool]
	var dropped atomic.Uint64
	send := func(protocol string, src netip.Addr, port uint16) error {
		err := socket.Send(hostsecurity.LocalObservation{Protocol: protocol, Source: src, Port: port})
		if err != nil {
			dropped.Add(1)
		}
		return nil
	}
	monitor := hostsecurity.NewExposureMonitor(30 * time.Second)
	detector := hostsecurity.NewPortDetector(monitor, hostsecurity.NewAttemptDeduplicator(2*time.Minute, 8192),
		func(ctx context.Context) (hostsecurity.Exposure, error) {
			return hostsecurity.ReadExposure(ctx, "/proc")
		},
		func(_ context.Context, addr netip.Addr) (bool, error) {
			ips := own.Load()
			if ips == nil {
				return false, hostsecurity.ErrExposureUnknown
			}
			return (*ips)[addr.Unmap()], nil
		},
		func(_ context.Context, src netip.Addr, port uint16) error { return send("tcp", src, port) },
		hostsecurity.NewUDPSampler(time.Minute, time.Second, 1024),
		func(_ context.Context, p hostsecurity.UDPProbe) error {
			return send("udp", p.Source.Addr(), p.Destination.Port())
		})
	firewall := hostsecurity.NewFirewallWithSelfIPs(func() map[netip.Addr]bool {
		if ips := own.Load(); ips != nil {
			return *ips
		}
		return nil
	})
	if err := firewall.Ensure(ctx); err != nil {
		cancel()
		<-done
		return err
	}
	// Establish local address protection before the first policy refresh.
	var report hostReport
	refresh := func() {
		report, _ = sample()
		if report.State == "healthy" && len(report.SelfIPs) > 0 {
			ips := make(map[netip.Addr]bool, len(report.SelfIPs))
			for _, ip := range report.SelfIPs {
				ips[netip.MustParseAddr(ip)] = true
			}
			own.Store(&ips)
		} else {
			own.Store(nil)
		}
		if n := dropped.Swap(0); n != 0 {
			slog.Warn("host observations not delivered", "count", n)
		}
	}
	refresh()
	start(func() error { return firewall.RunEdgePolicy(ctx, policy, time.Second) })
	start(func() error {
		return detector.RunCapture(ctx, hostsecurity.NewCaptureRules(57010), 10*time.Second)
	})
	start(func() error {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			capture := monitor
			if !socket.Connected() {
				capture = nil
			}
			now := time.Now()
			report.PolicyState = firewall.PolicyState(now)
			data, err := report.encode(capture, now)
			if err != nil {
				return err
			}
			if err := publish(data); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				refresh()
			case <-monitor.Changes():
				// Republish capture health without probing or renewing checked_at.
			}
		}
	})
	err = <-done
	cancel()
	for range 3 {
		other := <-done
		if other != nil && !errors.Is(other, context.Canceled) {
			err = errors.Join(err, other)
		}
	}
	if parent.Err() != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func run() error {
	if len(os.Args) != 2 {
		return fmt.Errorf("usage: frontiercloud-host-security status|watch|healthcheck|capture-healthcheck")
	}
	switch os.Args[1] {
	case "healthcheck", "capture-healthcheck":
		return healthcheck(os.Args[1] == "healthcheck")
	case "status":
		report, err := sample()
		data, marshalErr := report.encode(nil, time.Now())
		if marshalErr != nil {
			return marshalErr
		}
		if _, outErr := fmt.Fprintln(os.Stdout, string(data)); outErr != nil {
			return outErr
		}
		return err
	case "watch":
		if err := os.MkdirAll(statusDir, 0755); err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return watch(ctx)
	default:
		return fmt.Errorf("unknown host security command")
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
