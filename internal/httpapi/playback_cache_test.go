package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestPlaybackCacheBoundedByGrant(t *testing.T) {
	for _, tc := range []struct {
		public  bool
		expires int64
		want    string
	}{
		{true, 150, "private, max-age=49, must-revalidate"},
		{true, 700, "private, max-age=300, must-revalidate"},
		{true, 100, "no-store"},
		{true, 101, "no-store"},
		{false, 350, "no-store"},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		noStore(c)
		playbackCache(c, tc.public, tc.expires, time.Unix(100, 500000000))
		if !strings.HasPrefix(w.Header().Get("Cache-Control"), tc.want) {
			t.Fatal(tc, w.Header())
		}
	}
}
