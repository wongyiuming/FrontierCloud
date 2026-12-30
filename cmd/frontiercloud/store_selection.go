package main

import (
	"context"

	"github.com/wongyiuming/frontiercloud/internal/config"
	"github.com/wongyiuming/frontiercloud/internal/deployment"
	"github.com/wongyiuming/frontiercloud/internal/node"
	"github.com/wongyiuming/frontiercloud/internal/store"
)

func bindStore(ctx context.Context, c config.Config) error {
	return deployment.Bind(ctx, c, func(ctx context.Context) error {
		db, err := openExistingStore(ctx, c)
		if err != nil {
			return err
		}
		defer db.Close()
		_, err = node.OpenExisting(ctx, db.Nodes(), c.SecretsDirectory)
		return err
	})
}

func openRuntimeStore(ctx context.Context, c config.Config) (store.Store, error) {
	if err := bindStore(ctx, c); err != nil {
		return nil, err
	}
	return openStore(c)
}
