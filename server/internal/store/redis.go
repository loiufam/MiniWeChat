package store

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"miniwechat/server/internal/config"
	"miniwechat/server/internal/pkg/logger"
)

func MustInitRedis(cfg config.RedisConfig) *redis.Client {
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		logger.L().Fatal("ping redis", zap.Error(err))
	}

	logger.L().Info("redis connected", zap.String("addr", cfg.Addr))
	return rdb
}
