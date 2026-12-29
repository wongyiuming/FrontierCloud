package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// Standalone tracks have a durable media ID but no placement ledger. Use
// the same file metadata on the cold listing and on every position check.
func localMusicVersion(info fs.FileInfo) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d:%d", info.Size(), info.ModTime().UnixNano()))
	return hex.EncodeToString(sum[:])
}

// MusicPositionPath resolves the current locator without a catalog scan,
// transfer grant or node read. The repository also checks the active owner,
// visibility and version in the position transaction. Offline placements
// remain eligible for retry. Delivery independently checks reachability.
func (s *Service) MusicPositionPath(ctx context.Context, id, version string) (string, error) {
	if !ownedObjectID.MatchString(id) || !ownedObjectID.MatchString(version) {
		return "", store.ErrProgressInvalid
	}
	release, err := s.acquire(ctx, false)
	if err != nil {
		return "", err
	}
	defer release()
	if err := s.ready(); err != nil {
		return "", err
	}
	role, err := s.role(ctx)
	if err != nil {
		return "", err
	}
	var name, etag string
	var size int64
	switch role {
	case "Master":
		row, err := s.pool.Resource(ctx, id)
		if errors.Is(err, store.ErrNodeState) {
			return "", store.ErrProgressUnavailable
		}
		if err != nil {
			return "", err
		}
		if row.Kind != "audio" || row.State != "active" || row.Bytes <= 0 || row.ETag == "" || store.GlobalMusicVersion(row) != version {
			return "", store.ErrProgressUnavailable
		}
		if row.RelationshipID != nil {
			return row.Path, nil
		}
		name, size, etag, id = row.Path, row.Bytes, row.ETag, row.ObjectID
	case "Standalone":
	default:
		return "", store.ErrProgressUnavailable
	}
	local, err := s.repository.ObjectByID(ctx, id)
	if err != nil {
		return "", err
	}
	if local == nil || local.Kind != "audio" || name != "" && name != local.Path ||
		!categoryShape(path.Dir(local.Path), "music") || !validExt("music", local.Path) || strings.HasPrefix(path.Base(local.Path), ".") {
		return "", store.ErrProgressUnavailable
	}
	info, err := s.safeInfo(local.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", store.ErrProgressUnavailable
	}
	if role == "Standalone" {
		if localMusicVersion(info) != version {
			return "", store.ErrProgressUnavailable
		}
	} else if _, published := plaintextContentDigest(etag); info.Size() != size ||
		!published && etag != fmt.Sprintf("\"%x-%x\"", info.ModTime().Unix(), info.Size()) {
		return "", store.ErrProgressUnavailable
	}
	return local.Path, nil
}
