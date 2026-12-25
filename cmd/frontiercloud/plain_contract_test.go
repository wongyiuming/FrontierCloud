package main

import (
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlainRuntimeNoKeyExchange(t *testing.T) {
	for _, mode := range []string{config.DeploymentBusiness, config.DeploymentStorage} {
		for _, route := range nativeHTTPFixtureMode(t, mode).Routes() {
			for _, part := range []string{"/crypto/", "media-crypto-sw", "/opaque-media", "/upload/selected", "audio-key", "lyrics-key"} {
				if strings.Contains(route.Path, part) {
					t.Errorf("unexpected route %s", route.Path)
				}
			}
		}
	}
}
func TestPlainRejectsForeignLayout(t *testing.T) {
	for _, path := range []string{"media-keys", ".sealed-tree", "media/.opaque-aliases", "secrets/tree-master.key"} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, path), 0700); err != nil {
			t.Fatal(err)
		}
		if checkPlainLayout(config.Config{DataRoot: root, SecretsDirectory: filepath.Join(root, "secrets")}) == nil {
			t.Error("foreign layout accepted:", path)
		}
	}
}
