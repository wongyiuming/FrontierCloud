package httpapi

import (
	"strings"
	"testing"
)

func TestMediaDeliveryNeverReusesBrowserAuthorization(t *testing.T) {
	for _, accel := range []bool{false, true} {
		router, _, _, _ := publicFixture(t, accel)
		for _, method := range []string{"GET", "HEAD"} {
			w := request(router, method, "/api/v1/media/stream?file_path=music/artist/song.mp3", "")
			if (w.Header().Get("X-Media-Read-Ahead") == "300") != (method == "GET") {
				t.Fatal("wrong read-ahead budget", method, w.Header())
			}
			if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatal(method, w.Code, w.Header())
			}
		}
	}
}
