package business_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type adminIdentityCounter struct {
	store.MediaRepository
	scope        string
	ensures, ids int
}

func (r *adminIdentityCounter) EnsureObjects(ctx context.Context, objects []store.MediaObject) (map[string]string, error) {
	r.ensures++
	r.ids += len(objects)
	return r.MediaRepository.EnsureObjects(ctx, objects)
}
func (r *adminIdentityCounter) reset() { r.ensures, r.ids = 0, 0 }

func (r *adminIdentityCounter) DeleteOperations(ctx context.Context) ([]store.DeleteOperation, error) {
	operations, err := r.MediaRepository.DeleteOperations(ctx)
	if err != nil {
		return nil, err
	}
	result := []store.DeleteOperation{}
	for _, operation := range operations {
		if len(operation.Items) != 0 && strings.HasPrefix(operation.Items[0].Path, r.scope+"/") {
			result = append(result, operation)
		}
	}
	return result, nil
}

func TestAdminLocalTreeAndSearchUseNativeIdentityBatches(t *testing.T) {
	db := database(t)
	ctx := context.Background()
	raw := db.(interface{ Database() *sql.DB }).Database()
	repository := db.Media()
	scope := "music/" + t.Name()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(scope)), 0755); err != nil {
		t.Fatal(err)
	}
	objects := make([]store.MediaObject, 1001)
	for i := range objects {
		objects[i] = store.MediaObject{Path: fmt.Sprintf("%s/track%04d.mp3", scope, i), Kind: "audio"}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(objects[i].Path)), []byte("ID3batch"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	identities, err := repository.EnsureObjects(ctx, objects)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(objects))
	for i, object := range objects {
		ids[i] = identities[object.Path]
	}

	t.Cleanup(func() {
		for start := 0; start < len(ids); start += 500 {
			batch := ids[start:min(start+500, len(ids))]
			args := make([]any, len(batch))
			for i, id := range batch {
				args[i] = id
			}
			where := " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",") + ")"
			if _, err := raw.Exec("DELETE FROM media_objects WHERE media_id"+where, args...); err != nil {
				t.Error(err)
			}
		}
	})
	counted := &adminIdentityCounter{MediaRepository: repository, scope: scope}
	svc, err := media.New(root, counted, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Close() })
	assertCalls := func(batches, identities int) {
		t.Helper()
		if counted.ids != identities || counted.ensures != batches {
			t.Fatalf("identity queries = %d, ids = %d", counted.ensures, counted.ids)
		}
	}
	for range 2 {
		counted.reset()
		tree, err := svc.Tree(ctx, scope)
		if err != nil || len(tree.Items) != len(objects) {
			t.Fatal("large native tree", len(tree.Items), err)
		}
		assertCalls(1, 1001)
		for _, item := range tree.Items {
			if item.MediaID != identities[item.Path] {
				t.Fatal("identity changed", item)
			}
		}
	}
	counted.reset()
	result, err := svc.Search(ctx, "track", scope)
	if err != nil || len(result.Items) != 200 || !result.Truncated || result.Items[0].MediaID != ids[0] {
		t.Fatal("search cap or identity changed", len(result.Items), err)
	}
	assertCalls(1, 200)
	counted.reset()
	if result, err := svc.Search(ctx, "not-found", scope); err != nil || len(result.Items) != 0 {
		t.Fatal("empty search", result, err)
	}
	assertCalls(0, 0)
	counted.reset()
	if result, err := svc.Search(ctx, "track1000", scope); err != nil || len(result.Items) != 1 || result.Items[0].MediaID != ids[1000] {
		t.Fatal("last result identity changed", result, err)
	}
	assertCalls(1, 1)
}
