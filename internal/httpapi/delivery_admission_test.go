package httpapi

import (
	"context"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const testHolder = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type memoryGrants struct{ items sync.Map }

func (m *memoryGrants) Get(ctx context.Context, key string) *redis.StringCmd {
	b, ok := m.items.Load(key)
	if !ok {
		return redis.NewStringResult("", redis.Nil)
	}
	return redis.NewStringResult(string(b.([]byte)), nil)
}
func (m *memoryGrants) Set(ctx context.Context, key string, value any, ttl time.Duration) *redis.StatusCmd {
	m.items.Store(key, value)
	s := redis.NewStatusCmd(ctx)
	s.SetVal("OK")
	return s
}
