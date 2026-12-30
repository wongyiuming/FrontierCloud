//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/hostsecurity"
)

func TestCaptureHealthIsIndependentOfSelfAddressDiscovery(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	monitor := hostsecurity.NewExposureMonitor(30 * time.Second)
	report := hostReport{State: "healthy", Checked: now, SelfIPs: []string{"192.0.2.35"}}
	check := func(capture *hostsecurity.ExposureMonitor, at time.Time, want string) {
		t.Helper()
		raw, err := report.encode(capture, at)
		if err != nil {
			t.Fatal(err)
		}
		var got hostReport
		if err := json.Unmarshal(raw, &got); err != nil || got.CaptureState != want || got.State != "healthy" ||
			!got.Checked.Equal(now) || len(got.SelfIPs) != 1 || got.SelfIPs[0] != report.SelfIPs[0] {
			t.Fatalf("want capture %q with original discovery snapshot, got %s, err %v", want, raw, err)
		}
	}
	transition := func(err error, want string) {
		t.Helper()
		monitor.Update(now, hostsecurity.Exposure{}, err)
		select {
		case <-monitor.Changes():
			check(monitor, now, want)
		default:
			t.Fatal("health transition did not wake publisher")
		}
	}
	check(monitor, now, "unavailable")
	transition(nil, "healthy")
	check(nil, now, "unavailable")
	transition(errors.New("capture update failed"), "unavailable")
	transition(nil, "healthy")
	check(monitor, now.Add(time.Minute), "stale")
}
