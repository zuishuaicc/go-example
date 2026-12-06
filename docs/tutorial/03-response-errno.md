# 第 03 章：统一响应体与全局错误码

> 本章目标：让所有接口——包括错误响应——都使用同一套 JSON 结构，并建立可扩展的错误码体系。

---

## 3.1 先看痛点

第 02 章的接口返回：

```json
{"status":"up"}
```

如果再加一个用户接口，可能返回：

```json
{"id":1,"name":"Alice"}
```

出错时又可能是：

```json
{"error":"user not found"}
```

前端要写三套解析逻辑，还要猜哪个字段代表成功。随着接口变多，这种不一致会迅速失控。

本章我们建立两条铁律：

1. **成功和失败，响应结构完全一致**；
2. **错误码集中定义，不在 handler 里散落硬编码**。

---

## 3.2 本章你将得到

```bash
curl -s localhost:8080/healthz | jq
```

```json
{
  "code": 0,
  "message": "success",
  "data": { "status": "up", "app": "go-example", "version": "dev" },
  "trace_id": ""
}
```

`trace_id` 暂时为空，第 07 章会接上。

---

## 3.3 定义错误码：`internal/errno/errno.go`

新建文件：

```go
// Package errno 定义全局错误码与统一错误类型。
package errno

import "fmt"

// CodeError 是携带 HTTP 状态码与业务错误码的统一错误类型，
// 同时实现 error 接口，可作为普通错误在各层之间传递。
type CodeError struct {
	HTTPStatus int    `json:"-"`
	Code       int    `json:"code"`
	Message    string `json:"message"`
}

func (e *CodeError) Error() string {
	return fmt.Sprintf("code=%d http=%d message=%s", e.Code, e.HTTPStatus, e.Message)
}

// 通用错误：与具体业务无关，任何模块均可复用。
var (
	ErrInvalidParam      = &CodeError{HTTPStatus: 400, Code: 40001, Message: "invalid request parameter"}
	ErrUnauthorized      = &CodeError{HTTPStatus: 401, Code: 40101, Message: "unauthorized"}
	ErrForbidden         = &CodeError{HTTPStatus: 403, Code: 40301, Message: "forbidden"}
	ErrNotFound          = &CodeError{HTTPStatus: 404, Code: 40404, Message: "resource not found"}
	ErrMethodNotAllowed  = &CodeError{HTTPStatus: 405, Code: 40501, Message: "method not allowed"}
	ErrConflict          = &CodeError{HTTPStatus: 409, Code: 40901, Message: "resource conflict"}
	ErrTooManyRequests   = &CodeError{HTTPStatus: 429, Code: 42901, Message: "too many requests"}
	ErrInternal          = &CodeError{HTTPStatus: 500, Code: 50000, Message: "internal server error"}
	ErrServiceUnavailable = &CodeError{HTTPStatus: 503, Code: 50301, Message: "service unavailable"}
)

// 用户模块业务错误（410xx 段）。
var (
	ErrUserNotFound = &CodeError{HTTPStatus: 404, Code: 41001, Message: "user not found"}
	ErrUserExists   = &CodeError{HTTPStatus: 409, Code: 41002, Message: "user already exists"}
)
```

### 错误码怎么分段

| 区段 | 含义 | 示例 |
|------|------|------|
| `0` | 成功 | - |
| `400xx` | 参数/校验 | 40001 |
| `401xx` / `403xx` | 认证 / 权限 | 40101 |
| `404xx` / `405xx` / `409xx` | 资源 / 方法 / 冲突 | 40404 |
| `41xxx` | 业务错误（按模块分段） | 41001、41002 |
| `5xxxx` | 服务端错误 | 50000 |

新增模块时，顺延业务段：用户占 `410xx`，订单用 `411xx`，支付用 `412xx`。这样前端看到一个 code 就能大致判断问题类型。

### 为什么用 `*CodeError` 而不是 `error` 字符串

- 携带 HTTP 状态码，`response` 层可以直接用；
- 可以被 `errors.As` 识别，即使被 `fmt.Errorf("%w")` 包装过；
- 是共享的只读单例，避免每次出错都分配新对象。

---

## 3.4 统一响应：`internal/response/response.go`

新建文件：

```go
// Package response 定义统一的 JSON 响应结构与写入方法。
package response

import (
	"errors"

	"github.com/gin-gonic/gin"

	"go-example/internal/errno"
)

// Body 统一响应体。
type Body struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
	TraceID string `json:"trace_id"`
}

// OK 写入 200 成功响应。
func OK(c *gin.Context, data any) {
	write(c, 200, 0, "success", data)
}

// Created 写入 201 资源创建成功响应。
func Created(c *gin.Context, data any) {
	write(c, 201, 0, "success", data)
}

// Fail 按错误码写入失败响应，并中断后续处理器。
func Fail(c *gin.Context, err *errno.CodeError) {
	FailWithData(c, err, nil)
}

// FailWithData 写入失败响应并携带附加数据（如字段级校验详情）。
func FailWithData(c *gin.Context, err *errno.CodeError, data any) {
	if err == nil {
		err = errno.ErrInternal
	}
	writeAbort(c, err.HTTPStatus, err.Code, err.Message, data)
}

// FailWithError 将任意 error 统一映射为失败响应。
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
	// 未知错误：暂不记录详情，第 07 章接入日志后补上
	Fail(c, errno.ErrInternal)
}

func write(c *gin.Context, status, code int, message string, data any) {
	c.JSON(status, Body{
		Code:    code,
		Message: message,
		Data:    data,
		TraceID: traceID(c),
	})
}

func writeAbort(c *gin.Context, status, code int, message string, data any) {
	c.AbortWithStatusJSON(status, Body{
		Code:    code,
		Message: message,
		Data:    data,
		TraceID: traceID(c),
	})
}

// traceID 暂时从请求头读取；第 07 章会改为从 context 读取。
func traceID(c *gin.Context) string {
	return c.GetHeader("X-Request-Id")
}
```

### 三个关键设计

**1. `Data` 用 `omitempty`**

失败且没有附加数据时，`data` 字段不会出现，响应更干净：

```json
{"code":41001,"message":"user not found","trace_id":""}
```

**2. 失败用 `AbortWithStatusJSON`**

`Abort` 会阻止后续 handler 继续执行。否则一个请求可能被写两次响应，日志里会出现莫名其妙的 `superfluous response.WriteHeader call`。

**3. `errors.As` 而不是类型断言**

业务错误经常被包装：

```go
return fmt.Errorf("create user: %w", errno.ErrUserExists)
```

`errors.As` 能沿错误链找到 `*CodeError`，类型断言不行。

---

## 3.5 改造健康检查

把 `cmd/server/main.go` 改成：

```go
package main

import (
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"go-example/internal/response"
)

func main() {
	engine := gin.New()

	engine.GET("/healthz", func(c *gin.Context) {
		response.OK(c, gin.H{
			"status":  "up",
			"app":     "go-example",
			"version": "dev",
		})
	})

	if err := engine.Run(":8080"); err != nil {
		fmt.Fprintf(os.Stderr, "server exited: %v\n", err)
		os.Exit(1)
	}
}
```

注意 `net/http` 现在没用了，删掉对应 import。

---

## 3.6 运行验证

```bash
go run ./cmd/server
```

另开终端：

```bash
curl -s localhost:8080/healthz | jq
```

预期：

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "status": "up",
    "app": "go-example",
    "version": "dev"
  },
  "trace_id": ""
}
```

再验证错误分支（临时加一个路由）：

```go
engine.GET("/boom", func(c *gin.Context) {
	response.Fail(c, errno.ErrNotFound)
})
```

```bash
curl -i localhost:8080/boom
```

预期 HTTP 404，响应体：

```json
{"code":40404,"message":"resource not found","trace_id":""}
```

验证完把 `/boom` 删掉。

---

## 3.7 常见坑

### 坑 1：`Code` 和 HTTP 状态码混用

业务码 `41001` 不是 HTTP 状态码。HTTP 状态码由 `CodeError.HTTPStatus` 决定，两者分开，前端才能同时做“通用处理”和“精确提示”。

### 坑 2：`Fail` 之后忘记 `return`

`Fail` 内部会 `Abort`，但当前函数不会自动返回。后面如果还有代码，仍可能执行。写法统一为：

```go
if err != nil {
	response.FailWithError(c, err)
	return
}
```

### 坑 3：把内部错误直接返回给前端

`err.Error()` 可能包含 SQL、文件路径、堆栈。未知错误一律返回 `ErrInternal`，详情只写日志。

### 坑 4：`omitempty` 对 `0` 和 `false` 也生效

如果 `Data` 是 `int` 且值为 0，字段会消失。本项目 `Data` 用 `any` 装对象，不受影响；如果以后要返回裸数字，注意这个行为。

---

## 3.8 练习

1. 给 `errno` 增加一个 `ErrUserDisabled`，HTTP 403，业务码 `41003`。
2. 写一个 `response.NoContent(c)`，返回 204 且不带 body（提示：`c.Status(204)`）。
3. 思考：为什么 `FailWithError(nil)` 要按成功处理？这样设计有什么好处？

---

## 3.9 本章验收

- [ ] 成功响应包含 `code/message/data/trace_id`；
- [ ] 错误响应结构一致，HTTP 状态码正确；
- [ ] 你能解释 `Abort` 和 `errors.As` 的作用。

下一章，我们把路由从 `main` 里抽出来，并统一处理 404/405。
