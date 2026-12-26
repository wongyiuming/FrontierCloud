package media

import (
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// BrowserPlan resolves managed names in batches under the current shared lease.
func (d *Download) BrowserPlan(limit int) ([]DownloadEntry, error) {
	if limit <= 0 {
		return nil, ErrPath
	}
	entries := []DownloadEntry{}
	err := d.walkPlan(func(entry DownloadEntry) {
		if len(entries) <= limit {
			entries = append(entries, entry)
		}
	})
	if err != nil {
		return nil, err
	}
	if len(entries) > limit {
		return nil, ErrUploadSize
	}
	return entries, nil
}

func (d *Download) walkPlan(collect func(DownloadEntry)) error {
	const batchSize = 500
	pending := make([]DownloadEntry, 0, batchSize)
	seen := map[string]bool{}
	globalFacts := map[string]store.GlobalMedia{}
	for _, row := range d.globals {
		globalFacts[row.ID] = row
	}
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		objects := []store.MediaObject{}
		for _, entry := range pending {
			if entry.MediaID != "" {
				continue
			}
			kind := "audio"
			if strings.HasPrefix(entry.Path, "vido/") {
				kind = "video"
			} else if strings.HasPrefix(entry.Path, "lyrics/") {
				kind = "lyric"
			}
			objects = append(objects, store.MediaObject{Path: entry.Path, Kind: kind})
		}
		ids := map[string]string{}
		if len(objects) != 0 {
			var err error
			ids, err = d.service.repository.EnsureObjects(d.ctx, objects)
			if err != nil {
				return err
			}
		}
		for i := range pending {
			if pending[i].MediaID == "" {
				pending[i].MediaID = ids[pending[i].Path]
			}
			if !ownedObjectID.MatchString(pending[i].MediaID) {
				return store.ErrNodeState
			}
		}
		for _, entry := range pending {
			if row, ok := globalFacts[entry.MediaID]; ok {
				entry.Transport = row.Transport
				entry.ObjectID = row.ObjectID
			}
			// Until identities are known, Snapshot holds the immutable revision.
			entry.Snapshot = downloadSnapshot(entry.MediaID, entry.Path, entry.Bytes, entry.Snapshot)
			collect(entry)
		}
		pending = pending[:0]
		return nil
	}
	add := func(name, id string, size int64, revision string) error {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		if seen[name] {
			return nil
		}
		if !managedObject(name, false) || id != "" && !ownedObjectID.MatchString(id) {
			return store.ErrNodeState
		}
		if id == "" {
			info, err := d.service.safeInfo(name)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return ErrPath
			}
			size, revision = info.Size(), strconv.FormatInt(info.ModTime().UnixNano(), 10)
		}
		seen[name] = true
		pending = append(pending, DownloadEntry{Path: name, MediaID: id, Filename: path.Base(name), Bytes: size, Snapshot: revision})
		if len(pending) == batchSize {
			return flush()
		}
		return nil
	}
	for _, row := range d.globals {
		// Download already resolved this logical identity under this same lease.
		// Local placements additionally require their declared bytes to exist.
		if !ownedObjectID.MatchString(row.ID) {
			return store.ErrNodeState
		}
		revision := globalDownloadRevision(row)
		if row.RelationshipID == nil {
			info, err := d.service.safeInfo(row.Path)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Size() != row.Bytes {
				return store.ErrNodeState
			}
			// The catalog revision describes placement, not changes to
			// the actual local file since the selection was issued.
			revision += ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
		}
		if err := add(row.Path, row.ID, row.Bytes, revision); err != nil {
			return err
		}
	}
	var visit func(string) error
	visit = func(dir string) error {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		info, err := d.service.safeInfo(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return ErrPath
		}
		file, err := d.service.root.Open(dir)
		if err != nil {
			return err
		}
		defer file.Close()
		for {
			children, readErr := file.ReadDir(128)
			for _, child := range children {
				if child.Type()&os.ModeSymlink != 0 || strings.HasPrefix(child.Name(), ".") {
					continue
				}
				name := dir + "/" + child.Name()
				if child.IsDir() {
					if len(strings.Split(name, "/")) <= 3 {
						if err := visit(name); err != nil {
							return err
						}
					}
				} else if child.Type().IsRegular() && managedObject(name, false) {
					if err := add(name, "", 0, ""); err != nil {
						return err
					}
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	for _, item := range d.Items {
		if len(d.globals) > 0 && !strings.HasPrefix(item.Path, "lyrics/") {
			continue
		}
		if item.Directory {
			if err := visit(item.Path); err != nil {
				return err
			}
		} else if err := add(item.Path, "", 0, ""); err != nil {
			return err
		}
	}
	return flush()
}
