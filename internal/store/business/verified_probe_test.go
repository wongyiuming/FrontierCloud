package business_test

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestObservationVerifiedCommitRetry(t *testing.T) {
	db := database(t)
	repo := db.Observations().(interface {
		RecordVerifiedProbe(context.Context, string, string, netip.Addr, netip.AddrPort, time.Time) error
	})
	at := time.Now()
	write := func(port uint16) error {
		return repo.RecordVerifiedProbe(context.Background(), strings.Repeat("ad", 32), strings.Repeat("b", 32), netip.MustParseAddr("192.0.2.1"), netip.AddrPortFrom(netip.MustParseAddr("198.51.100.1"), port), at)
	}
	for i := 0; i < 2; i++ {
		if err := write(12345); err != nil {
			t.Fatal(err)
		}
	}
	if err := write(23456); !errors.Is(err, store.ErrPolicy) {
		t.Fatalf("conflicting receipt: %v", err)
	}
	var n int
	if err := db.(interface{ Database() *sql.DB }).Database().QueryRow("SELECT COUNT(*) FROM webrtc_verified_observations WHERE udp_port=12345").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows %d: %v", n, err)
	}
}
