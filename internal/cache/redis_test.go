package cache

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestRedisIsOptionalAndTreatsFailureAsMiss(t *testing.T) {
	ctx := context.Background()
	disabled := NewRedis("", "", "")
	if disabled != nil {
		t.Fatal("expected cache to be disabled with no address")
	}
	if _, hit := disabled.Get(ctx, "env:latest"); hit {
		t.Fatal("disabled Redis reported a cache hit")
	}
	disabled.Set(ctx, "env:latest", []byte("{}"), time.Second)
	disabled.Close()

	unreachable := &Redis{client: redis.NewClient(&redis.Options{
		Addr:          "redis.invalid:6379",
		MaxRetries:    -1,
		DialerRetries: 1,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("test Redis unavailable")
		},
	})}
	defer unreachable.Close()
	if _, hit := unreachable.Get(ctx, "env:latest"); hit {
		t.Fatal("unreachable Redis reported a cache hit")
	}
	unreachable.Set(ctx, "env:latest", []byte("{}"), time.Second)
}
