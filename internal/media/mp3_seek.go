package media

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path"
	"strings"
	"sync"
)

// MP3Anchor pairs a physical frame boundary with its exact source clock.
// Samples excludes a leading Xing/Info packet. The player applies Delay once.
type MP3Anchor struct {
	Offset     int64 `json:"offset"`
	Samples    int64 `json:"samples"`
	Rate       int64 `json:"rate"`
	Delay      int64 `json:"delay"`
	Bytes      int64 `json:"bytes"`
	DurationMS int64 `json:"duration_ms"`
}

type mp3Index struct {
	rate, samples, frames, stride int64
	delay, declaredFrames         int64
	offsets                       []int64
}

func (idx *mp3Index) anchor(ms, size int64) *MP3Anchor {
	if idx == nil || ms < 1000 {
		return nil
	}
	frames := idx.frames
	if idx.declaredFrames > 0 {
		frames = min(frames, idx.declaredFrames)
	}
	if ms > ((frames*idx.samples-idx.delay)*1000-1)/idx.rate {
		return nil
	}
	// Leave at least a second for decoder pre-roll and the bit reservoir.
	step := idx.stride * idx.samples
	point := (ms - 1000) * idx.rate / 1000 / step
	if point == 0 || point >= int64(len(idx.offsets)) {
		return nil
	}
	return &MP3Anchor{Offset: idx.offsets[point], Samples: point * step, Rate: idx.rate,
		Delay: idx.delay, Bytes: size, DurationMS: idx.declaredFrames * idx.samples * 1000 / idx.rate}
}

func (idx *mp3Index) timing(frame []byte) (metadataOnly bool) {
	// Match the player's Xing, Info and VBRI timebase and LAME/Lavc delay.
	side := 32
	if frame[3]>>6 == 3 {
		side = 17
	}
	if idx.samples == 576 {
		side = (side + 1) / 2
	}
	pos := 4 + side
	if frame[1]&1 == 0 {
		pos += 2
	}
	if pos+8 <= len(frame) && (string(frame[pos:pos+4]) == "Xing" || string(frame[pos:pos+4]) == "Info") {
		flags := binary.BigEndian.Uint32(frame[pos+4:])
		pos += 8
		if flags&1 != 0 && pos+4 <= len(frame) {
			idx.declaredFrames = int64(binary.BigEndian.Uint32(frame[pos:]))
		}
		for bit, size := range [...]int{4, 4, 100, 4} {
			if flags&(1<<bit) != 0 {
				pos += size
			}
		}
		if flags <= 15 && pos+24 <= len(frame) && (string(frame[pos:pos+4]) == "LAME" || string(frame[pos:pos+4]) == "Lavc") {
			delay := binary.BigEndian.Uint16(frame[pos+21:]) >> 4
			if delay != 4095 {
				idx.delay = int64(delay)
			}
		}
		return true
	}
	if len(frame) >= 54 && string(frame[36:40]) == "VBRI" {
		idx.declaredFrames = int64(binary.BigEndian.Uint32(frame[50:]))
	}
	return false
}

func (idx *mp3Index) record(frame []byte, offset, rate, samples int64) bool {
	if idx.rate == 0 {
		idx.rate, idx.samples, idx.stride = rate, samples, rate/samples
		if idx.timing(frame) {
			// A Xing/Info packet occupies file bytes but no decoded time.
			return true
		}
	} else if rate != idx.rate || samples != idx.samples {
		return false
	}
	if idx.frames%idx.stride == 0 {
		// Keep one offset per second. For unusually long streams,
		// thin the table in place while retaining exact frame counts.
		if len(idx.offsets) == 1<<16 {
			for i := range len(idx.offsets) / 2 {
				idx.offsets[i] = idx.offsets[2*i]
			}
			idx.offsets = idx.offsets[:len(idx.offsets)/2]
			idx.stride *= 2
		}
		idx.offsets = append(idx.offsets, offset)
	}
	idx.frames++
	return true
}

// The upload writer and the lazy local reader share one incremental parser.
// An unsupported packet ends the trusted prefix without failing the upload.
type mp3Scanner struct {
	idx          mp3Index
	offset, skip int64
	pending      []byte
	stopped      bool
}

func (b *mp3Scanner) Write(p []byte) (int, error) {
	n := len(p)
	if b.stopped {
		return n, nil
	}
	if b.skip > 0 {
		size := min(b.skip, int64(n))
		p = p[size:]
		b.skip -= size
	}
	if len(b.pending) != 0 {
		p = append(b.pending, p...)
		b.pending = p[:0]
	}
	for len(p) >= 10 {
		if b.idx.rate == 0 && string(p[:3]) == "ID3" {
			size := syncSafe(p[6:10])
			if size < 0 {
				b.stopped = true
				return n, nil
			}
			size += 10
			if p[5]&0x10 != 0 {
				size += 10
			}
			b.offset += int64(size)
			if size > len(p) {
				b.skip = int64(size - len(p))
				return n, nil
			}
			p = p[size:]
			continue
		}
		version, code, freq := p[1]>>3&3, p[2]>>4, p[2]>>2&3
		if p[0] != 0xff || p[1]&0xe6 != 0xe2 || version == 1 || freq == 3 || code == 0 || code == 15 {
			b.stopped = true
			return n, nil
		}
		rate := [...]int64{44100, 48000, 32000}[freq]
		samples := int64(1152)
		kbps := [...]int64{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[code]
		if version != 3 {
			rate /= 2
			if version == 0 {
				rate /= 2
			}
			samples = 576
			kbps = [...]int64{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}[code]
		}
		size := samples*kbps*125/rate + int64(p[2]>>1&1)
		if size > int64(len(p)) {
			break
		}
		if !b.idx.record(p[:size], b.offset, rate, samples) {
			b.stopped = true
			return n, nil
		}
		b.offset += size
		p = p[size:]
	}
	b.pending = append(b.pending[:0], p...)
	return n, nil
}

func (b *mp3Scanner) result() *mp3Index {
	idx := b.idx
	if len(idx.offsets) < 2 {
		return nil
	}
	return &idx
}

type mp3Entry struct {
	info  os.FileInfo
	index *mp3Index
}

type mp3Cache struct {
	mu      sync.Mutex
	entries []mp3Entry
	bytes   int
	once    sync.Once
	scan    chan struct{}
}

func sameMP3(a, b os.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func (c *mp3Cache) find(info os.FileInfo) *mp3Index {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, item := range c.entries {
		if sameMP3(info, item.info) {
			return item.index
		}
	}
	return nil
}

func (c *mp3Cache) remember(info os.FileInfo, idx *mp3Index) {
	if info == nil || idx == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	size := cap(idx.offsets) * 8
	for len(c.entries) >= 256 || c.bytes+size > 4<<20 {
		c.bytes -= cap(c.entries[0].index.offsets) * 8
		c.entries[0] = mp3Entry{}
		c.entries = c.entries[1:]
	}
	c.entries = append(c.entries, mp3Entry{info, idx})
	c.bytes += size
}

// MP3Seek uses the already admitted file descriptor, never a client path.
// Existing or evicted tracks need one sequential owner-local scan. Serialize
// only cache misses, leaving ordinary media reads and cache hits independent.
func (s *Service) MP3Seek(ctx context.Context, stream *Stream, ms int64) (*MP3Anchor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !strings.EqualFold(path.Ext(stream.Path), ".mp3") {
		return nil, nil
	}
	info := stream.Info
	c := &s.mp3
	if index := c.find(info); index != nil {
		return index.anchor(ms, info.Size()), nil
	}
	c.once.Do(func() { c.scan = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case c.scan <- struct{}{}:
		defer func() { <-c.scan }()
	}
	if index := c.find(info); index != nil {
		return index.anchor(ms, info.Size()), nil
	}
	var scanner mp3Scanner
	reader := io.NewSectionReader(stream.File, 0, info.Size())
	buf := make([]byte, 64*1024)
	for !scanner.stopped && reader.Size() > scanner.offset {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := reader.Read(buf)
		if err != nil && err != io.EOF {
			return nil, err
		}
		scanner.Write(buf[:n])
		if err == io.EOF {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	after, err := stream.File.Stat()
	if err != nil || !sameMP3(info, after) {
		return nil, err
	}
	index := scanner.result()
	c.remember(info, index)
	return index.anchor(ms, info.Size()), nil
}
