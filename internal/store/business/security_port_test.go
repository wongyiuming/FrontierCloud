package business_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestInvalidPortReusesIPPolicyAndSeparateWindow(t *testing.T) {
	db := database(t)
	security := db.Security()
	ports, ok := security.(store.InvalidPortRepository)
	if !ok {
		t.Fatal("port security repository unavailable")
	}
	ctx, ip := context.Background(), "198.51.100.71"
	if _, err := security.RecordInvalidAPI(ctx, ip, "GET", "/bad", "", 5, 3600, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	if count, err := ports.RecordInvalidPort(ctx, ip, 22, 3600, store.AdminAudit{}); err != nil || count != 1 {
		t.Fatalf("first port attempt: %d %v", count, err)
	}
	if ban, err := security.IPBlock(ctx, ip); err != nil || ban != nil {
		t.Fatalf("first port attempt caused ban: %+v %v", ban, err)
	}
	if count, err := ports.RecordInvalidPort(ctx, ip, 23, 3600, store.AdminAudit{}); err != nil || count != 2 {
		t.Fatalf("second port attempt: %d %v", count, err)
	}
	if ban, err := security.IPBlock(ctx, ip); err != nil || ban == nil || ban.Kind != "auto" {
		t.Fatalf("second port attempt not banned: %+v %v", ban, err)
	}
	summary, err := security.SecuritySummary(ctx, store.SecurityFilter{IP: ip, MatchMode: "exact", IPOrder: "asc", Page: 1, PageSize: 10, Window: 3600})
	if err != nil || len(summary.Events) != 1 || summary.Events[0].AttackCount != 3 || summary.Events[0].BannedAt == nil || summary.Events[0].Reason == nil || !strings.Contains(*summary.Events[0].Reason, "TCP/23") {
		t.Fatalf("port ban reason not exposed: %+v %v", summary, err)
	}
	sqlDB := db.(interface{ Database() *sql.DB }).Database()
	var count int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM ip_security_audit_log WHERE ip_address=? AND action='invalid_port'", ip).Scan(&count); err != nil || count != 2 {
		t.Fatalf("port audit count: %d %v", count, err)
	}
	if _, err := security.SetIPPolicy(ctx, ip, "whitelist", "test", store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	if count, err := ports.RecordInvalidPort(ctx, ip, 22, 3600, store.AdminAudit{}); err != nil || count != 0 {
		t.Fatalf("whitelisted source counted: %d %v", count, err)
	}
	for _, bad := range []string{"invalid", "0.0.0.0", "ff02::1"} {
		if _, err := ports.RecordInvalidPort(ctx, bad, 22, 3600, store.AdminAudit{}); !errors.Is(err, store.ErrPolicy) {
			t.Fatalf("invalid source %q accepted: %v", bad, err)
		}
	}
}

func TestHTTPSAttemptsNeverContributeToPortWindow(t *testing.T) {
	db := database(t)
	ports := db.Security().(store.InvalidPortRepository)
	ctx := context.Background()
	sqlDB := db.(interface{ Database() *sql.DB }).Database()
	for _, ip := range []string{"198.51.100.84", "2001:db8::84"} {
		// An existing deployment may have a 443 observation from the old detector.
		_, err := sqlDB.Exec(`INSERT INTO ip_security_audit_log(ip_address,action,detail,created_at)
			VALUES (?, 'invalid_port', '{"protocol":"tcp","port":443}', CURRENT_TIMESTAMP)`, ip)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			port uint16
			want int
		}{{443, 0}, {22, 1}, {443, 0}, {23, 2}} {
			n, err := ports.RecordInvalidPort(ctx, ip, step.port, 3600, store.AdminAudit{})
			if err != nil || n != step.want {
				t.Fatalf("%s port %d: count %d, want %d, err %v", ip, step.port, n, step.want, err)
			}
			ban, err := db.Security().IPBlock(ctx, ip)
			if err != nil || (ban != nil) != (step.want == 2) {
				t.Fatalf("%s port %d: unexpected ban %+v, err %v", ip, step.port, ban, err)
			}
		}
	}
}

func TestPortEscalationRequiresRelevantHistory(t *testing.T) {
	db := database(t)
	ports := db.Security().(store.InvalidPortRepository)
	ctx := context.Background()
	sqlDB := db.(interface{ Database() *sql.DB }).Database()
	for _, tc := range []struct{ ip, method, path, want string }{
		{"198.51.100.85", "TCP", ":443", "auto"},
		{"198.51.100.86", "GET", "/unmatched", "auto"},
		{"198.51.100.87", "TCP", ":22", "permanent"},
	} {
		_, err := sqlDB.Exec(`INSERT INTO ip_auto_ban_events
			(ip_address,trigger_count,window_started_at,banned_at,expires_at,last_method,last_path,ban_kind,status)
			VALUES (?,2,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,?,?,'auto','unbanned')`,
			tc.ip, tc.method, tc.path)
		if err != nil {
			t.Fatal(err)
		}
		for _, port := range []uint16{22, 23} {
			if _, err := ports.RecordInvalidPort(ctx, tc.ip, port, 3600, store.AdminAudit{}); err != nil {
				t.Fatal(err)
			}
		}
		ban, err := db.Security().IPBlock(ctx, tc.ip)
		if err != nil || ban == nil || ban.Kind != tc.want {
			t.Fatalf("prior %s %s: want %s, got %+v, %v", tc.method, tc.path, tc.want, ban, err)
		}
	}
}

func TestInvalidPortConcurrentAttemptsCreateOneBan(t *testing.T) {
	db := database(t)
	ports := db.Security().(store.InvalidPortRepository)
	ctx, ip := context.Background(), "2001:db8::71"
	var workers sync.WaitGroup
	failures := make(chan error, 16)
	for range 16 {
		workers.Go(func() {
			if _, err := ports.RecordInvalidPort(ctx, ip, 22, 3600, store.AdminAudit{}); err != nil {
				failures <- err
			}
		})
	}
	workers.Wait()
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	sqlDB := db.(interface{ Database() *sql.DB }).Database()
	var bans, attempts int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM ip_auto_ban_events WHERE ip_address=?", ip).Scan(&bans); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM ip_security_audit_log WHERE ip_address=? AND action='invalid_port'", ip).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if bans != 1 || attempts != 16 {
		t.Fatalf("concurrent events: bans=%d attempts=%d", bans, attempts)
	}
}

func TestUnverifiedUDPDoesNotTriggerOrAdvanceBan(t *testing.T) {
	db := database(t)
	security := db.Security()
	udp := security.(store.UnverifiedUDPRepository)
	tcp := security.(store.InvalidPortRepository)
	ctx, ip, nodeID := context.Background(), "198.51.100.73", strings.Repeat("a", 32)
	for range 4 {
		if err := udp.RecordUnverifiedUDPPort(ctx, ip, 53, nodeID, store.AdminAudit{}); err != nil {
			t.Fatal(err)
		}
	}
	if ban, err := security.IPBlock(ctx, ip); err != nil || ban != nil {
		t.Fatalf("unverified UDP caused a ban: %+v %v", ban, err)
	}
	if count, err := tcp.RecordInvalidPort(ctx, ip, 22, 3600, store.AdminAudit{}); err != nil || count != 1 {
		t.Fatalf("UDP affected TCP window: %d %v", count, err)
	}
	if ban, err := security.IPBlock(ctx, ip); err != nil || ban != nil {
		t.Fatalf("first TCP probe caused a ban: %+v %v", ban, err)
	}
	sqlDB := db.(interface{ Database() *sql.DB }).Database()
	var observations int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM ip_security_audit_log WHERE ip_address=? AND action='unverified_udp_probe'", ip).Scan(&observations); err != nil || observations != 4 {
		t.Fatalf("UDP observations: %d %v", observations, err)
	}
	if err := udp.RecordUnverifiedUDPPort(ctx, ip, 53, "forged-node", store.AdminAudit{}); !errors.Is(err, store.ErrPolicy) {
		t.Fatalf("invalid node identity accepted: %v", err)
	}
}

func TestHostPolicySharedPeerAddress(t *testing.T) {
    db := database(t)
    routingFixture(t,db)
    ctx:=context.Background()
    nodes:=db.Nodes()
    sec:=db.Security()
    const ip="198.51.100.76"
    first,err:=nodes.Relationship(ctx,routingRelation)
    if err!=nil {t.Fatal(err)}
    if err=nodes.UpdateVerifiedPeerIP(ctx,first,ip);err!=nil {t.Fatal(err)}
    second:=store.Relationship{ID:strings.Repeat("e",32),PeerID:strings.Repeat("d",32),Endpoint:"https://other.test", PublicKey:strings.Repeat("A",43),Credential:"sealed-fixture",Direction:"downstream",Mode:"Direct",State:"pending",Protocol:2,CreatedAt:time.Now().Unix(),VerifiedPeerIP:ip}
    if err=nodes.PrepareRelationship(ctx,second,store.NodeAudit{});err!=nil {t.Fatal(err)}
    if err=nodes.ActivateRelationship(ctx,second.ID,store.NodeAudit{});err!=nil {t.Fatal(err)}
    check:=func(owners ...string){
        t.Helper()
        result,err:=sec.SecuritySummary(ctx,store.SecurityFilter{IP:ip, MatchMode:"exact", IPOrder:"asc",Status:"whitelisted",Page:1,PageSize:20,Window:3600})
        if err!=nil {t.Fatal(err)}
        if len(owners)==0 {
            if result.Total!=0 {t.Fatalf("revoked IP still protected: %+v",result)}
            return
        }
        if result.Total!=1 || len(result.Whitelist)!=1 {t.Fatalf("shared IP counted incorrectly: %+v",result)}
        records:=strings.Split(result.Whitelist[0].ProtectedBy,"\n")
        if len(records)!=len(owners){t.Fatalf("unexpected owners: %v",records)}
        for _,owner:=range owners {if !strings.Contains(result.Whitelist[0].ProtectedBy,owner){t.Fatal("missing owner",owner)}}
        if _,err=sec.RecordInvalidAPI(ctx,ip,"GET","/missing","",1,3600,store.AdminAudit{});err!=nil {t.Fatal(err)}
        if count,err:=sec.(store.InvalidPortRepository).RecordInvalidPort(ctx,ip,22,3600,store.AdminAudit{});err!=nil || count!=0 {t.Fatal("protected port attempt counted",count,err)}
        if _,err=sec.SetIPPolicy(ctx,ip,"permanent_ban","test",store.AdminAudit{});!errors.Is(err,store.ErrPolicy){t.Fatal("manual ban accepted",err)}
    }
    check(first.PeerID,second.PeerID)
    if err=nodes.RevokeRelationship(ctx,first.ID,true,store.NodeAudit{});err!=nil {t.Fatal(err)}
    check(second.PeerID)
    if err=nodes.RevokeRelationship(ctx,second.ID,true,store.NodeAudit{});err!=nil {t.Fatal(err)}
    check()
    if _,err=sec.SetIPPolicy(ctx,ip,"permanent_ban","test",store.AdminAudit{});err!=nil {t.Fatal(err)}
    if ban,err:=sec.IPBlock(ctx,ip);err!=nil || ban==nil {t.Fatal("ordinary policy did not resume",err)}
}
