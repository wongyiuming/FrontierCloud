package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/bootstrap"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/maintenance"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestPlainTLSBootstrapAndRestart(t *testing.T) {
	for _, role := range []string{"Master", "Direct", "Relay"} {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			cfg := config.Config{DataRoot: dir, SQLitePath: filepath.Join(dir, "data.db"), DatabaseType: config.DatabaseSQLite, SecretsDirectory: filepath.Join(dir, "secrets"), TLSEnabled: true, DeploymentMode: config.DeploymentBusiness, AdminOrigin: "https://master.example", PublicOrigin: "https://master.example"}
			expected := "Master"
			if role != "Master" {
				expected = "Follower"
				cfg.DeploymentMode = config.DeploymentStorage
				cfg.StorageEndpoint = "https://storage.example"
				cfg.StorageTransport = "direct"
				if role == "Relay" {
					cfg.StorageEndpoint += ":8443"
					cfg.StorageTransport = "relay"
				}
			}
			if err := bootstrap.InitializeMedia(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(cfg.SecretsDirectory, 0700); err != nil {
				t.Fatal(err)
			}
			gate, err := maintenance.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			var id, path string
			payload := []byte("ID3plain-byte-for-byte")
			for attempt := 0; attempt < 2; attempt++ {
				if err = preparePlainRuntime(ctx, cfg, gate); err != nil {
					t.Fatal("bootstrap", attempt, err)
				}
				db, err := openRuntimeStore(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				if err = initializeRuntimeSchema(ctx, db, cfg); err != nil {
					t.Fatal(err)
				}
				identity, err := openRuntimeIdentity(ctx, db, cfg)
				if err != nil || identity.Role != expected || identity.ID == "" || attempt > 0 && identity.ID != id {
					t.Fatalf("identity %v: %v", attempt, err)
				}
				id = identity.ID
				if err = identity.CheckNativeRuntime(ctx, dir); err != nil {
					t.Fatal(err)
				}
				svc, err := media.NewContext(ctx, filepath.Join(dir, "media"), db.Media(), identity)
				if err != nil {
					t.Fatal(err)
				}
				if role == "Master" {
					if attempt == 0 {
						control := node.NewService(db.Nodes(), identity, nil)
						svc.ConfigureCluster(db.Nodes(), db.Pool(), control)
						ticket, e := svc.ReserveMasterUpload(ctx, "track.mp3", "music/album", "", "primary", int64(len(payload)), 255, store.AdminAudit{})
						if e != nil {
							t.Fatal(e)
						}
						receipt, e := svc.UploadMasterBytes(ctx, ticket.ID, bytes.NewReader(payload), store.AdminAudit{})
						if e != nil {
							t.Fatal(e)
						}
						path = receipt.Path
					}
					if path != "music/album/track.mp3" {
						t.Fatal(path)
					}
					actual, e := os.ReadFile(filepath.Join(dir, "media", path))
					if e != nil || !bytes.Equal(actual, payload) {
						t.Fatal("unexpected disk bytes", e)
					}
				}
				svc.Close()
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
				if err = checkPlainLayout(cfg); err != nil {
					t.Fatal(err)
				}
				if _, err = os.Stat(filepath.Join(dir, "media-keys")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unexpected media key directory")
				}
			}
		})
	}
}
