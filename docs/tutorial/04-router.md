# 第 04 章：路由分组与 404/405 兜底

> 本章目标：把路由从 `main` 抽到独立包，建立 `/api/v1` 版本分组，并让 404/405 也返回统一 JSON。

---

## 4.1 先看痛点

现在 `main.go` 里直接注册路由。随着接口变多，会出现：

- `main` 越来越长，启动逻辑和路由细节混在一起；
- 新增一个模块要改 `main`；
- 访问不存在的路径，Gin 返回纯文本 `404 page not found`，与统一响应体不一致；
- 路径存在但方法不对，默认也没有统一处理。

本章解决这四个问题。

---

## 4.2 本章你将得到

```bash
curl -s localhost:8080/api/v1/nope | jq
# {"code":40404,"message":"resource not found","data":{"path":"/api/v1/nope"},"trace_id":""}

curl -s -X DELETE localhost:8080/healthz | jq
# {"code":40501,"message":"method not allowed","data":{"method":"DELETE","path":"/healthz"},"trace_id":""}
```

---

## 4.3 抽出健康检查处理器：`internal/handler/health.go`

新建文件：

```go
package handler

import (
	"time"

	"github.com/gin-gonic/gin"

	"go-example/internal/response"
)

// BuildInfo 构建期信息，后续由 -ldflags 注入。
type BuildInfo struct {
	Version   string
	GitCommit string
	BuildTime string
}

// HealthHandler 存活/就绪探针处理器。
type HealthHandler struct {
	build BuildInfo
	start time.Time
}

func NewHealthHandler(build BuildInfo) *HealthHandler {
	return &HealthHandler{build: build, start: time.Now()}
}

// Healthz 存活探针：进程活着就返回 200，不检查下游依赖。
func (h *HealthHandler) Healthz(c *gin.Context) {
	response.OK(c, gin.H{
		"status":         "up",
		"version":        h.build.Version,
		"git_commit":     h.build.GitCommit,
		"build_time":     h.build.BuildTime,
		"uptime_seconds": int64(time.Since(h.start).Seconds()),
	})
}

// Readyz 就绪探针：下游依赖可用才返回 200。
// 当前还没有数据库，先恒为就绪；第 13 章接入数据库后可做真实探活。
func (h *HealthHandler) Readyz(c *gin.Context) {
	response.OK(c, gin.H{
		"ready": true,
		"checks": gin.H{
			"storage": "ok",
		},
	})
}
```

> 第 05 章会给它加上 `app`、`env` 两个字段，数据来自配置。

---

## 4.4 抽出路由：`internal/router/router.go`

新建文件：

```go
// Package router 负责装配全局中间件与业务路由。
package router

import (
	"github.com/gin-gonic/gin"

	"go-example/internal/errno"
	"go-example/internal/handler"
	"go-example/internal/response"
)

// New 构造并返回装配完成的 gin 引擎。
func New(health *handler.HealthHandler) *gin.Engine {
	// 用 gin.New()，中间件后续显式注册
	engine := gin.New()

	// 健康探针：不带 /api 前缀，供 K8s 与负载均衡使用
	engine.GET("/healthz", health.Healthz)
	engine.GET("/readyz", health.Readyz)

	// 业务路由：/api/v1 版本前缀
	v1 := engine.Group("/api/v1")
	{
		// 用户路由下一章开始填充
		_ = v1
	}

	// 兜底路由：未匹配路径返回统一 404
	engine.HandleMethodNotAllowed = true
	engine.NoRoute(func(c *gin.Context) {
		response.FailWithData(c, errno.ErrNotFound, map[string]string{
			"path": c.Request.URL.Path,
		})
	})
	// 路径存在但方法不支持，返回统一 405
	engine.NoMethod(func(c *gin.Context) {
		response.FailWithData(c, errno.ErrMethodNotAllowed, map[string]string{
			"method": c.Request.Method,
			"path":   c.Request.URL.Path,
		})
	})

	return engine
}
```

### 为什么 404/405 要单独处理

- **404**：Gin 默认返回纯文本，前端 `JSON.parse` 会直接报错；
- **405**：默认行为取决于 `HandleMethodNotAllowed`，不开的话可能被当成 404；
- 统一处理后，前端可以像处理业务错误一样处理路由错误。

`data` 里回显 `path` / `method`，排查拼写错误非常方便。

---

## 4.5 改造 `main.go`

```go
package main

import (
	"fmt"
	"os"

	"go-example/internal/handler"
	"go-example/internal/router"
)

func main() {
	health := handler.NewHealthHandler(handler.BuildInfo{
		Version: "dev",
	})

	engine := router.New(health)

	if err := engine.Run(":8080"); err != nil {
		fmt.Fprintf(os.Stderr, "server exited: %v\n", err)
		os.Exit(1)
	}
}
```

现在 `main` 只负责“装配 + 启动”，不再关心具体路由。

---

## 4.6 运行验证

```bash
go run ./cmd/server
```

三个终端命令：

```bash
# 1. 正常探针
curl -s localhost:8080/healthz | jq

# 2. 不存在的路径
curl -s localhost:8080/api/v1/nope | jq

# 3. 方法不支持
curl -s -X DELETE localhost:8080/healthz | jq
```

预期：

```json
// 2
{"code":40404,"message":"resource not found","data":{"path":"/api/v1/nope"},"trace_id":""}
// 3
{"code":40501,"message":"method not allowed","data":{"method":"DELETE","path":"/healthz"},"trace_id":""}
```

注意 HTTP 状态码也要对：

```bash
curl -o /dev/null -s -w "%{http_code}\n" localhost:8080/api/v1/nope   # 404
curl -o /dev/null -s -w "%{http_code}\n" -X DELETE localhost:8080/healthz  # 405
```

---

## 4.7 常见坑

### 坑 1：忘记开 `HandleMethodNotAllowed`

不开的话，`DELETE /healthz` 可能走 `NoRoute` 返回 404，而不是 405。语义就不对了。

### 坑 2：`NoRoute` 里再次 `FailWithError`

`NoRoute` 拿到的不是业务错误，直接 `FailWithData` 更直接。不要在里面做复杂判断。

### 坑 3：把探针放到 `/api/v1` 下

K8s 的 liveness/readiness 通常配置成固定路径，不随 API 版本变化。探针放在根路径更稳定。

### 坑 4：路由分组变量未使用

Go 不允许未使用的变量。`v1` 暂时没路由时，用 `_ = v1` 占位；下一章就会真正使用它。

---

## 4.8 练习

1. 给 `/readyz` 增加一个 `version` 字段。
2. 访问 `GET /api/v1`，观察返回什么，思考为什么。
3. 把 `NoRoute` 的 `data` 改成包含 `trace_id`（提示：需要先做第 07 章）。

---

## 4.9 本章验收

- [ ] 路由逻辑已从 `main` 抽到 `internal/router`；
- [ ] 404 返回统一 JSON，HTTP 404；
- [ ] 405 返回统一 JSON，HTTP 405；
- [ ] `/healthz`、`/readyz` 正常。

下一章，我们把写死的端口、环境、数据库参数抽成配置。
