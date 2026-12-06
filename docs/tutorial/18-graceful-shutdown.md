# 第 18 章：优雅退出与 HTTP 超时

> 本章目标：把 `engine.Run` 换成可控的 `http.Server`，收到 SIGINT/SIGTERM 后先排空在途请求，再关闭数据库。

---

## 18.1 先看痛点

现在按 `Ctrl+C`，进程立刻退出。如果此时有请求正在处理：

- 客户端收到连接重置；
- 数据库写入可能只完成一半；
- K8s 滚动发布时，旧 Pod 直接被杀，出现 5xx。

另外，`http.Server` 没设超时，容易被 Slowloris 攻击耗尽连接。

本章解决这两个问题。

---

## 18.2 本章你将得到

```bash
# 启动后按 Ctrl+C
^C
{"level":"INFO","msg":"shutdown signal received, gracefully draining connections","timeout":"10s"}
{"level":"INFO","msg":"http server stopped gracefully"}
```

在途请求会先处理完，再关闭数据库连接。

---

## 18.3 新建 `internal/server/server.go`

```go
// Package server 封装 HTTP Server 的生命周期。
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

type Server struct {
	cfg  *config.HTTPConfig
	http *http.Server
}

func New(cfg config.HTTPConfig, handler http.Handler) *Server {
	return &Server{
		cfg: &cfg,
		http: &http.Server{
			Addr:              cfg.Addr,
			Handler:           handler,
			ReadHeaderTimeout: cfg.ReadHeaderTimeout,
			WriteTimeout:      cfg.WriteTimeout,
			IdleTimeout:       cfg.IdleTimeout,
		},
	}
}

// Run 启动服务并阻塞，直到监听失败或收到退出信号。
func (s *Server) Run(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.S().Infow("http server listening", "addr", s.http.Addr)
		if err := s.http.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("http listen failed: %w", err)
	case <-ctx.Done():
		logger.S().Infow("shutdown signal received, gracefully draining connections",
			"timeout", s.cfg.ShutdownTimeout.String(),
		)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
	defer cancel()

	if err := s.http.Shutdown(shutdownCtx); err != nil {
		_ = s.http.Close()
		return fmt.Errorf("graceful shutdown failed: %w", err)
	}

	select {
	case err := <-errCh:
		return err
	case <-time.After(100 * time.Millisecond):
	}

	logger.S().Info("http server stopped gracefully")
	return nil
}
```

---

## 18.4 逐项解释

### `signal.NotifyContext`

```go
ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
```

把信号转成 context 取消：

- `SIGINT`：Ctrl+C；
- `SIGTERM`：K8s 停止 Pod、`docker stop`。

`stop()` 释放信号监听，防止泄漏。

### `errCh` 缓冲为 1

监听协程如果先失败，写入 `errCh` 不会阻塞。主协程可能已经走到 `select` 另一分支，缓冲保证协程能退出。

### `ErrServerClosed` 不是错误

`ListenAndServe` 在正常 `Shutdown` 后返回 `http.ErrServerClosed`。这是预期行为，不能当成错误。

### `Shutdown` 做了什么

1. 停止接受新连接；
2. 等待已建立连接上的请求处理完；
3. 最长等待 `ShutdownTimeout`；
4. 超时后返回错误，调用方强制 `Close`。

### 为什么最后等 100ms

给监听协程一点时间退出，确保端口、goroutine 等资源释放。不是必须，但更稳。

---

## 18.5 HTTP 超时

| 超时 | 防御什么 |
|------|----------|
| `ReadHeaderTimeout` | 慢速发送请求头（Slowloris） |
| `WriteTimeout` | 慢速读取响应，拖住连接 |
| `IdleTimeout` | keep-alive 空闲连接长期占用 |

这些值来自配置：

```yaml
http:
  read_header_timeout: 5s
  write_timeout: 10s
  idle_timeout: 60s
  shutdown_timeout: 10s
```

生产环境不要留零值。

---

## 18.6 改造 `main.go`

删掉 `engine.Run`，改成：

```go
import (
	"context"
	"fmt"

	"go-example/internal/server"
)

func run() error {
	// ... 配置、日志、数据库、装配 ...

	engine := router.New(cfg, healthHandler, userHandler)

	srv := server.New(cfg.HTTP, engine)

	logger.S().Infow("application starting",
		"app", cfg.App.Name,
		"env", cfg.App.Env,
		"version", "dev",
	)

	if err := srv.Run(context.Background()); err != nil {
		return fmt.Errorf("run server: %w", err)
	}
	logger.S().Info("application exited")
	return nil
}
```

注意顺序：

1. `database.Open`；
2. `database.Migrate`；
3. 装配；
4. `srv.Run` 阻塞；
5. `Run` 返回后，`defer database.Close` 才执行。

这样保证在途请求仍能使用数据库连接。

---

## 18.7 运行验证

### 验证 1：Ctrl+C

```bash
go run ./cmd/server
```

按 `Ctrl+C`，预期：

```text
INFO shutdown signal received, gracefully draining connections {"timeout": "10s"}
INFO http server stopped gracefully
INFO application exited
```

### 验证 2：在途请求

临时加一个慢接口：

```go
engine.GET("/slow", func(c *gin.Context) {
	time.Sleep(3 * time.Second)
	response.OK(c, gin.H{"slow": true})
})
```

请求它，然后在 3 秒内按 `Ctrl+C`：

```bash
curl -s localhost:8080/slow
```

预期 curl 仍能拿到完整响应，服务在请求结束后才退出。

验证完删掉 `/slow`。

### 验证 3：端口占用

另起一个进程占用 8080，再启动：

```bash
go run ./cmd/server
```

预期：

```text
application exited with error {"error":"http listen failed: listen tcp :8080: bind: address already in use"}
```

### 验证 4：超时配置

把 `http.write_timeout` 改成 `1ms`，请求慢接口，观察连接被断开。验证完改回。

---

## 18.8 常见坑

### 坑 1：先关数据库再停 HTTP

如果 `defer database.Close` 在 `srv.Run` 之前执行，在途请求会拿到已关闭的连接。顺序必须是：**先停 HTTP，再关数据库**。

### 坑 2：把 `ErrServerClosed` 当错误

正常退出会被误判为失败，日志出现无意义的 error。

### 坑 3：`Shutdown` 没有超时

如果某个请求永远不结束，进程会一直挂着。必须带 `context.WithTimeout`。

### 坑 4：容器里收不到 SIGTERM

Dockerfile 的 `ENTRYPOINT` 如果是 shell 形式，信号可能传不到应用。用 exec 形式（`["/app/server", ...]`），第 21 章会写。

### 坑 5：K8s 的 `terminationGracePeriodSeconds` 小于 `ShutdownTimeout`

K8s 会在宽限期结束后强制 kill。两者要协调，通常 `terminationGracePeriodSeconds` 略大于 `ShutdownTimeout`。

---

## 18.9 练习

1. 增加一个 `/slow` 接口，验证 10 秒超时后强制关闭。
2. 把 `ShutdownTimeout` 做成环境变量可配，验证 `HTTP_SHUTDOWN_TIMEOUT=2s`。
3. 思考：如果应用还有后台 goroutine（如消费者），优雅退出应该怎么处理？

---

## 18.10 本章验收

- [ ] Ctrl+C 后先排空请求再退出；
- [ ] 在途请求能拿到完整响应；
- [ ] 端口占用时返回明确错误；
- [ ] HTTP 超时已配置；
- [ ] 你能解释 `Shutdown` 与 `Close` 的区别。

下一章，我们给整条链路补上集成测试。
