package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const seekAccept = "application/vnd.frontiercloud.mp3-seek+json;ms=90000"

func TestMP3SeekOnExistingPlaybackResource(t *testing.T) {
	// 120 seconds of 128 kb/s, 48 kHz MPEG-1 Layer III frames without a TOC.
	frame := make([]byte, 384)
	copy(frame, []byte{0xff, 0xfb, 0x94, 0x00})
	data := bytes.Repeat(frame, 5000)
	const url = "/api/v1/media/stream?file_path=music/artist/song.mp3"
	for _, accel := range []bool{false, true} {
		router, _, dir, _ := publicFixture(t, accel)
		if err := os.WriteFile(filepath.Join(dir, "media/music/artist/song.mp3"), data, 0600); err != nil {
			t.Fatal(err)
		}
		read := func(method, accept, region string, viewer bool) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, url, nil)
			if viewer {
				withViewer(r)
			}
			r.Header.Set("Accept", accept)
			if region != "" {
				r.Header.Set("Range", region)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			return w
		}
		if w := read("GET", seekAccept, "", false); w.Code != http.StatusUnauthorized {
			t.Fatal("anonymous seek", w.Code)
		}
		w := read("GET", seekAccept, "", true)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != mp3SeekType ||
			!strings.Contains(w.Header().Get("Cache-Control"), "no-store") ||
			w.Header().Get("X-Media-Read-Ahead") != "" || w.Header().Get("X-Accel-Redirect") != "" {
			t.Fatal("seek negotiation", accel, w.Code, w.Header())
		}
		var point struct{ Offset, Samples, Rate, Bytes int }
		if err := json.Unmarshal(w.Body.Bytes(), &point); err != nil || point.Rate != 48000 ||
			point.Bytes != len(data) || point.Offset%len(frame) != 0 || point.Offset/len(frame)*1152 != point.Samples ||
			point.Samples < 85*point.Rate || point.Samples >= 90*point.Rate {
			t.Fatal("wrong MP3 seek point", point, err)
		}
		if w := read("HEAD", seekAccept, "", true); w.Code != http.StatusOK || w.Header().Get("Content-Type") == mp3SeekType || w.Body.Len() != 0 {
			t.Fatal("seek negotiation intercepted HEAD", w.Code)
		}
		region := "bytes=" + strconv.Itoa(point.Offset) + "-" + strconv.Itoa(point.Offset+len(frame)-1)
		if w := read("GET", "audio/mpeg", region, false); w.Code != http.StatusUnauthorized {
			t.Fatal("seek point granted a later read", w.Code)
		}
		if !accel {
			for _, accept := range []string{"audio/mpeg", seekAccept} {
				w = read("GET", accept, region, true)
				if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), frame) {
					t.Fatal("incorrect frame range", accept, w.Code)
				}
			}
		}
	}
}
