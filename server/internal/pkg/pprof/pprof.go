// Package pprof 提供性能剖析端点的可控接入。
//
// 设计取舍：pprof **不挂在业务 HTTP 端口**，而是单独监听一个本地端口。
// 原因有两点：
//  1. 安全：/debug/pprof 会泄露内存内容、goroutine 栈与源码路径，
//     业务端口通常对外暴露，把剖析端点挂上去等于开后门；
//  2. 可用性：业务端口过载（正是需要剖析的时刻）时，独立端口仍能响应，
//     不会因为业务 goroutine 饥饿而拿不到 profile。
//
// 默认关闭（enabled=false），压测时通过配置或环境变量按需开启，
// 保证生产形态与压测形态使用同一份代码、只差一个开关。
package pprof

import (
	"context"
	"errors"
	"net/http"
	// 导入即注册 /debug/pprof/* 到 DefaultServeMux；此处不用 DefaultServeMux，
	// 而是显式挂载到私有 mux，避免其它库往全局 mux 里塞路由造成意外暴露。
	httppprof "net/http/pprof"
	"runtime"
	"time"

	"go.uber.org/zap"
)

// Server 独立的剖析 HTTP 服务
type Server struct {
	srv *http.Server
	lg  *zap.Logger
}

// Options pprof 运行参数
type Options struct {
	Enabled bool
	Addr    string
	// MutexRate / BlockRate 为 0 时不开启对应采样。
	// 这两项本身有性能开销，仅在需要定位锁竞争与阻塞时打开。
	MutexRate int
	BlockRate int
}

// Start 按配置启动剖析服务；未启用时返回 nil。
func Start(opt Options, lg *zap.Logger) *Server {
	if !opt.Enabled {
		return nil
	}
	if opt.Addr == "" {
		opt.Addr = "127.0.0.1:6060"
	}

	// 锁竞争与阻塞采样默认关闭：开启后运行时需为每次阻塞记录栈，
	// 会影响被测对象本身的性能，属于「测量改变结果」，只在定位这类问题时开。
	if opt.MutexRate > 0 {
		runtime.SetMutexProfileFraction(opt.MutexRate)
	}
	if opt.BlockRate > 0 {
		runtime.SetBlockProfileRate(opt.BlockRate)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", httppprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", httppprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", httppprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", httppprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", httppprof.Trace)

	s := &Server{
		srv: &http.Server{
			Addr:              opt.Addr,
			Handler:           mux,
			ReadHeaderTimeout: 10 * time.Second,
			// profile/trace 采集本身长达 30s+，写超时必须放宽，否则采集会被截断
			WriteTimeout: 5 * time.Minute,
		},
		lg: lg,
	}

	go func() {
		lg.Info("pprof listening", zap.String("addr", opt.Addr),
			zap.Int("mutexRate", opt.MutexRate), zap.Int("blockRate", opt.BlockRate))
		if err := s.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// 剖析服务失败不影响业务，仅告警
			lg.Warn("pprof server error", zap.Error(err))
		}
	}()
	return s
}

// Close 优雅关闭剖析服务
func (s *Server) Close() {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.srv.Shutdown(ctx); err != nil {
		s.lg.Warn("pprof shutdown error", zap.Error(err))
	}
}
