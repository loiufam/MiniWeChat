package main

import (
	"context"
	"errors"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"miniwechat/server/internal/config"
	"miniwechat/server/internal/gateway"
	"miniwechat/server/internal/model"
	"miniwechat/server/internal/pkg/logger"
	"miniwechat/server/internal/pkg/pprof"
	"miniwechat/server/internal/router"
	"miniwechat/server/internal/store"
)

func main() {
	cfg := config.MustLoad()
	logger.Init(cfg.Log.Level)
	defer logger.Sync()
	lg := logger.L()

	db := store.MustInitMySQL(cfg.MySQL)
	rdb := store.MustInitRedis(cfg.Redis)

	// 开发期自动建表（对齐 docs/02-数据库设计.md）
	if err := model.AutoMigrate(db); err != nil {
		lg.Fatal("auto migrate failed", zap.Error(err))
	}

	hub := gateway.NewHub(lg)
	go hub.Run()

	// 性能剖析端点（默认关闭，压测时开启，独立端口不与业务端口共用）
	profSrv := pprof.Start(pprof.Options{
		Enabled:   cfg.Pprof.Enabled,
		Addr:      cfg.Pprof.Addr,
		MutexRate: cfg.Pprof.MutexRate,
		BlockRate: cfg.Pprof.BlockRate,
	}, lg)

	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           router.New(lg, db, rdb, hub, cfg),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		lg.Info("miniwechat server listening", zap.String("addr", cfg.HTTP.Addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			lg.Fatal("http server error", zap.Error(err))
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		lg.Error("http shutdown error", zap.Error(err))
	}
	hub.Close()
	profSrv.Close()
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
	_ = rdb.Close()
	lg.Info("server stopped")
}
