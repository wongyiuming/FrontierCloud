//go:build !linux

package main

import (
	"context"
	"errors"

	"github.com/wongyiuming/fronitercloud/internal/config"
	"github.com/wongyiuming/fronitercloud/internal/maintenance"
)

func preparePlainRuntime(context.Context, config.Config, *maintenance.Gate) error {
	return errors.New("plain deployment requires Linux")
}
