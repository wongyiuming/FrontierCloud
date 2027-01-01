package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/wongyiuming/frontiercloud/internal/store"
)

func seekTestStream(t *testing.T, data []byte) *Stream {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "seek-*.mp3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return &Stream{Path: "music/album/song.mp3", File: f, Info: info}
}

func TestMP3SeekExistingVBR(t *testing.T) {
	// A large ID3v2.4 tag and footer split the first frame header across reads.
	data := make([]byte, (2<<20)+65534)
	copy(data, "ID3\x04\x00\x10\x01\x03\x7f\x6a")
	copy(data[len(data)-10:], "3DI\x04\x00\x10\x01\x03\x7f\x6a")
	var offsets []int64
	for i := range 1226 {
		offsets = append(offsets, int64(len(data)))
		// A large bitrate change makes proportional file offsets incorrect.
		size, code := 417, byte(0x90) // 128 kb/s at 44.1 kHz
		if i >= 613 {
			size, code = 261, 0x60 // 80 kb/s
		}
		frame := make([]byte, size+i%2)
		copy(frame, []byte{0xff, 0xfb, code | byte(i%2)<<1, 0})
		if i == 0 {
			copy(frame[36:], "Xing")
			binary.BigEndian.PutUint32(frame[40:], 15)
			binary.BigEndian.PutUint32(frame[44:], 1225)
			copy(frame[156:], "LAME3.100")
			frame[177] = 0x24 // 576 samples of encoder delay
		}
		data = append(data, frame...)
	}
	stream := seekTestStream(t, data)
	s := new(Service)
	for _, ms := range []int64{30120, 8540, 22999} {
		a, err := s.MP3Seek(t.Context(), stream, ms)
		if err != nil || a == nil || a.Rate != 44100 || a.Delay != 576 || a.DurationMS != 32000 || a.Bytes != int64(len(data)) {
			t.Fatalf("seek %d ms: %+v, %v", ms, a, err)
		}
		if lead := ms - a.Samples*1000/a.Rate; lead < 950 || lead > 3100 {
			t.Fatalf("seek %d ms has %d ms of pre-roll", ms, lead)
		}
		if a.Samples%1152 != 0 || offsets[1+a.Samples/1152] != a.Offset {
			t.Fatalf("incorrect frame boundary: %+v", a)
		}
	}
	if pos, err := stream.File.Seek(0, io.SeekCurrent); err != nil || pos != stream.Info.Size() {
		t.Fatal("indexing moved the stream cursor", pos, err)
	}
}

func TestMP3SeekClockOriginAndBounds(t *testing.T) {
	for _, tag := range []string{"Info", "Xing", "VBRI", ""} {
		data := seekTestCBR(0xfb, 0x94, 384, 1000)
		copy(data[36:], tag)
		extra, duration := int64(0), int64(0)
		switch tag {
		case "Xing", "Info":
			binary.BigEndian.PutUint32(data[40:], 1)
			binary.BigEndian.PutUint32(data[44:], 900)
			extra, duration = 1, 21600
		case "VBRI":
			binary.BigEndian.PutUint32(data[50:], 900)
			duration = 21600
		}
		s, stream := new(Service), seekTestStream(t, data)
		a, err := s.MP3Seek(t.Context(), stream, 15000)
		if err != nil || a == nil || a.Offset != (a.Samples/1152+extra)*384 || a.DurationMS != duration {
			t.Fatalf("origin for %q: %+v, %v", tag, a, err)
		}
		end := duration
		if end == 0 {
			end = 24000
		}
		for _, ms := range []int64{0, end, end + 1, 1<<63 - 1} {
			if a, err := s.MP3Seek(t.Context(), stream, ms); err != nil || a != nil {
				t.Fatalf("unreachable position %d for %q: %+v, %v", ms, tag, a, err)
			}
		}
	}
}

func seekTestCBR(header, bitrate byte, size, count int) []byte {
	frame := make([]byte, size)
	copy(frame, []byte{0xff, header, bitrate, 0})
	return bytes.Repeat(frame, count)
}

func TestMP3SeekCBRVersions(t *testing.T) {
	for _, tc := range []struct {
		header, bitrate     byte
		size, rate, samples int64
	}{
		{0xfb, 0x94, 384, 48000, 1152},
		{0xf3, 0x80, 208, 22050, 576},
		{0xe3, 0x80, 417, 11025, 576},
	} {
		stream := seekTestStream(t, seekTestCBR(tc.header, tc.bitrate, int(tc.size), 1000))
		a, err := new(Service).MP3Seek(t.Context(), stream, 15678)
		if err != nil || a == nil || a.Rate != tc.rate || a.Delay != 0 || a.DurationMS != 0 ||
			a.Offset <= 0 || a.Offset%tc.size != 0 || a.Samples != a.Offset/tc.size*tc.samples {
			t.Fatalf("CBR %d Hz: %+v, %v", tc.rate, a, err)
		}
	}
}

func TestMP3SeekConcurrentAndReplaced(t *testing.T) {
	s := new(Service)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	old := seekTestStream(t, seekTestCBR(0xfb, 0x94, 384, 1000))
	if _, err := s.MP3Seek(ctx, old, 15000); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled scan", err)
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			a, err := s.MP3Seek(t.Context(), old, 15000)
			if err != nil || a == nil || a.Offset <= 0 || a.Offset*3 != a.Samples {
				t.Errorf("concurrent scan: %+v, %v", a, err)
			}
		})
	}
	group.Wait()

	// Reuse the visible path, size and timestamp while replacing the inode.
	next := seekTestStream(t, seekTestCBR(0xfb, 0x54, 192, 2000))
	stamp := old.Info.ModTime()
	if err := os.Chtimes(next.File.Name(), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	var err error
	next.Info, err = next.File.Stat()
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.MP3Seek(t.Context(), next, 15000)
	if err != nil || a == nil || a.Offset <= 0 || a.Offset*6 != a.Samples {
		t.Fatalf("replacement reused the old index: %+v, %v", a, err)
	}
}

func TestMP3SeekMalformed(t *testing.T) {
	for _, data := range [][]byte{[]byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f"), seekTestCBR(0xfb, 0xf4, 384, 1000)} {
		if a, err := new(Service).MP3Seek(t.Context(), seekTestStream(t, data), 15000); err != nil || a != nil {
			t.Fatalf("malformed stream: %+v, %v", a, err)
		}
	}
}

func TestMP3SeekPublished(t *testing.T) {
	ctx := t.Context()
	data := seekTestCBR(0xfb, 0x94, 384, 1000)
	size := int64(len(data))
	check := func(t *testing.T, svc *Service, id string) {
		t.Helper()
		stream, err := svc.OwnedStream(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.File.Close()
		if svc.mp3.find(stream.Info) == nil {
			t.Fatal("published upload did not retain the frame index")
		}
		warm, err := svc.MP3Seek(ctx, stream, 15000)
		if err != nil || warm == nil {
			t.Fatal(warm, err)
		}
		cold, err := new(Service).MP3Seek(ctx, stream, 15000)
		if err != nil || cold == nil || *warm != *cold {
			t.Fatal("rebuilding the index changed the seek", warm, cold, err)
		}
		if original, err := io.ReadAll(stream.File); err != nil || !bytes.Equal(original, data) {
			t.Fatal("indexing changed the stream", err)
		}
	}
	t.Run("master", func(t *testing.T) {
		_, _, svc := masterFixture(t)
		ticket, err := svc.ReserveMasterUpload(ctx, "song.mp3", "music/album", "", "primary", size, 255, store.AdminAudit{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.UploadMasterBytes(ctx, ticket.ID, bytes.NewReader(data), store.AdminAudit{}); err != nil {
			t.Fatal(err)
		}
		check(t, svc, ticket.MediaID)
	})
	t.Run("storage", func(t *testing.T) {
		_, _, svc, rel := ownedFixture(t)
		object := store.MediaObject{ID: strings.Repeat("1", 64), Path: "music/album/song.mp3", Kind: "audio"}
		if _, err := svc.OwnedUpload(ctx, rel, object, size, bytes.NewReader(data), store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
		check(t, svc, object.ID)
	})
}
