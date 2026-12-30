package karaoke

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"image/png"
	"os"

	"sync"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestCaptchaHasDistinctRenderedDigitsAndNoAnswerText(t *testing.T) {
	const answer = "239640"
	pngA, mime, err := challengeMedia("one", answer, false)
	if err != nil || mime != "image/png" || bytes.Contains(pngA, []byte(answer)) {
		t.Fatal("unexpected challenge response", err)
	}
	img, err := png.Decode(bytes.NewReader(pngA))
	if err != nil || img.Bounds().Dx() < 200 || img.Bounds().Dy() < 60 {
		t.Fatal("invalid human challenge", err)
	}
	pngB, _, err := challengeMedia("two", answer, false)
	if err != nil || bytes.Equal(pngA, pngB) {
		t.Fatal("fixed glyph rendering", err)
	}
	audio, mime, err := challengeMedia("one", answer, true)
	if err != nil || mime != "audio/wav" || !bytes.HasPrefix(audio, []byte("RIFF")) || len(audio) > 256<<10 {
		t.Fatal("audio challenge", len(audio), err)
	}
	for _, bad := range []string{"", "123", "aaaaaa", "0123456"} {
		if _, _, err := challengeMedia("x", bad, false); err == nil {
			t.Fatal("invalid challenge", bad)
		}
	}
}

func TestPasswordAdmissionDoesNotQueueOrIgnoreCancellation(t *testing.T) {
	passwordSlots <- struct{}{}
	_, err := passwordKey(context.Background(), "ignored", make([]byte, 16))
	<-passwordSlots
	var denied *Error
	if !errors.As(err, &denied) || denied.Status != 429 || denied.RetryAfter != 1 {
		t.Fatal("unbounded password queue", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := passwordKey(ctx, "ignored", make([]byte, 16)); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled request admitted", err)
	}
}

func TestRedisAdmissionAtomicHardLimitsAndBoundedKeys(t *testing.T) {
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("disposable Redis not configured")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { client.Close() })
	ctx := context.Background()
	// Parallel packages can exercise real accounts against this same Redis.
	// Count and clear only this fixture's keys, never another login budget.
	cache := NewRedisCache(client)
	cache.ratePrefix = "karaoke:test:" + rand.Text() + ":"
	keysForRun := func() []string {
		t.Helper()
		keys, err := client.Keys(ctx, cache.ratePrefix+"*").Result()
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	reset := func() {
		keys := keysForRun()
		if len(keys) > 0 {
			if err = client.Del(ctx, keys...).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(reset)
	for i := 0; i < 20; i++ {
		ok, err := cache.ReserveRequest(ctx, "captcha", "192.0.2.1", "")
		if err != nil || !ok {
			t.Fatal(i, ok, err)
		}
	}
	if ok, err := cache.ReserveRequest(ctx, "captcha", "192.0.2.1", ""); err != nil || ok {
		t.Fatal("IP bypass", ok, err)
	}
	if ok, err := cache.ReserveRequest(ctx, "captcha", "192.0.2.2", ""); err != nil || !ok {
		t.Fatal("other client denied", ok, err)
	}
	reset()
	for i := 0; i < 10; i++ {
		ok, err := cache.ReserveRequest(ctx, "login", string(rune('a'+i)), "same-account")
		if err != nil || !ok {
			t.Fatal(i, ok, err)
		}
	}
	if ok, err := cache.ReserveRequest(ctx, "login", "new-ip", "same-account"); err != nil || ok {
		t.Fatal("account bypass by IP rotation", ok, err)
	}
	reset()
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 100; i++ {
		wg.Go(func() {
			value := string(rune(1000 + i))
			ok, err := cache.ReserveRequest(ctx, "login", value, value)
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if allowed != 60 {
		t.Fatal("global admission overshoot", allowed)
	}
	before := len(keysForRun())
	for i := 0; i < 50; i++ {
		ok, err := cache.ReserveRequest(ctx, "login", string(rune(2000+i)), string(rune(2000+i)))
		if err != nil || ok {
			t.Fatal("global limit bypass", ok, err)
		}
	}
	if after := len(keysForRun()); before != after {
		t.Fatal("rejected request created cache keys", before, after, err)
	}
	ttl, err := client.TTL(ctx, cache.ratePrefix+"credentials:global").Result()
	if err != nil || ttl.Seconds() <= 0 || ttl.Seconds() > 60 {
		t.Fatal("unbounded limiter TTL", ttl, err)
	}
	if _, err := cache.ReserveRequest(ctx, "unknown", "ip", "user"); err == nil {
		t.Fatal("unknown budget allowed")
	}
}
