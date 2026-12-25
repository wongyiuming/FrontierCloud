package business_test

import (
	"context"
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"strings"
	"testing"
)

func TestPeerPhysicalInventoryClassifiesMetadataWithoutMutatingAuthority(t *testing.T) {
	db, raw, rel, peer, v := pairedStorageFixture(t, true)
	repo := db.Pool().(store.PhysicalInventoryRepository)
	ctx := context.Background()
	id, user := hashPath(t.Name() + "record")[:32], hashPath(t.Name() + "user")[:32]
	sha := strings.Repeat("6", 64)
	if _, e := raw.Exec("INSERT INTO karaoke_recordings(recording_id,user_id,storage_member_id,filename,content_type,size_bytes,sha256,state,title,lyrics,created_at,updated_at) VALUES (?,?,?,?,?,?,?,'ready','','{}',1,1)", id, user, peer.Member, "voice.webm", "audio/webm", 7, sha); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { raw.Exec("DELETE FROM karaoke_recordings WHERE recording_id=?", id) })
	entries := []store.PhysicalInventoryEntry{
		{Path: "media/" + v.Path, Kind: "regular", LogicalBytes: 7},
		{Path: "recordings/" + rel + "/" + user + "/" + id + ".bin", Kind: "regular", LogicalBytes: 7},
		{Path: "media/.delete-" + strings.Repeat("8", 32) + "/0", Kind: "regular", LogicalBytes: 7},
		{Path: "media/.migration-data-" + strings.Repeat("8", 32) + "-" + strings.Repeat("9", 64) + ".part", Kind: "regular", LogicalBytes: 7},
		{Path: "unmanaged.txt", Kind: "regular", LogicalBytes: 7},
		{Path: "outside", Kind: "symlink"},
	}
	facts, e := repo.ClassifyPhysicalInventory(ctx, rel, peer.Member, peer.Master, entries)
	if e != nil {
		t.Fatal(e)
	}
	categories := []string{"managed_media", "managed_recording", "transaction_material", "unmanaged_file", "unmanaged_file", "unsupported_entry"}
	for i, fact := range facts {
		if fact.Category != categories[i] || !fact.Blocking {
			t.Fatal(i, fact)
		}
	}
	if len(facts[0].MetadataSHA256) != 64 || facts[1].ObjectID != id {
		t.Fatal("missing metadata facts", facts)
	}
	expected, e := db.Pool().(store.ExpectedPhysicalRepository).ExpectedPhysicalInventory(ctx, rel, peer.Member, peer.Master, "recording", "")
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, item := range expected.Items {
		if item.ObjectID == id {
			found = true
			if item.Path != "recordings/"+rel+"/"+user+"/"+id+".bin" || item.ExpectedBytes == nil || *item.ExpectedBytes != 7 {
				t.Fatal("recording expected mapping", item)
			}
		}
	}
	if !found {
		t.Fatal("recording omitted from expected inventory")
	}
	entries[1].LogicalBytes++
	facts, e = repo.ClassifyPhysicalInventory(ctx, rel, peer.Member, peer.Master, entries)
	if e != nil || facts[1].Category != "metadata_mismatch" {
		t.Fatal("wrong lengths accepted", facts, e)
	}
	if _, e = repo.ClassifyPhysicalInventory(ctx, rel, peer.Other, peer.Master, entries); !errors.Is(e, store.ErrNodeState) {
		t.Fatal("foreign member", e)
	}
	if _, e = repo.ClassifyPhysicalInventory(ctx, rel, peer.Member, peer.Master, []store.PhysicalInventoryEntry{{Path: "../escape", Kind: "regular"}}); !errors.Is(e, store.ErrNodeState) {
		t.Fatal("path traversal", e)
	}
	var used, reserved int64
	if e = raw.QueryRow("SELECT used_bytes,reserved_bytes FROM cluster_storage_members WHERE member_id=?", peer.Member).Scan(&used, &reserved); e != nil || used != 7 || reserved != 0 {
		t.Fatal("classification changed quota", used, reserved, e)
	}

}
