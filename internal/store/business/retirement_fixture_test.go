package business_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type storagePeerFixture struct {
	Member, Master, Other string
}

func pairedStorageFixture(t *testing.T, populate bool) (store.Store, *sql.DB, string, storagePeerFixture, store.MediaObject) {
	t.Helper()
	db := database(t)
	raw := db.(interface{ Database() *sql.DB }).Database()
	ctx := context.Background()
	n, e := db.Nodes().InitializeIdentity(ctx, store.NodeIdentity{ID: strings.Repeat("a", 32), Role: "Standalone", PrivateKey: "private-fixture"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = raw.Exec("UPDATE node_identity SET `role`='Follower',endpoint='https://peer.test' WHERE singleton=1"); e != nil {
		t.Fatal(e)
	}
	master := strings.Repeat("9", 32)
	rel := hashPath(t.Name() + "rel")[:32]
	nonce := hashPath(t.Name() + "nonce")[:32]
	peer := storagePeerFixture{Member: n.ID, Master: master, Other: strings.Repeat("b", 32)}
	obj := store.MediaObject{ID: hashPath(t.Name() + "object"), Path: "music/" + t.Name() + "/track.mp3", Kind: "audio"}
	t.Cleanup(func() {
		raw.Exec("DELETE FROM media_objects WHERE media_id=?", obj.ID)
		raw.Exec("DELETE FROM cluster_upload_sessions WHERE storage_member_id=?", n.ID)
		for _, table := range []string{"cluster_storage_members", "cluster_compute_members"} {
			raw.Exec("DELETE FROM "+table+" WHERE member_id=?", n.ID)
		}
		raw.Exec("DELETE FROM node_relationships WHERE relationship_id=?", rel)
		raw.Exec("DELETE FROM node_pair_packages WHERE nonce=?", nonce)
		raw.Exec("UPDATE node_identity SET `role`=?,endpoint=? WHERE singleton=1", n.Role, n.Endpoint)
	})
	now := time.Now().Unix()
	pair := store.PairPackage{Nonce: nonce, TokenHash: strings.Repeat("f", 64), ExpiresAt: now + 300}
	if _, e = db.Nodes().IssuePair(ctx, pair, now, store.NodeAudit{}); e != nil {
		t.Fatal(e)
	}
	if e = db.Nodes().ConsumePair(ctx, pair, store.Relationship{ID: rel, PeerID: master, Endpoint: "https://master.test", PublicKey: strings.Repeat("A", 43), Credential: "private-fixture-credential", Direction: "upstream", Mode: "Relay", State: "pending", Protocol: 2, CreatedAt: now}, now, store.NodeAudit{}); e != nil {
		t.Fatal(e)
	}
	if e = db.Nodes().ActivateRelationship(ctx, rel, store.NodeAudit{}); e != nil {
		t.Fatal(e)
	}
	cfg := store.ResourceConfiguration{}
	cfg.Storage.Enabled = true
	cfg.Storage.Allocation = 10 * store.GiB
	if e = db.Pool().AcceptFollowerConfiguration(ctx, rel, cfg, 20*store.GiB); e != nil {
		t.Fatal(e)
	}
	if populate {
		operation := hashPath(t.Name() + "upload")[:32]
		if e = db.Pool().ReserveOwnedUpload(ctx, operation, rel, obj, 7, 20*store.GiB, store.NodeAudit{}); e != nil {
			t.Fatal(e)
		}
		if e = db.Pool().CompleteOwnedUpload(ctx, operation, obj, 7, `"`+strings.Repeat("2", 64)+`"`, 20*store.GiB, store.NodeAudit{}); e != nil {
			t.Fatal(e)
		}
	}
	return db, raw, rel, peer, obj
}

type retirementMasterFixture struct {
	db                               store.Store
	raw                              *sql.DB
	source, target, other, rel, base string
	objects                          []store.UploadReservation
}

func retirementMasterDatabase(t *testing.T) *retirementMasterFixture {
	t.Helper()
	db := database(t)
	raw := db.(interface{ Database() *sql.DB }).Database()
	ctx := context.Background()
	f := &retirementMasterFixture{db: db, raw: raw, source: strings.Repeat("6", 32), target: strings.Repeat("7", 32), other: strings.Repeat("8", 32), rel: strings.Repeat("b", 32), base: "music/" + t.Name()}
	n, e := db.Nodes().InitializeIdentity(ctx, store.NodeIdentity{ID: strings.Repeat("a", 32), Role: "Standalone", PrivateKey: "private-fixture"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Nodes().PromoteIdentity(ctx, store.NodePromotion{Role: "Master", Endpoint: "https://master.test", Allocation: 5 * store.GiB, PhysicalFree: 10 * store.GiB}, store.NodeAudit{}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		for _, member := range []string{n.ID, f.source, f.target, f.other} {
			raw.Exec("DELETE FROM cluster_upload_sessions WHERE storage_member_id=?", member)
			raw.Exec("DELETE FROM global_media_objects WHERE storage_member_id=?", member)
			for _, table := range []string{"cluster_storage_members", "cluster_compute_members"} {
				raw.Exec("DELETE FROM "+table+" WHERE member_id=?", member)
			}
		}
		for _, o := range f.objects {

			raw.Exec("DELETE FROM media_objects WHERE media_id=?", o.MediaID)
			raw.Exec("DELETE FROM media_playback_stats WHERE media_id=?", o.MediaID)
		}
		raw.Exec("DELETE FROM media_visibility WHERE relative_path=?", f.base)
		raw.Exec("DELETE FROM node_relationships WHERE relationship_id IN (?,?,?)", f.rel, strings.Repeat("c", 32), strings.Repeat("d", 32))
		raw.Exec("UPDATE node_identity SET `role`=?,endpoint=? WHERE singleton=1", n.Role, n.Endpoint)
	})
	for i, member := range []string{f.source, f.target, f.other} {
		rel := strings.Repeat(string(rune('b'+i)), 32)
		mode := "Direct"
		if i == 1 {
			mode = "Relay"
		}
		v := store.Relationship{ID: rel, PeerID: member, Endpoint: fmt.Sprintf("https://follower%d.test", i), PublicKey: strings.Repeat("A", 43), Credential: "private-fixture-credential", Direction: "downstream", Mode: "Relay", State: "pending", Protocol: 2, CreatedAt: time.Now().Unix()}
		if e = db.Nodes().PrepareRelationship(ctx, v, store.NodeAudit{}); e != nil {
			t.Fatal(e)
		}
		if e = db.Nodes().ActivateRelationship(ctx, rel, store.NodeAudit{}); e != nil {
			t.Fatal(e)
		}
		if e = db.Nodes().SetRelationshipMode(ctx, rel, mode, false, store.NodeAudit{}); e != nil {
			t.Fatal(e)
		}
		c := store.ResourceConfiguration{}
		c.Storage.Enabled = i == 0
		c.Storage.Allocation = 10 * store.GiB
		if e = db.Pool().ConfigureMember(ctx, member, c, store.NodeAudit{}); e != nil {
			t.Fatal(e)
		}
		if e = db.Nodes().RecordHeartbeat(ctx, rel, true, 1, map[string]any{"capabilities": []string{"storage-v2"}, "storage": map[string]any{"physical_free_bytes": 20 * store.GiB}}, time.Now().Unix()); e != nil {
			t.Fatal(e)
		}
	}
	for i := range 3 {
		name := f.base + fmt.Sprintf("/track%d.mp3", i)
		size := int64(7 + i)
		v, e := db.Pool().ReserveUpload(ctx, name, "direct", size, 10*store.GiB, store.AdminAudit{})
		if e != nil {
			t.Fatal(e)
		}
		if v.MemberID != f.source {
			t.Fatal("fixture placement", v)
		}
		if _, e = db.Pool().FinalizeUpload(ctx, v.ID, v.MediaID, size, `"`+hashPath(name)+`"`, store.AdminAudit{}); e != nil {
			t.Fatal(e)
		}
		f.objects = append(f.objects, v)
	}
	if e = db.Media().SetHidden(ctx, []string{f.base}, true, store.AdminAudit{}); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Pool().SetGlobalPreference(ctx, f.objects[0].MediaID, 77, store.AdminAudit{}); e != nil {
		t.Fatal(e)
	}
	for _, member := range []string{f.target, f.other} {
		c := store.ResourceConfiguration{}
		c.Storage.Enabled = true
		c.Storage.Allocation = 10 * store.GiB
		if e = db.Pool().ConfigureMember(ctx, member, c, store.NodeAudit{}); e != nil {
			t.Fatal(e)
		}
	}
	return f
}
