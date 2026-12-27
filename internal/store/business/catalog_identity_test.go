package business_test

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func catalogIdentities(n int) []store.MediaObject {
	items := make([]store.MediaObject, n)
	for i := range items {
		items[i] = store.MediaObject{Path: fmt.Sprintf("lyrics/album-%03d/song-%04d.lrc", i%50, i), Kind: "lyric"}
	}
	return items
}

func TestCatalogIdentityBatchConsistency(t *testing.T) {
	db := database(t)
	ctx := t.Context()
	items := catalogIdentities(1001)
	original := slices.Clone(items)
	known, err := db.Media().EnsureObjects(ctx, items[:900])
	if err != nil {
		t.Fatal(err)
	}
	all, err := db.Media().EnsureObjects(ctx, items)
	if err != nil || len(all) != len(items) || !slices.Equal(items, original) {
		t.Fatal("mixed discovery mutated input or lost files", len(all), err)
	}
	for name, id := range known {
		if all[name] != id {
			t.Fatal("registered identity changed", name)
		}
	}
	gen := db.Media().(interface{ CatalogGeneration() uint64 })
	before := gen.CatalogGeneration()
	reversed := slices.Clone(items)
	slices.Reverse(reversed)
	reversed = append(reversed, store.MediaObject{Path: " /" + items[0].Path + " ", Kind: "lyric"})
	again, err := db.Media().EnsureObjects(ctx, reversed)
	if err != nil || !maps.Equal(all, again) {
		t.Fatal("unordered or duplicate paths changed identity", err)
	}
	conflict := items[0]
	conflict.Kind = "audio"
	if _, err = db.Media().EnsureObjects(ctx, append(items, conflict)); err == nil {
		t.Fatal("conflicting kind accepted")
	}
	if _, err = db.Media().EnsureObjects(ctx, []store.MediaObject{conflict}); err == nil {
		t.Fatal("stored kind conflict accepted")
	}
	if gen.CatalogGeneration() != before {
		t.Fatal("read-only discovery or conflict invalidated catalog")
	}
}

func BenchmarkExistingCatalogIdentities(b *testing.B) {
	db, err := sqlite.Open(filepath.Join(b.TempDir(), "fixture.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	ctx := b.Context()
	if err = db.Initialize(ctx); err != nil {
		b.Fatal(err)
	}
	items := catalogIdentities(1000)
	known, err := db.Media().EnsureObjects(ctx, items)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		result, err := db.Media().EnsureObjects(ctx, items)
		if err != nil || !maps.Equal(known, result) {
			b.Fatal("identity mismatch", err)
		}
	}
}
