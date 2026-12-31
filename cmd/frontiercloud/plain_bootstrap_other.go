//go:build !linux

package main

import (
	"context"
	"errors"

	"github.com/wongyiuming/frontiercloud/internal/config"
	"github.com/wongyiuming/frontiercloud/internal/maintenance"
)

func preparePlainRuntime(context.Context, config.Config, *maintenance.Gate) error {
	return errors.New("plain deployment requires Linux")
}
