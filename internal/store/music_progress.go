package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
)

var (
	ErrProgressConflict    = errors.New("music progress has a newer writer or sequence")
	ErrProgressInvalid     = errors.New("invalid music progress")
	ErrProgressUnavailable = errors.New("music progress target unavailable")
)

// MusicProgress is internal to the authority. Path identifies the visible
// directory queue. Writer is a digest scoped to the authenticated session.
type MusicProgress struct {
	ResourceID, Version, Path, State string
	// TrackNumber is calculated from the current catalog only on reads.
	TrackNumber                               int
	Writer                                    string `json:"-"`
	PositionMS, DurationMS                    int64
	Generation, Sequence, Revision, UpdatedMS int64
}

type MusicProgressRepository interface {
	MusicProgress(context.Context, KaraokeUser) (MusicProgress, error)
	SaveMusicProgress(context.Context, KaraokeUser, MusicProgress) (MusicProgress, error)
}

// GlobalMusicVersion follows a resource across an authorized rename.
// Changing its storage object or replacing its bytes invalidates the offset.
func GlobalMusicVersion(row GlobalMedia) string {
	b, _ := json.Marshal([3]string{row.ObjectID, row.ETag, strconv.FormatInt(row.Bytes, 10)})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
