package media

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type adminTreeIdentityCounter struct {
	store.MediaRepository
	ensure  int
	batches [][]store.MediaObject
}

func (r *adminTreeIdentityCounter) EnsureObjects(ctx context.Context, objects []store.MediaObject) (map[string]string, error) {
	r.ensure++
	r.batches = append(r.batches, append([]store.MediaObject(nil), objects...))
	return r.MediaRepository.EnsureObjects(ctx, objects)
}

func (r *adminTreeIdentityCounter) reset() { r.ensure, r.batches = 0, nil }

func (r *adminTreeIdentityCounter) check(t *testing.T, items []TreeItem) {
	t.Helper()
	if r.ensure != 0 {
		t.Fatal("recreated global identities", r.ensure)
	}
	for _, item := range items {
		if item.Kind == "file" && !ownedObjectID.MatchString(item.MediaID) {
			t.Fatal("invalid global identity", item.Path, item.MediaID)
		}
	}
}

type invalidAdminTreeIdentityPool struct {
	store.PoolRepository
	id string
}

func (p *invalidAdminTreeIdentityPool) ManagementResources(ctx context.Context, scope string, exact bool) ([]store.GlobalMedia, error) {
	rows, err := p.PoolRepository.ManagementResources(ctx, scope, exact)
	if err == nil && len(rows) != 0 {
		rows[0].ID = p.id
	}
	return rows, err
}

func TestAdminGlobalTreeUsesStoredIdentitiesAndSearchCap(t *testing.T) {
	_, db, svc := masterFixture(t)
	ctx := context.Background()
	repo := db.Media()
	objects := make([]store.MediaObject, 1001)
	for i := range objects {
		directory := "music/batch/inner"
		if i < 10 {
			directory = "music/batch"
		}
		objects[i] = store.MediaObject{Path: fmt.Sprintf("%s/item-%04d.mp3", directory, i), Kind: "audio"}
	}
	ids, err := repo.EnsureObjects(ctx, objects)
	if err != nil {
		t.Fatal(err)
	}
	manifest := make([]store.LocalMedia, len(objects))
	for i, object := range objects {
		object.ID = ids[object.Path]
		manifest[i] = store.LocalMedia{MediaObject: object, Bytes: 34, ETag: `"` + strings.Repeat("1", 64) + `"`}
	}
	if err := db.Pool().AdoptMasterLocal(ctx, int64(len(manifest))*34, 10*store.GiB, manifest); err != nil {
		t.Fatal(err)
	}
	// Logical global identity and owner storage-object identity need not match.
	if _, err := db.Database().Exec("UPDATE global_media_objects SET object_id=? WHERE media_id=?", strings.Repeat("e", 64), ids[objects[0].Path]); err != nil {
		t.Fatal(err)
	}
	if err := svc.Hide(ctx, []string{"music/batch"}, true, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	counted := &adminTreeIdentityCounter{MediaRepository: repo}
	svc.repository = counted

	tree, err := svc.Tree(ctx, "music/batch")
	if err != nil || len(tree.Items) != 11 {
		t.Fatal("current layer changed", len(tree.Items), err)
	}
	counted.check(t, tree.Items)
	for _, item := range tree.Items {
		if !item.Hidden {
			t.Fatal("batch decoration lost inherited hidden state", item.Path)
		}
		if item.Kind == "file" && item.MediaID != ids[item.Path] {
			t.Fatal("logical identity changed", item)
		}
	}

	counted.reset()
	search, err := svc.Search(ctx, "item", "music/batch")
	if err != nil || len(search.Items) != 200 || !search.Truncated {
		t.Fatal("search result cap changed", len(search.Items), search.Truncated, err)
	}
	counted.check(t, search.Items)
	counted.reset()
	search, err = svc.Search(ctx, "item-0000", "music/batch")
	if err != nil || len(search.Items) != 1 || search.Items[0].MediaID != ids[objects[0].Path] {
		t.Fatal("matched identity missing", search, err)
	}
	counted.check(t, search.Items)
	counted.reset()
	search, err = svc.Search(ctx, "never-matches-any-file", "music/batch")
	if err != nil || len(search.Items) != 0 || search.Truncated {
		t.Fatal("empty search changed", search, err)
	}
	counted.check(t, search.Items)

	// Fault injection changes only the rows returned by the real pool. A broken
	// global identity must never fall back to creating a local object identity.
	realPool := svc.pool
	for _, invalid := range []string{"", "not-a-valid-global-id"} {
		svc.pool = &invalidAdminTreeIdentityPool{PoolRepository: realPool, id: invalid}
		for name, operation := range map[string]func() error{
			"tree":   func() error { _, err := svc.Tree(ctx, "music/batch"); return err },
			"search": func() error { _, err := svc.Search(ctx, "item", "music/batch"); return err },
		} {
			counted.reset()
			if err := operation(); !errors.Is(err, store.ErrNodeState) || counted.ensure != 0 {
				t.Fatal("invalid global identity was repaired or queried", invalid, name, err, counted.ensure)
			}
		}
	}
}
