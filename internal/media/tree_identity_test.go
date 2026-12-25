package media

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestAdminTreeAndSearchPreserveIdentityAcrossRename(t *testing.T) {
	for _, role := range []string{"Standalone", "Master"} {
		t.Run(role, func(t *testing.T) {
			fixture := deleteFixture
			if role == "Master" {
				fixture = masterFixture
			}
			_, db, svc := fixture(t)
			ctx := context.Background()
			payload := []byte("ID3plain-admin-tree")
			name := "music/artist/plain.mp3"
			if role == "Master" {
				ticket, err := svc.ReserveMasterUpload(ctx, "plain.mp3", "music/artist", "", "primary", int64(len(payload)), 255, store.AdminAudit{})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = svc.UploadMasterBytes(ctx, ticket.ID, bytes.NewReader(payload), store.AdminAudit{}); err != nil {
					t.Fatal(err)
				}
			} else {
				stage, err := svc.Stage(ctx, bytes.NewReader(payload), int64(len(payload)))
				if err != nil {
					t.Fatal(err)
				}
				defer stage.Close()
				if _, err = svc.Publish(ctx, stage, "plain.mp3", "music/artist", "", false, 255, store.AdminAudit{}); err != nil {
					t.Fatal(err)
				}
			}
			ids, err := db.Media().EnsureObjects(ctx, []store.MediaObject{{Path: name, Kind: "audio"}})
			if err != nil {
				t.Fatal(err)
			}
			identity := ids[name]
			check := func(scope, name string) {
				t.Helper()
				tree, err := svc.Tree(ctx, scope)
				if err != nil {
					t.Fatal(err)
				}
				search, err := svc.Search(ctx, "plain", scope)
				if err != nil {
					t.Fatal(err)
				}
				for _, items := range [][]TreeItem{tree.Items, search.Items} {
					found := false
					for _, item := range items {
						if item.Path != name {
							continue
						}
						found = true
						if item.MediaID == "" || item.MediaID != identity {
							t.Fatalf("tree or search changed identity: %+v", item)
						}
						encoded, err := json.Marshal(item)
						if err != nil || bytes.Contains(encoded, []byte(`"encryption":`)) {
							t.Fatal("unexpected Admin JSON field", err)
						}
					}
					if !found {
						t.Fatal("plain item missing", name)
					}
				}
			}
			check("music/artist", name)
			if _, err = svc.Rename(ctx, "music/artist", "tree-renamed", store.AdminAudit{}); err != nil {
				t.Fatal(err)
			}
			name = "music/tree-renamed/plain.mp3"
			check("music/tree-renamed", name)
		})
	}
}

func TestAdminLyricTreeAndSearchIncludeIdentity(t *testing.T) {
	_, _, svc := deleteFixture(t)
	ctx := context.Background()
	payload := []byte("[00:00.00] plain-admin-lyric")
	stage, err := svc.Stage(ctx, bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	name, err := svc.Publish(ctx, stage, "plain.lrc", "", "", true, 255, store.AdminAudit{})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := svc.Tree(ctx, "lyrics")
	if err != nil {
		t.Fatal(err)
	}
	search, err := svc.Search(ctx, "plain", "lyrics")
	if err != nil {
		t.Fatal(err)
	}
	for _, items := range [][]TreeItem{tree.Items, search.Items} {
		found := false
		for _, item := range items {
			if item.Path == name {
				found = true
				if item.Media || !ownedObjectID.MatchString(item.MediaID) {
					t.Fatalf("lyric identity missing: %+v", item)
				}
			}
		}
		if !found {
			t.Fatal("plain lyric missing")
		}
	}
}
