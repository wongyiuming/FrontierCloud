package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"time"

	"github.com/wongyiuming/frontiercloud/internal/config"
	"github.com/wongyiuming/frontiercloud/internal/maintenance"
	"github.com/wongyiuming/frontiercloud/internal/node"
	"github.com/wongyiuming/frontiercloud/internal/store"
	"github.com/wongyiuming/frontiercloud/internal/store/sqlite"
)

func reconcileArchivedRecordingsCommand(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("reconcile-archived-recordings", flag.ContinueOnError)
	path := flags.String("manifest", "", "private manifest verified against the retired owners' backups")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *path == "" {
		return errors.New("reconcile-archived-recordings requires an explicit manifest")
	}
	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	defer f.Close()
	var manifest struct {
		Master     string                    `json:"master_id"`
		User       string                    `json:"user_id"`
		Recordings []store.ArchivedRecording `json:"recordings"`
	}
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&manifest) != nil || decoder.Decode(new(any)) != io.EOF ||
		!node.ValidIdentifier(manifest.Master) || !node.ValidIdentifier(manifest.User) || len(manifest.Recordings) == 0 {
		return errors.New("invalid archived recording manifest")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	gate, err := maintenance.OpenExisting(cfg.DataRoot)
	if err != nil {
		return err
	}
	defer gate.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var released int64
	err = gate.InspectExistingSQLite(ctx, cfg.DataRoot, cfg.SQLitePath, func(ctx context.Context, check func() error) error {
		if err := bindStore(ctx, cfg); err != nil {
			return err
		}
		db, err := sqlite.OpenExisting(ctx, cfg.SQLitePath)
		if err != nil {
			return err
		}
		defer db.Close()
		if err := check(); err != nil {
			return err
		}
		released, err = db.Maintenance().ReconcileArchivedRecordings(ctx, manifest.Master, manifest.User, manifest.Recordings)
		return err
	})
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string]any{
		"reconciled": len(manifest.Recordings), "released_bytes": released, "status": "deleting",
	})
}
