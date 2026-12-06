# 第 07 章：trace_id 全链路追踪

> 本章目标：让每个请求拥有唯一 `trace_id`，并让响应头、响应体、服务端日志三处保持一致。

---

## 7.1 先看痛点

线上出现一个 500，日志里有一堆：

```text
ERROR unexpected error {"error": "..."}
ERROR unexpected error {"error": "..."}
```

你无法知道哪条日志属于哪个请求，更无法把 HTTP 日志和 SQL 日志串起来。

本章引入 `trace_id`：

- 客户端没传，服务端生成；
- 客户端传了（网关/前端），服务端原样透传；
- 出现在响应头 `X-Request-Id`、响应体 `trace_id`、每条服务端日志中。

---

## 7.2 本章你将得到

```bash
curl -s -H 'X-Request-Id: my-trace-1' localhost:8080/healthz | jq
```

```json
{
  "code": 0,
  "message": "success",
  "data": { "...": "..." },
  "trace_id": "my-trace-1"
}
```

响应头也有：

```text
X-Request-Id: my-trace-1
```

服务端日志：

```json
{"level":"INFO","msg":"http access","trace_id":"my-trace-1",...}
```

---

## 7.3 Context 存取：`internal/logger/context.go`

新建文件：

```go
package logger

import (
	"context"

	"go.uber.org/zap"
)

// ctxKey 是私有类型，避免与其他包的 context key 冲突。
type ctxKey int

const (
	ctxKeyRequestID ctxKey = iota
	ctxKeyLogger
)

// WithRequestID 将请求链路 ID 写入 context。
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKeyRequestID, id)
}

// RequestID 从 context 读取请求链路 ID；不存在时返回空字符串。
func RequestID(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

// WithLogger 将请求级 logger 写入 context。
func WithLogger(ctx context.Context, log *zap.SugaredLogger) context.Context {
	return context.WithValue(ctx, ctxKeyLogger, log)
}

// FromContext 取出请求级 logger；不存在时回退到全局 logger。
func FromContext(ctx context.Context) *zap.SugaredLogger {
	if v, ok := ctx.Value(ctxKeyLogger).(*zap.SugaredLogger); ok && v != nil {
		return v
	}
	return S()
}
```

### 为什么用私有 `ctxKey int`

如果用字符串做 key：

```go
context.WithValue(ctx, "request_id", id)
```

任何包都能用同样的字符串覆盖或读取，容易冲突。自定义类型 + 未导出常量，只有本包能访问，安全。

### 为什么存 logger 而不是只存 trace_id

如果每次打日志都手动取 trace_id：

```go
logger.S().Infow("msg", "trace_id", logger.RequestID(ctx), "k", "v")
```

容易漏。存一个已经 `With("trace_id", id)` 的 logger，后续调用 `logger.FromContext(ctx).Infow(...)` 自动带字段。

---

## 7.4 中间件：`internal/middleware/request_id.go`

新建文件：

```go
// Package middleware 提供通用 HTTP 中间件。
package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"go-example/internal/logger"
)

// HeaderRequestID 链路 ID 的请求/响应头名称。
const HeaderRequestID = "X-Request-Id"

// requestIDMaxLen 允许客户端传入的链路 ID 最大长度。
const requestIDMaxLen = 128

// validRequestID 校验外部传入的链路 ID 是否可安全复用。
// 只允许 [A-Za-z0-9._:-]，拒绝空格、换行、引号等，
// 防止日志伪造（log injection）与响应头注入。
func validRequestID(id string) bool {
	if id == "" || len(id) > requestIDMaxLen {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case strings.ContainsRune("._:-", r):
		default:
			return false
		}
	}
	return true
}

// RequestID 解析或生成请求链路 ID，并完成三处注入。
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader(HeaderRequestID))
		if !validRequestID(id) {
			id = newRequestID()
		}
		c.Header(HeaderRequestID, id)

		ctx := logger.WithRequestID(c.Request.Context(), id)
		ctx = logger.WithLogger(ctx, logger.S().With("trace_id", id))
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

// newRequestID 生成 32 位十六进制随机 ID。
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}
```

### 为什么用 `crypto/rand`

`math/rand` 是可预测的伪随机。如果链路 ID 被用于审计或安全关联，可预测会带来风险。`crypto/rand` 生成 128 位熵，碰撞概率可以忽略。

### 为什么优先复用请求头

微服务架构中，网关通常已经生成 `X-Request-Id`。服务端如果重新生成，跨服务链路就断了。所以规则是：**有就复用，没有才生成**。

但“复用”不等于“无条件信任”。这个头来自客户端，可能包含空格、换行、引号甚至超长内容：

- 换行会把一行日志拆成多行，攻击者可以伪造日志（log injection）；
- 引号/特殊字符可能破坏结构化日志解析；
- 超长值会污染日志和响应头，甚至触发代理的头部大小限制。

所以先 `TrimSpace`，再用 `validRequestID` 校验字符集与长度；不合法就丢弃并重新生成。链路 ID 只是可观测性辅助信息，**不合法时降级生成，而不是拒绝业务请求**。

> 想验证这个行为，可以运行 `go test ./internal/middleware -v`，里面覆盖了合法透传与非法输入两种场景。

---

## 7.5 改造响应：`internal/response/response.go`

### 改动 1：`traceID` 从 context 读取

```go
import (
	"errors"

	"github.com/gin-gonic/gin"

	"go-example/internal/errno"
	"go-example/internal/logger"
)

func traceID(c *gin.Context) string {
	return logger.RequestID(c.Request.Context())
}
```

### 改动 2：未知错误写入日志

```go
func FailWithError(c *gin.Context, err error) {
	if err == nil {
		OK(c, nil)
		return
	}
	var ce *errno.CodeError
	if errors.As(err, &ce) {
		Fail(c, ce)
		return
	}
	// 未知错误：完整信息入日志（自动带 trace_id），响应只给通用文案
	logger.FromContext(c.Request.Context()).Errorw("unexpected error", "error", err)
	Fail(c, errno.ErrInternal)
}
```

这样前端拿到 `50000`，你拿 trace_id 去日志平台一搜，就能看到完整错误。

---

## 7.6 注册中间件

`internal/router/router.go`：

```go
import "go-example/internal/middleware"

func New(cfg *config.Config, health *handler.HealthHandler) *gin.Engine {
	// ... 运行模式、引擎、可信代理 ...

	engine.Use(
		middleware.RequestID(), // 最先：注入 trace_id
	)

	// ... 路由 ...
}
```

后续第 17 章会在它后面追加 CORS、AccessLog、Recovery。

---

## 7.7 运行验证

启动：

```bash
LOG_ENCODING=json go run ./cmd/server
```

### 验证 1：自动生成

```bash
curl -i localhost:8080/healthz
```

响应头包含：

```text
X-Request-Id: 3f2a...（32 位十六进制）
```

响应体：

```json
{"code":0,"message":"success","data":{...},"trace_id":"3f2a..."}
```

两者必须一致。

### 验证 2：客户端透传

```bash
curl -i -H 'X-Request-Id: my-trace-1' localhost:8080/healthz
```

响应头与响应体都应是 `my-trace-1`。

### 验证 3：日志携带

在服务端日志中搜索：

```bash
LOG_ENCODING=json go run ./cmd/server 2>&1 | grep my-trace-1
```

当前只有启动日志，还没有访问日志。第 17 章接入 AccessLog 后，每条请求日志都会带 `trace_id`。

### 验证 4：未知错误

临时加一个路由：

```go
engine.GET("/boom", func(c *gin.Context) {
	response.FailWithError(c, fmt.Errorf("database exploded"))
})
```

请求后，响应是 `50000`，服务端日志会出现：

```json
{"level":"ERROR","msg":"unexpected error","trace_id":"...","error":"database exploded","stacktrace":"..."}
```

验证完删掉。

---

## 7.8 常见坑

### 坑 1：中间件顺序错了

`RequestID` 必须在最外层。如果放在 `Recovery` 里面，panic 发生时 context 可能还没注入，Recovery 的日志就没有 trace_id。

### 坑 2：`c.Request = c.Request.WithContext(ctx)` 忘了写

只创建新 context 而不赋回请求，下游拿到的还是旧 context，trace_id 丢失。

### 坑 3：用 `c.Set` 存 trace_id

`c.Set` 只能在 handler 内通过 `c.Get` 取，service/repository 拿不到。要用 context 才能穿透所有层。

### 坑 4：客户端传入超长 ID

生产环境应对 `X-Request-Id` 做长度和字符校验，防止日志注入或超长字段。本教程为简洁未加，可作为扩展练习。

---

## 7.9 练习

1. 给 `newRequestID` 加一个前缀，如 `req-`，观察日志。
2. 在 service 层打一条日志，验证它自动带 trace_id（需要先做第 10 章）。
3. 思考：如果网关传入的 ID 重复，会有什么问题？要不要做去重？

---

## 7.10 本章验收

- [ ] 响应头与响应体 trace_id 一致；
- [ ] 客户端传入的 ID 能透传；
- [ ] 未知错误日志带 trace_id 与堆栈；
- [ ] 你能解释为什么用 context 而不是 `c.Set`。

下一章，我们定义领域模型，为业务分层做准备。
