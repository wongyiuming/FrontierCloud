package security

import (
	"context"
	"errors"
 "encoding/json"
 "time"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	storeSQLite "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func TestPolicyPublishesNginxSnapshotAndPreservesDurableEnforcement(t *testing.T) {
	root := t.TempDir()
	settings, err := config.LoadFrom(func(key string) string {
		if key == "DATA_ROOT" {
			return root
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := storeSQLite.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := New(settings, db.Security())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Publish(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Policy(ctx, "127.0.0.1", "reban", "invalid exempt", store.AdminAudit{}); !errors.Is(err, store.ErrPolicy) {
		t.Fatal("exempt IP banned")
	}
	if _, _, err := s.Policy(ctx, "198.51.100.11", "permanent_ban", "reason", store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Policy(ctx, "198.51.100.2", "reban", "reason", store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(root, ".ip-security/active-bans.tsv"))
	if err != nil || !strings.Contains(string(content), "198.51.100.11\t0\n") || strings.Index(string(content), "198.51.100.2\t") > strings.Index(string(content), "198.51.100.11\t") {
		t.Fatalf("edge numeric order: %s %v", content, err)
	}
	if err := os.Remove(filepath.Join(root, ".ip-security/active-bans.tsv")); err != nil {
		t.Fatal(err)
	}
	if err := s.Ready(ctx); err == nil {
		t.Fatal("missing snapshot passed readiness")
	}
	if err := s.Publish(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Policy(ctx, "198.51.100.11", "whitelist", "allow", store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	ban, err := s.Block(ctx, "198.51.100.11")
	if err != nil || ban != nil {
		t.Fatal("whitelist did not override")
	}
	content, err = os.ReadFile(filepath.Join(root, ".ip-security/active-bans.tsv"))
	if err != nil || strings.Contains(string(content), "198.51.100.11") {
		t.Fatal("whitelist retained in edge ban")
	}
	if ban, err := s.Block(ctx, "198.51.100.2"); err != nil || ban == nil {
		t.Fatal("durable block unavailable without Redis")
	}
	for _, filter := range []string{"ab", "192%", "bad.example", "192.0.2.1 OR 1=1"} {
		if _, err := FilterIP(filter, "fuzzy"); err == nil {
			t.Fatalf("invalid IP fragment accepted %s", filter)
		}
	}
}

func TestInvalidPortHonorsExemptNetworks(t *testing.T) {
	root := t.TempDir()
	settings, err := config.LoadFrom(func(key string) string {
		if key == "DATA_ROOT" {
			return root
		}
		if key == "SECURITY_EXEMPT_NETWORKS" {
			return "192.0.2.0/24"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := storeSQLite.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := New(settings, db.Security())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for range 3 {
		if count, err := s.InvalidPort(ctx, "192.0.2.4", 22, store.AdminAudit{}); err != nil || count != 0 {
			t.Fatalf("exempt address counted: %d %v", count, err)
		}
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if count, err := s.InvalidPort(ctx, "198.51.100.7", 22, store.AdminAudit{}); err != nil || count != attempt {
			t.Fatalf("attempt %d: %d %v", attempt, count, err)
		}
	}
	if ban, err := s.Block(ctx, "198.51.100.7"); err != nil || ban == nil {
		t.Fatalf("second attempt not blocked: %+v %v", ban, err)
	}
	content, err := os.ReadFile(filepath.Join(root, ".ip-security/active-bans.tsv"))
	if err != nil || !strings.Contains(string(content), "198.51.100.7\t") {
		t.Fatalf("port ban was not published to existing edge policy: %s %v", content, err)
	}
}

func TestHostPolicyReplicaSurvivesDisconnect(t *testing.T) {
	dir := t.TempDir()
	const clear = "# frontiercloud-ip-security-v1\n"
	const blocked = clear + "198.51.100.19\t0\n"
	name := filepath.Join(dir, ".ip-security", "active-bans.tsv")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		check := func(want string) {
			t.Helper()
			got, err := os.ReadFile(name)
			if err != nil || string(got) != want {
				t.Fatalf("snapshot on fetch %d: %q, %v", calls, got, err)
			}
		}
		RunPolicyReplica(ctx, dir, func(_ context.Context, previous string) (string, int64, error) {
			if calls == 0 && previous != "" || calls > 0 && calls < 3 && previous != blocked || calls == 3 && previous != clear {
				t.Fatal("conditional fetch did not use last installed snapshot")
			}
			calls++
			switch calls {
			case 1:
				return blocked, 1, nil
			case 2:
				check(blocked)
				return "", 0, errors.New("connection lost")
			case 3:
				check(blocked)
				return clear, 2, nil
			default:
				check(clear)
				cancel()
				return "", 0, context.Canceled
			}
		})
		if calls != 4 {
			t.Fatalf("unexpected fetch count %d", calls)
		}
	})
}

func TestHostPolicySelfIPRefresh(t *testing.T) {
    var svc Service
    now := time.Now()
    snapshot := func(at time.Time, ips ...string) []byte {
        raw, err := json.Marshal(map[string]any{"state":"healthy","checked_at":at,"self_ips":ips})
        if err!=nil { t.Fatal(err) }
        return raw
    }
    if !svc.applySelfIPs(snapshot(now,"192.0.2.4","2001:db8::4"),now) { t.Fatal("initial snapshot rejected") }
    for _, bad := range [][]byte{nil,snapshot(now.Add(-time.Minute),"192.0.2.8"),snapshot(now.Add(time.Minute),"192.0.2.8"),snapshot(now,"192.0.2.8","::"),snapshot(now)} {
        if svc.applySelfIPs(bad,now) || !svc.Exempt("::ffff:192.0.2.4") || !svc.Exempt("2001:db8::4") || svc.Exempt("192.0.2.8") { t.Fatal("invalid snapshot changed protection") }
    }
    if !svc.applySelfIPs(snapshot(now,"192.0.2.8"),now) || svc.Exempt("192.0.2.4") || !svc.Exempt("192.0.2.8") { t.Fatal("valid replacement did not update protection") }
}

func TestHostPolicyInitialPublishWaitsForSelfIPs(t *testing.T) {
    root:=t.TempDir()
    status:=filepath.Join(root,"host.json")
    t.Setenv("HOST_SECURITY_STATUS_FILE",status)
    db,err:=storeSQLite.Open(filepath.Join(root,"db.sqlite"))
    if err!=nil {t.Fatal(err)}
    defer db.Close()
    ctx:=context.Background()
    if err=db.Initialize(ctx);err!=nil {t.Fatal(err)}
    svc,err:=New(config.Config{DataRoot:root},db.Security())
    if err!=nil {t.Fatal(err)}
    defer svc.Close()
    if _,err=db.Security().SetIPPolicy(ctx,"192.0.2.42","permanent_ban","test",store.AdminAudit{});err!=nil {t.Fatal(err)}
    write:=func(at time.Time){
        raw,_:=json.Marshal(map[string]any{"state":"healthy","checked_at":at,"self_ips":[]string{"192.0.2.42"}})
        if err:=os.WriteFile(status,raw,0600);err!=nil {t.Fatal(err)}
    }
    projection:=filepath.Join(root,".ip-security","active-bans.tsv")
    for _,stale:=range []bool{false,true} {
        if stale {write(time.Now().Add(-time.Hour))}
        timeout,cancel:=context.WithTimeout(ctx,20*time.Millisecond)
        err:=svc.PublishInitial(timeout)
        cancel()
        if !errors.Is(err,context.DeadlineExceeded){t.Fatal(err)}
        if _,err=os.Stat(projection);!errors.Is(err,os.ErrNotExist){t.Fatal("published before host identity was available",err)}
    }
    write(time.Now())
    if err=svc.PublishInitial(ctx);err!=nil {t.Fatal(err)}
    raw,err:=os.ReadFile(projection)
    if err!=nil || strings.Contains(string(raw),"192.0.2.42") || !svc.Exempt("192.0.2.42"){t.Fatal("host ban survived initial publication",err)}
}
