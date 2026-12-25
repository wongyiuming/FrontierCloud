package observation

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	storeSQLite "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func TestObservationNormalizationDoesNotChangeVerifiedIP(t *testing.T) {
	db, err := storeSQLite.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	s := New(db.Observations(), nil, 30)
	for _, addresses := range [][]string{{"0.0.0.0"}, {"::"}, {"224.0.0.1"}, {"fe80::1%eth0"}, {"bad.example"}} {
		if _, err := s.Record(ctx, "198.51.100.1", addresses, ""); !errors.Is(err, ErrObservation) {
			t.Fatalf("invalid candidate accepted %v %v", addresses, err)
		}
	}
	if _, err := s.Record(ctx, "198.51.100.1", nil, ""); !errors.Is(err, ErrObservation) {
		t.Fatal("empty report accepted")
	}
	value, err := s.Record(ctx, "198.51.100.1", []string{"2001:0DB8::1", "2001:db8::1", "198.51.100.1"}, "")
	if err != nil || value.Count != 2 || value.Matches || value.Verification != "unverified" {
		t.Fatalf("normalization: %+v %v", value, err)
	}
	var falselyVerified int
	if err := db.Database().QueryRowContext(ctx, "SELECT COUNT(*) FROM webrtc_observation_events WHERE matches_verified <> 0").Scan(&falselyVerified); err != nil || falselyVerified != 0 {
		t.Fatalf("client claims stored as verified: count=%d err=%v", falselyVerified, err)
	}
	value, err = s.Record(ctx, "198.51.100.1", nil, "timeout")
	if err != nil || value.Count != 0 || value.Matches || value.Outcome != "timeout" {
		t.Fatalf("failure: %+v %v", value, err)
	}
	listed, _, err := s.List(ctx, store.ObservationFilter{PublicIP: "198.51.100.1", View: "pairs", MatchMode: "exact", Page: 1, PageSize: 100})
	if err != nil || listed.Total != 3 {
		t.Fatalf("durable records: %+v %v", listed, err)
	}
}
func TestObservationRedisCooldownAndFailedTransactionRelease(t *testing.T) {
	url := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if url == "" {
		t.Skip("disposable Redis URL not configured")
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(options)
	defer client.Close()
	db, err := storeSQLite.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	client.Del(ctx, "webrtc:observation:198.51.100.177")
	defer client.Del(ctx, "webrtc:observation:198.51.100.177")
	s := New(&failingObservation{db.Observations()}, client, 30)
	if _, err := s.Record(ctx, "198.51.100.177", nil, "timeout"); err == nil {
		t.Fatal("failed transaction accepted")
	}
	s.repository = db.Observations()
	if _, err := s.Record(ctx, "198.51.100.177", nil, "timeout"); err != nil {
		t.Fatal("failed transaction retained cooldown", err)
	}
	if _, err := s.Record(ctx, "198.51.100.177", nil, "timeout"); !errors.Is(err, ErrRateLimit) {
		t.Fatalf("cooldown bypass: %v", err)
	}
}

type failingObservation struct{ store.ObservationRepository }

func (*failingObservation) RecordObservations(context.Context, string, []string, string) error {
	return errors.New("injected database failure")
}

func TestObservationNodeReceiptPersistsHTTPPeerFromSession(t *testing.T) {
	db, err := storeSQLite.Open(filepath.Join(t.TempDir(), "obs.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	s := New(db.Observations(), nil, 30)
	node := strings.Repeat("a", 32)
	httpPeer := netip.MustParseAddr("192.0.2.15")
	source := netip.MustParseAddrPort("[2001:db8::12]:61345")
	start := time.Now()
	id, err := s.probes.issue(httpPeer, node, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteNodeProbe(ctx, id, node, source, start); err != nil {
		t.Fatal(err)
	}
	var client, udp, reporter string
	var port int
	if err := db.Database().QueryRowContext(ctx, "SELECT client_ip,udp_ip,udp_port,node_id FROM webrtc_verified_observations").Scan(&client, &udp, &port, &reporter); err != nil {
		t.Fatal(err)
	}
	if client != httpPeer.String() || udp != source.Addr().String() || port != int(source.Port()) || reporter != node {
		t.Fatal("receipt lost HTTP or UDP provenance")
	}
	for _, view := range []string{"public", "webrtc"} {
		listed, _, err := s.List(ctx, store.ObservationFilter{PublicIP: client, WebRTCIP: udp, View: view, MatchMode: "exact", Page: 1, PageSize: 5})
		if err != nil || len(listed.Groups) != 1 || len(listed.Groups[0].Relations) != 1 {
			t.Fatalf("%s verified lookup: %+v %v", view, listed, err)
		}
		row := listed.Groups[0].Relations[0]
		if row.Verification != "verified" || row.NodeID != node || row.Count != 1 || row.LastSeen == "" {
			t.Fatalf("missing receipt provenance: %+v", row)
		}
	}
	secondNode := strings.Repeat("b", 32)
	secondStart := time.Now()
	secondID, err := s.probes.issue(httpPeer, secondNode, secondStart)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteNodeProbe(ctx, secondID, secondNode, source, secondStart); err != nil {
		t.Fatal(err)
	}
	if err := db.Observations().RecordObservations(ctx, client, []string{udp}, "accepted"); err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"public", "webrtc"} {
		listed, _, err := s.List(ctx, store.ObservationFilter{PublicIP: client, WebRTCIP: udp, View: view, MatchMode: "exact", Page: 1, PageSize: 5})
		if err != nil || len(listed.Groups) != 1 {
			t.Fatalf("%s: %+v %v", view, listed, err)
		}
		group := listed.Groups[0]
		if group.RelationCount != 1 || group.Count != 3 || len(group.Relations) != 3 {
			t.Fatalf("%s: one address with three observations: %+v", view, group)
		}
	}
}
