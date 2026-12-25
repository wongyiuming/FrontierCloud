//go:build !linux

package main

import (
	"context"
	"errors"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/maintenance"
)

func preparePlainRuntime(context.Context, config.Config, *maintenance.Gate) error {
	return errors.New("plain deployment requires Linux")
}
