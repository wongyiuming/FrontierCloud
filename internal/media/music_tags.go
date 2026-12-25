package media

// Bounded tag reads only: no decoding, transcoding or whole-file buffering.
import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

const maxMusicTagBytes = 8 << 20
const maxMusicPictureBytes = 4 << 20

var ErrMetadataBusy = errors.New("music metadata is busy")

type MusicTags struct {
	Picture []byte
	MIME    string
}

func syncSafe(b []byte) int {
	if len(b) != 4 {
		return -1
	}
	n := 0
	for _, v := range b {
		if v&128 != 0 {
			return -1
		}
		n = n<<7 | int(v)
	}
	return n
}
func unSync(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		out = append(out, data[i])
		if data[i] == 255 && i+1 < len(data) && data[i+1] == 0 {
			i++
		}
	}
	return out
}
func picture(data []byte, old bool) ([]byte, string, byte) {
	if len(data) < 5 {
		return nil, "", 0
	}
	encoding := data[0]
	data = data[1:]
	if old {
		if len(data) < 4 {
			return nil, "", 0
		}
		data = data[3:]
	} else {
		end := bytes.IndexByte(data, 0)
		if end < 0 {
			return nil, "", 0
		}
		data = data[end+1:]
	}
	if len(data) == 0 {
		return nil, "", 0
	}
	kind := data[0]
	data = data[1:]
	end := -1
	if encoding == 1 || encoding == 2 {
		for i := 0; i+1 < len(data); i += 2 {
			if data[i] == 0 && data[i+1] == 0 {
				end = i + 2
				break
			}
		}
	} else {
		if i := bytes.IndexByte(data, 0); i >= 0 {
			end = i + 1
		}
	}
	if end < 0 {
		return nil, "", 0
	}
	data = data[end:]
	return validatedPicture(data, kind)
}
func validatedPicture(data []byte, kind byte) ([]byte, string, byte) {
	if len(data) == 0 || len(data) > maxMusicPictureBytes {
		return nil, "", 0
	}
	mime := http.DetectContentType(data)
	if mime != "image/jpeg" && mime != "image/png" && mime != "image/webp" && mime != "image/gif" {
		return nil, "", 0
	}
	return append([]byte(nil), data...), mime, kind
}

func readMusicTags(reader io.Reader) MusicTags {
	var tags MusicTags
	header := make([]byte, 10)
	if _, err := io.ReadFull(reader, header); err != nil {
		return tags
	}
	if string(header[:3]) != "ID3" || header[3] < 2 || header[3] > 4 {
		return tags
	}
	version := header[3]
	size := syncSafe(header[6:10])
	if size < 0 || size > maxMusicTagBytes {
		return tags
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(reader, data); err != nil {
		return tags
	}
	if version < 4 && header[5]&128 != 0 {
		data = unSync(data)
	}
	if header[5]&64 != 0 && version >= 3 {
		if len(data) < 4 {
			return tags
		}
		skip := int(binary.BigEndian.Uint32(data[:4])) + 4
		if version == 4 {
			skip = syncSafe(data[:4])
		}
		if skip < 4 || skip > len(data) {
			return tags
		}
		data = data[skip:]
	}
	for len(data) >= 6 {
		width := 10
		name := ""
		length := 0
		flags := byte(0)
		if version == 2 {
			width = 6
			name = string(data[:3])
			length = int(data[3])<<16 | int(data[4])<<8 | int(data[5])
		} else {
			if len(data) < 10 {
				break
			}
			name = string(data[:4])
			length = int(binary.BigEndian.Uint32(data[4:8]))
			if version == 4 {
				length = syncSafe(data[4:8])
			}
			flags = data[9]
		}
		if length <= 0 || length > len(data)-width {
			break
		}
		frame := data[width : width+length]
		data = data[width+length:]
		if name != "APIC" && name != "PIC" {
			continue
		}
		if version == 3 && flags&0xe0 != 0 || version == 4 && flags&0x4c != 0 {
			continue
		}
		if version == 4 && (header[5]&128 != 0 || flags&2 != 0) {
			frame = unSync(frame)
		}
		if version == 4 && flags&1 != 0 {
			if len(frame) < 4 || syncSafe(frame[:4]) != len(frame)-4 {
				continue
			}
			frame = frame[4:]
		}
		switch name {
		case "APIC", "PIC":
			p, m, k := picture(frame, version == 2)
			if len(p) > 0 && (len(tags.Picture) == 0 || k == 3) {
				tags.Picture = p
				tags.MIME = m
			}
		}
	}
	return tags
}

// Metadata uses the same path/placement authorization as streaming. Remote
// readers are closed after the tag prefix, never after downloading a song.
func (s *Service) MusicMetadata(ctx context.Context, name, id string) (MusicTags, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return s.musicMetadata(ctx, name, id)
}
func (s *Service) cachedMusicTags(key string, read func() (MusicTags, error)) (MusicTags, error) {
	s.tagsMu.Lock()
	tags, ok := s.tagsCache[key]
	if s.metadataSlots == nil {
		s.metadataSlots = make(chan struct{}, 2)
	}
	slots := s.metadataSlots
	s.tagsMu.Unlock()
	if ok {
		return tags, nil
	}
	// Every caller has already reauthorized the current path and owner
	// and file identity. Warm artwork never competes with new heavy tag reads.
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return MusicTags{}, ErrMetadataBusy
	}
	tags, err := read()
	if err != nil {
		return tags, err
	}
	size := len(tags.Picture) + len(key) + 256
	s.tagsMu.Lock()
	defer s.tagsMu.Unlock()
	if _, exists := s.tagsCache[key]; exists {
		return s.tagsCache[key], nil
	}
	if len(s.tagsCache) >= 256 || s.tagsBytes+size > 32<<20 {
		s.tagsCache = nil
		s.tagsBytes = 0
	}
	if s.tagsCache == nil {
		s.tagsCache = map[string]MusicTags{}
	}
	s.tagsCache[key] = tags
	s.tagsBytes += size
	return tags, nil
}
func (s *Service) musicMetadata(ctx context.Context, name, id string) (MusicTags, error) {
	release, err := s.acquire(ctx, false)
	if err != nil {
		return MusicTags{}, err
	}
	defer release()
	if err := s.ready(); err != nil {
		return MusicTags{}, err
	}
	role, err := s.role(ctx)
	if err != nil {
		return MusicTags{}, err
	}
	if role == "Follower" {
		return MusicTags{}, os.ErrNotExist
	}
	if id != "" && !ownedObjectID.MatchString(id) {
		return MusicTags{}, ErrPath
	}
	if role == "Master" {
		row, relation, err := s.resolveGlobal(ctx, id, name)
		if err != nil {
			return MusicTags{}, err
		}
		if row.Kind != "audio" || !strings.HasSuffix(strings.ToLower(row.Path), ".mp3") {
			return MusicTags{}, ErrPath
		}
		if relation != nil {
			return s.cachedMusicTags(row.ID+":"+row.MemberID+":"+row.ObjectID+":"+row.ETag+":"+strconv.FormatInt(row.Bytes, 10), func() (MusicTags, error) {
				tags, err := s.remoteMusicTags(ctx, row)
				if err != nil {
					return MusicTags{}, err
				}
				latest, _, err := s.resolveGlobal(ctx, row.ID, row.Path)
				if err != nil {
					return MusicTags{}, err
				}
				if latest.ObjectID != row.ObjectID || latest.MemberID != row.MemberID || latest.Bytes != row.Bytes || latest.ETag != row.ETag {
					return MusicTags{}, ErrPath
				}
				return tags, nil
			})
		}
		name = row.Path
	}
	if !strings.HasSuffix(strings.ToLower(name), ".mp3") {
		return MusicTags{}, ErrPath
	}
	if role != "Master" && id != "" {
		object, err := s.repository.ObjectByID(ctx, id)
		if err != nil {
			return MusicTags{}, err
		}
		if object == nil || object.Path != name {
			return MusicTags{}, ErrPath
		}
	}
	object, err := s.ValidateTrack(name)
	if err != nil || object.Kind != "audio" {
		return MusicTags{}, ErrPath
	}
	file, err := s.root.Open(name)
	if err != nil {
		return MusicTags{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return MusicTags{}, err
	}
	key := name + ":" + strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
	return s.cachedMusicTags(key, func() (MusicTags, error) { return readMusicTags(file), nil })
}
func (s *Service) DecorateMusicTracks(ctx context.Context, tracks []Track) {
	for i := range tracks {
		plainMP3 := tracks[i].Type == "audio" && strings.HasSuffix(strings.ToLower(tracks[i].MediaPath), ".mp3")
		tracks[i].NativeMetadata = plainMP3
	}
}

func (s *Service) remoteMusicTags(ctx context.Context, row store.GlobalMedia) (MusicTags, error) {
	if s.control == nil {
		return MusicTags{}, ErrUnavailable
	}
	if row.Bytes < 10 {
		return MusicTags{}, nil
	}
	header, err := s.control.ReadGlobalMediaRange(ctx, row, 0, 9)
	if err != nil {
		return MusicTags{}, err
	}
	tags := MusicTags{}
	length := syncSafe(header[6:10])
	if string(header[:3]) == "ID3" && header[3] >= 2 && header[3] <= 4 && length > 0 && length <= maxMusicTagBytes && int64(length) <= row.Bytes-10 {
		body, err := s.control.ReadGlobalMediaRange(ctx, row, 10, int64(length)+9)
		if err != nil {
			return MusicTags{}, err
		}
		tags = readMusicTags(io.MultiReader(bytes.NewReader(header), bytes.NewReader(body)))
	}
	return tags, nil
}
