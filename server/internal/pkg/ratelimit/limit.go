package ratelimit

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// Allow 固定窗口限流：window 内最多 limit 次
func Allow(ctx context.Context, rdb *redis.Client, key string, limit int64, window time.Duration) (bool, error) {
	n, err := rdb.Incr(ctx, key).Result()
	if err != nil {
		return true, err // Redis 故障时放行，避免限流阻塞业务
	}
	if n == 1 {
		_ = rdb.Expire(ctx, key, window).Err()
	}
	return n <= limit, nil
}
