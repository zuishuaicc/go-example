// Package server 封装 HTTP Server 的生命周期：启动、信号监听、优雅退出。
//
// 为什么需要优雅退出：
//   - 直接 kill 会截断正在处理的请求，客户端收到连接重置；
//   - K8s 滚动发布时，旧 Pod 需要先把在途请求处理完再退出，
//     否则发布瞬间会出现 5xx / 连接失败。
//
// 超时参数（New 中设置）用于防御慢连接攻击（如 Slowloris）：
// 未设超时的服务器会被大量"只发半个请求"的连接耗尽文件句柄。
package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"go-example/internal/config"
	"go-example/internal/logger"
)

// Server HTTP 服务封装：持有配置与标准库 http.Server 实例。
type Server struct {
	cfg  *config.HTTPConfig // 优雅退出超时等运行参数
	http *http.Server       // 标准库 HTTP 服务（gin 引擎作为其 Handler 传入）
}

// New 构造 Server，并显式设置各项超时。
//
// 参数：
//   - cfg：HTTP 配置（监听地址、超时、退出超时）；
//   - handler：http.Handler，通常为 router.New 返回的 gin 引擎。
//
// 超时含义：
//   - ReadHeaderTimeout：读完请求头的上限，抵御慢速头部攻击；
//   - WriteTimeout：写完响应的上限，防止慢速下游拖住连接；
//   - IdleTimeout：keep-alive 空闲连接的回收上限，节省句柄。
func New(cfg config.HTTPConfig, handler http.Handler) *Server {
	return &Server{
		cfg: &cfg, // 取地址存储，保证 cfg 在 Server 生命周期内可用
		http: &http.Server{
			Addr:              cfg.Addr,              // 监听地址，如 ":8080"
			Handler:           handler,               // gin 引擎
			ReadHeaderTimeout: cfg.ReadHeaderTimeout, // 读请求头超时
			WriteTimeout:      cfg.WriteTimeout,      // 写响应超时
			IdleTimeout:       cfg.IdleTimeout,       // 空闲连接超时
		},
	}
}

// Run 启动服务并阻塞当前 goroutine，直到发生以下两种情况之一：
//
//  1. 监听失败（端口占用等）：立即返回错误，由 main 记日志并退出；
//  2. 收到 SIGINT（Ctrl+C）/ SIGTERM（K8s 停止 Pod）：
//     执行带超时的优雅退出，等待在途请求处理完成。
//
// 返回 nil 表示正常退出；非 nil 表示启动失败或退出异常。
func (s *Server) Run(ctx context.Context) error {
	// 把信号转为 context 取消：SIGINT/SIGTERM 触发 ctx.Done()
	// stop 用于释放信号监听，防止信号处理泄漏
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// errCh 缓冲为 1：监听协程即使先失败也不会阻塞
	errCh := make(chan error, 1)
	go func() {
		logger.S().Infow("http server listening", "addr", s.http.Addr)
		// ListenAndServe 正常退出时返回 ErrServerClosed，属于预期行为不入 errCh
		if err := s.http.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	// 二选一：监听出错 vs 收到退出信号
	select {
	case err := <-errCh:
		return fmt.Errorf("http listen failed: %w", err)
	case <-ctx.Done():
		// 收到信号：记录退出原因与排空超时，开始优雅退出
		logger.S().Infow("shutdown signal received, gracefully draining connections",
			"timeout", s.cfg.ShutdownTimeout.String(),
		)
	}

	// 优雅退出：停止接受新连接，等待已建立的在途请求处理完，
	// 最长等待 ShutdownTimeout；超时后由调用方强制关闭
	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
	defer cancel()

	if err := s.http.Shutdown(shutdownCtx); err != nil {
		_ = s.http.Close() // 排空超时仍未完成：强制关闭剩余连接，避免进程悬挂
		return fmt.Errorf("graceful shutdown failed: %w", err)
	}

	// 略等监听协程退出，确保端口、goroutine 等资源彻底释放
	select {
	case err := <-errCh:
		return err // 监听协程在退出过程中报出的真实错误
	case <-time.After(100 * time.Millisecond):
		// 超时说明协程已随 ErrServerClosed 结束（该分支不会写 errCh），正常继续
	}

	logger.S().Info("http server stopped gracefully")
	return nil
}
