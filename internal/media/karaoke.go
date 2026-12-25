package media

import (
	"context"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"os"
	"path"
	"strings"
)

type KaraokeMedia struct {
	Kind, ID, Path, Type string
	Transport, ObjectID  string
	SizeBytes            int64
	HasLyrics            bool
}

func (s *Service) ResolveKaraoke(ctx context.Context, token string) (KaraokeMedia, error) {
	if s.identity == nil {
		return KaraokeMedia{}, os.ErrNotExist
	}
	kind, id, e := s.identity.ResolveKaraoke(token)
	if e != nil {
		return KaraokeMedia{}, os.ErrNotExist
	}
	role, e := s.role(ctx)
	if e != nil {
		return KaraokeMedia{}, e
	}
	if role == "Follower" || kind == "global" && role != "Master" {
		return KaraokeMedia{}, os.ErrNotExist
	}
	release, e := s.acquire(ctx, false)
	if e != nil {
		return KaraokeMedia{}, e
	}
	defer release()
	if e = s.ready(); e != nil {
		return KaraokeMedia{}, e
	}
	var name, typ, transport, objectID string
	var size int64
	if kind == "global" {
		row, _, e := s.resolveGlobal(ctx, id, "")
		if e != nil {
			return KaraokeMedia{}, e
		}
		name, typ = row.Path, row.Kind
		transport, objectID, size = row.Transport, row.ObjectID, row.Bytes
	} else {
		row, e := s.repository.ObjectByID(ctx, id)
		if e != nil {
			return KaraokeMedia{}, e
		}
		if row == nil {
			return KaraokeMedia{}, os.ErrNotExist
		}
		object, e := s.ValidateTrack(row.Path)
		if e != nil || object.Kind != row.Kind {
			return KaraokeMedia{}, os.ErrNotExist
		}
		name, typ = row.Path, row.Kind
		info, e := s.safeInfo(name)
		if e != nil {
			return KaraokeMedia{}, e
		}
		transport, objectID, size = "Local", row.ID, info.Size()
	}
	if typ != "audio" && typ != "video" {
		return KaraokeMedia{}, os.ErrNotExist
	}
	// A handle identifies a track. Recheck visibility on every use, including
	// previously issued handles and requests to attach a recording snapshot.
	hiddenPaths, e := s.repository.HiddenPaths(ctx)
	if e != nil {
		return KaraokeMedia{}, e
	}
	if hidden(name, hiddenPaths) {
		return KaraokeMedia{}, os.ErrNotExist
	}
	result := KaraokeMedia{Kind: kind, ID: id, Path: name, Type: typ, Transport: transport, ObjectID: objectID, SizeBytes: size}
	if typ == "audio" {
		linked, e := s.repository.LyricPath(ctx, id)
		if e != nil {
			return KaraokeMedia{}, e
		}
		if !s.validLyric(linked) {
			if kind == "global" {
				if e = s.ensureDefaultLyric(); e == nil {
					e = s.pool.BindGlobalLyric(ctx, id, store.MediaObject{Kind: "lyric", Path: defaultLyric})
				}
				linked = defaultLyric
			} else {
				linked, e = s.lyricFor(ctx, store.MediaObject{ID: id, Path: name, Kind: typ})
			}
			if e != nil {
				return KaraokeMedia{}, e
			}
		}
		result.HasLyrics = s.validLyric(linked)
	}
	return result, nil
}
func (s *Service) KaraokeLyrics(ctx context.Context, v KaraokeMedia) ([]LyricEntry, error) {
	if v.Kind == "global" {
		return s.LyricsResource(ctx, "", v.ID)
	}
	return s.Lyrics(ctx, v.Path)
}
func (s *Service) KaraokeMetadata(ctx context.Context, token string) (store.RecordingMetadata, error) {
	v, e := s.ResolveKaraoke(ctx, token)
	if e != nil {
		return store.RecordingMetadata{}, e
	}
	metadata := store.RecordingMetadata{Title: strings.TrimSuffix(path.Base(v.Path), path.Ext(v.Path)), Lyrics: []store.RecordingLyric{}}
	if v.HasLyrics {
		entries, e := s.KaraokeLyrics(ctx, v)
		if e != nil {
			return metadata, e
		}
		for _, line := range entries {
			metadata.Lyrics = append(metadata.Lyrics, store.RecordingLyric{Time: line.Time, Text: line.Text})
		}
	}
	return metadata, nil
}
