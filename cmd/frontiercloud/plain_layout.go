package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func initializeRuntimeSchema(ctx context.Context, database store.Store, settings config.Config) error {
	if err := checkPlainLayout(settings); err != nil {
		return err
	}
	return database.Initialize(ctx)
}

func checkPlainLayout(settings config.Config) error {
	for _, name := range []string{
		filepath.Join(settings.DataRoot, ".sealed-tree"),
		filepath.Join(settings.DataRoot, "media-keys"),
		filepath.Join(settings.DataRoot, "media", ".opaque-aliases"),
		filepath.Join(settings.SecretsDirectory, "tree-master.key"),
	} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("incompatible data layout, use a separate Plain volume")
		}
	}
	return nil
}

func openRuntimeIdentity(ctx context.Context, database store.Store, settings config.Config) (*node.Identity, error) {
	return node.Initialize(ctx, database.Nodes(), settings.SecretsDirectory)
}
