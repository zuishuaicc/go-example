# 第 17 章：中间件与洋葱模型

> 本章目标：补齐 CORS、访问日志、panic 恢复三个中间件，并理解它们的执行顺序为什么不能乱。

---

## 17.1 先看痛点

现在服务能处理业务，但还有三个生产问题：

- 前端跨域请求被浏览器拦截；
- 没有访问日志，不知道每个接口的耗时和状态码；
- 某个 handler panic，整个进程崩溃。

本章用三个中间件解决。

---

## 17.2 本章你将得到

- 跨域预检返回 204；
- 每条请求留下结构化访问日志（带 trace_id）；
- panic 被捕获，进程不崩，返回统一 500。

---

## 17.3 CORS：`internal/middleware/cors.go`

```go
package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// CORS 跨域预检与放行中间件。
func CORS(allowOrigins []string) gin.HandlerFunc {
	allowAll := len(allowOrigins) == 0 || contains(allowOrigins, "*")

	allowed := make(map[string]struct{}, len(allowOrigins))
	for _, o := range allowOrigins {
		allowed[strings.TrimSpace(o)] = struct{}{}
	}

	const (
		allowMethods  = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
		allowHeaders  = "Authorization, Content-Type, X-Request-Id, X-Trace-Id"
		exposeHeaders = "X-Request-Id"
		maxAge        = "86400"
	)

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			if allowAll {
				c.Header("Access-Control-Allow-Origin", "*")
			} else if _, ok := allowed[origin]; ok {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Vary", "Origin")
			}
			c.Header("Access-Control-Allow-Methods", allowMethods)
			c.Header("Access-Control-Allow-Headers", allowHeaders)
			c.Header("Access-Control-Expose-Headers", exposeHeaders)
			c.Header("Access-Control-Max-Age", maxAge)

			if c.GetHeader("Access-Control-Request-Private-Network") == "true" {
				c.Header("Access-Control-Allow-Private-Network", "true")
			}
		}

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func contains(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
```

### 关键点

- **预检短路**：`OPTIONS` 直接返回 204，不进入业务路由，避免被鉴权拦截或产生无谓日志。
- **白名单模式**：命中时回显具体 `Origin` 并加 `Vary: Origin`，让 CDN/代理按来源缓存。
- **`exposeHeaders`**：浏览器默认只暴露少数响应头，要让前端 JS 读到 `X-Request-Id`，必须显式暴露。

---

## 17.4 访问日志：`internal/middleware/accesslog.go`

```go
package middleware

import (
	"time"

	"github.com/gin-gonic/gin"

	"go-example/internal/logger"
)

var healthPaths = map[string]struct{}{
	"/healthz": {},
	"/readyz":  {},
}

// AccessLog 记录每条请求的结构化访问日志。
func AccessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, skip := healthPaths[c.Request.URL.Path]; skip {
			c.Next()
			return
		}

		start := time.Now()
		c.Next()

		logger.FromContext(c.Request.Context()).Infow("http access",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"query", c.Request.URL.RawQuery,
			"status", c.Writer.Status(),
			"latency_ms", time.Since(start).Milliseconds(),
			"client_ip", c.ClientIP(),
			"user_agent", c.Request.UserAgent(),
			"size", c.Writer.Size(),
		)
	}
}
```

### 为什么在 `c.Next()` 之后记录

`c.Next()` 会执行后续中间件和 handler。返回后再读 `c.Writer.Status()`，才能拿到最终状态码（包括 Recovery 写入的 500）。

### 为什么跳过探针

K8s/负载均衡每秒都探测 `/healthz`、`/readyz`。全量记日志会产生大量噪音和无谓 IO。

### 字段设计

| 字段 | 用途 |
|------|------|
| `status` + `latency_ms` | 错误率、慢请求告警 |
| `client_ip` + `user_agent` | 安全审计 |
| `trace_id` | 串联全链路日志 |
| `size` | 响应体大小，排查异常大响应 |

---

## 17.5 panic 恢复：`internal/middleware/recovery.go`

```go
package middleware

import (
	"fmt"
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"go-example/internal/errno"
	"go-example/internal/logger"
	"go-example/internal/response"
)

// Recovery panic 恢复中间件。
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				logger.FromContext(c.Request.Context()).Errorw("panic recovered",
					"error", fmt.Sprintf("%v", r),
					"stack", string(debug.Stack()),
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
				)

				if !c.Writer.Written() {
					response.Fail(c, errno.ErrInternal)
				} else {
					c.Abort()
				}
			}
		}()

		c.Next()
	}
}
```

### 三个职责

1. **进程保活**：panic 只影响当前请求；
2. **信息留存**：panic 值与完整堆栈写入 error 日志；
3. **响应兜底**：未写入响应时返回统一 500；已写入时只能中断，避免脏响应。

### `c.Writer.Written()` 的意义

如果 handler 已经把响应写到一半才 panic，不能再改状态码。此时 `Abort` 是唯一正确的选择。

---

## 17.6 注册顺序

`internal/router/router.go`：

```go
engine.Use(
	middleware.RequestID(),                     // 1. 最先：注入 trace_id
	middleware.CORS(cfg.HTTP.CORSAllowOrigins), // 2. 跨域放行
	middleware.AccessLog(),                     // 3. 访问日志
	middleware.Recovery(),                      // 4. panic 兜底
)
```

顺序不能乱，原因：

```mermaid
flowchart LR
    A[RequestID] --> B[CORS] --> C[AccessLog] --> D[Recovery] --> E[Handler]
    E --> D --> C --> B --> A
```

- **RequestID 最外层**：后续所有中间件和 handler 都能拿到 trace_id；
- **CORS 在 AccessLog 外层**：即使 panic，CORS 的后置逻辑仍会执行，浏览器能读到错误响应；
- **AccessLog 在 Recovery 外层**：panic 被 Recovery 捕获后，AccessLog 的 `c.Next()` 正常返回，仍能记录这条 500 请求；
- **Recovery 最内层**：紧贴业务路由，panic 一发生就拦截。

如果顺序反了，会出现：panic 请求没有访问日志、错误响应缺少 CORS 头、日志没有 trace_id 等问题。

---

## 17.7 运行验证

启动：

```bash
LOG_ENCODING=json go run ./cmd/server
```

### 验证 1：CORS 预检

```bash
curl -i -X OPTIONS localhost:8080/api/v1/users \
  -H 'Origin: http://example.com' \
  -H 'Access-Control-Request-Method: POST'
```

预期：

```text
HTTP/1.1 204 No Content
Access-Control-Allow-Origin: *
Access-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE, OPTIONS
Access-Control-Expose-Headers: X-Request-Id
```

### 验证 2：访问日志

```bash
curl -s -H 'X-Request-Id: access-demo-1' localhost:8080/api/v1/users/1 > /dev/null
```

服务端日志：

```json
{"level":"INFO","msg":"http access","trace_id":"access-demo-1","method":"GET","path":"/api/v1/users/1","status":200,"latency_ms":2,...}
```

### 验证 3：panic 恢复

临时加一个路由：

```go
engine.GET("/panic", func(c *gin.Context) {
	panic("boom")
})
```

请求：

```bash
curl -i localhost:8080/panic
```

预期：

- HTTP 500；
- 响应体 `{"code":50000,"message":"internal server error",...}`；
- 服务端日志有 `panic recovered` 与堆栈；
- 进程仍然存活，再请求 `/healthz` 正常。

验证完删掉 `/panic`。

### 验证 4：探针不记访问日志

连续请求 `/healthz`，服务端日志不应出现 `http access`。

---

## 17.8 常见坑

### 坑 1：用 `gin.Default()`

会额外注册 Gin 自带的 Logger/Recovery，与自定义中间件重复，日志会打两遍。

### 坑 2：Recovery 放在最外层

panic 被捕获后，内层 AccessLog 可能还没执行完，访问日志会缺失。

### 坑 3：CORS 白名单没加 `Vary: Origin`

CDN 可能把 A 来源的响应缓存给 B 来源，造成跨域错误。

### 坑 4：把 `Authorization` 放进 `exposeHeaders`

`exposeHeaders` 是“允许前端 JS 读取的响应头”，不是“允许发送的请求头”。请求头用 `allowHeaders`。

### 坑 5：panic 日志没带堆栈

只记 `error` 不记 `debug.Stack()`，线上很难定位。堆栈是排障的关键。

---

## 17.9 练习

1. 给访问日志增加 `request_id` 为空时的降级处理。
2. 把 CORS 白名单改成从配置读取多个域名，验证 `Vary` 行为。
3. 思考：如果要在 Recovery 里区分“业务主动 panic”和“空指针 panic”，应该怎么做？

---

## 17.10 本章验收

- [ ] 预检返回 204 且 CORS 头正确；
- [ ] 访问日志带 trace_id、状态码、耗时；
- [ ] panic 返回 500 且进程不崩；
- [ ] 探针不产生访问日志；
- [ ] 你能画出洋葱模型并解释顺序。

下一章，我们让服务在收到退出信号时优雅收尾。
