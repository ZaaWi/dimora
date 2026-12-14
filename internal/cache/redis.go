package cache

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

const prefix = "home-keep:"

type Redis struct {
	client *redis.Client
}

// NewRedis defers connecting until a cache lookup, so boot is independent of Redis.
func NewRedis(addr, user, password string) *Redis {
	if addr == "" {
		return nil
	}
	return &Redis{client: redis.NewClient(&redis.Options{
		Addr:                  addr,
		Username:              user,
		Password:              password,
		Protocol:              2,
		DisableIdentity:       true,
		MaxRetries:            -1,
		DialTimeout:           150 * time.Millisecond,
		DialerRetries:         1,
		ReadTimeout:           150 * time.Millisecond,
		WriteTimeout:          150 * time.Millisecond,
		ContextTimeoutEnabled: true,
		PoolSize:              4,
		PoolTimeout:           150 * time.Millisecond,
	})}
}

func (r *Redis) Get(ctx context.Context, key string) ([]byte, bool) {
	if r == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	value, err := r.client.Get(ctx, prefix+key).Bytes()
	return value, err == nil
}

func (r *Redis) Set(ctx context.Context, key string, data []byte, ttl time.Duration) {
	if r == nil || ttl <= 0 || ttl > time.Minute || len(data) > 64<<10 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_ = r.client.Set(ctx, prefix+key, data, ttl).Err()
}

func (r *Redis) Close() {
	if r != nil {
		_ = r.client.Close()
	}
}

func (r *Redis) Healthy(ctx context.Context) bool {
	return r != nil && r.client.Ping(ctx).Err() == nil
}
