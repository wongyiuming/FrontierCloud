//go:build linux

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/deployment"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/fsutil"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/maintenance"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func preparePlainRuntime(ctx context.Context, settings config.Config, gate *maintenance.Gate) error {
	if settings.DatabaseType != config.DatabaseSQLite {
		return errors.New("plain bootstrap requires SQLite")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return gate.SerializeBootstrap(ctx, func(ctx context.Context) error {
		resuming, err := gate.Bootstrapping()
		if err != nil {
			return err
		}
		if !resuming {
			if _, err := os.Lstat(settings.SQLitePath); err == nil {
				return nil
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if enabled, err := gate.Enabled(); err != nil || enabled {
				return maintenance.ErrState
			}
			for _, path := range []string{
				settings.SQLitePath + "-wal", settings.SQLitePath + "-shm", settings.SQLitePath + "-journal",
				filepath.Join(settings.DataRoot, deployment.Binding),
				filepath.Join(settings.DataRoot, ".sealed-tree"),
				filepath.Join(settings.SecretsDirectory, "node-vault.key"),
				filepath.Join(settings.SecretsDirectory, "tree-master.key"),
			} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					return errors.New("database missing from an existing deployment")
				}
			}
		}
		local := store.NodePromotion{Role: "Follower", Endpoint: settings.StorageEndpoint}
		if settings.DeploymentMode == config.DeploymentBusiness {
			origin, err := node.MasterEndpoint(settings.AdminOrigin)
			if err != nil {
				return err
			}
			local.Role, local.Endpoint, local.Allocation = "Master", origin, store.GiB
		}
		if err := gate.EnterBootstrap(ctx, func(ctx context.Context) (result error) {
			root, err := os.OpenRoot(settings.DataRoot)
			if err != nil {
				return err
			}
			defer root.Close()
			_, local.PhysicalFree, err = fsutil.DiskUsage(root)
			if err != nil {
				return err
			}
			db, err := openRuntimeStore(ctx, settings)
			if err != nil {
				return err
			}
			defer func() { result = errors.Join(result, db.Close()) }()
			if err := initializeRuntimeSchema(ctx, db, settings); err != nil {
				return err
			}
			identity, err := freshBootstrapIdentity(ctx, db, settings.SecretsDirectory)
			if err != nil {
				return fmt.Errorf("read fresh deployment identity: %w", err)
			}
			if identity.Role != "Standalone" {
				if identity.Role != local.Role || identity.Endpoint != local.Endpoint {
					return store.ErrNodeState
				}
				return identity.CheckNativeRuntime(ctx, settings.DataRoot)
			}
			if err = identity.RecordNativeRuntime(ctx, settings.DataRoot); err != nil {
				return err
			}
			_, err = db.Nodes().PromoteIdentity(ctx, local, store.NodeAudit{Actor: "fresh-deployment"})
			return err
		}); err != nil {
			return err
		}
		return gate.ResumeBootstrap(ctx, func(context.Context) error { return nil })
	})
}

func freshBootstrapIdentity(ctx context.Context, db store.Store, secrets string) (*node.Identity, error) {
	_, err := db.Nodes().ReadIdentity(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return node.Initialize(ctx, db.Nodes(), secrets)
	case err != nil:
		return nil, err
	default:
		return node.OpenExisting(ctx, db.Nodes(), secrets)
	}
}
