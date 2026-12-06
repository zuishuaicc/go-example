# 第 11 章：Handler 参数校验与错误翻译

> 本章目标：把 service 接到 HTTP 上，完成参数解析、字段级校验、统一错误响应，并跑通第一个完整业务接口。

---

## 11.1 先看痛点

service 已经能创建用户了，但还没有 HTTP 入口。直接写：

```go
func Create(c *gin.Context) {
	var u model.User
	_ = c.ShouldBindJSON(&u)
	// 调 service
}
```

会漏掉：

- 必填、长度、邮箱格式校验；
- 校验失败时前端不知道哪个字段错了；
- service 返回的错误怎么映射成 HTTP 状态码；
- 创建成功应该返回 201 还是 200。

本章一次解决。

---

## 11.2 本章你将得到

```bash
# 详情
curl -s localhost:8080/api/v1/users/1 | jq

# 列表
curl -s "localhost:8080/api/v1/users?page=1&size=10" | jq

# 创建
curl -s -X POST localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"Bob","email":"bob@example.com","age":30}' | jq

# 校验失败（字段级详情）
curl -s -X POST localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"A","email":"bad"}' | jq
```

---

## 11.3 新建 `internal/handler/user.go`

```go
// Package handler 接口层（HTTP 处理器）。
package handler

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	"go-example/internal/errno"
	"go-example/internal/logger"
	"go-example/internal/response"
	"go-example/internal/service"
)

// UserHandler 用户接口处理器，只依赖 service 层。
type UserHandler struct {
	svc *service.UserService
}

func NewUserHandler(svc *service.UserService) *UserHandler {
	return &UserHandler{svc: svc}
}

// createUserReq 创建用户的 JSON 请求体。
type createUserReq struct {
	Name  string `json:"name"  binding:"required,min=2,max=64"`
	Email string `json:"email" binding:"required,email,max=128"`
	Age   int    `json:"age"   binding:"omitempty,gte=0,lte=150"`
}

// Get 处理 GET /api/v1/users/:id。
func (h *UserHandler) Get(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.FailWithData(c, errno.ErrInvalidParam, map[string]string{
			"id": "must be a positive integer",
		})
		return
	}

	user, err := h.svc.GetUser(c.Request.Context(), id)
	if err != nil {
		response.FailWithError(c, err)
		return
	}
	response.OK(c, user)
}

// List 处理 GET /api/v1/users?page=&size=。
func (h *UserHandler) List(c *gin.Context) {
	page := parseQueryInt(c, "page", 1)
	size := parseQueryInt(c, "size", 20)
	// 先归一化再回显：保证前端看到的 page/size 与真正查询用的值一致
	page, size = service.NormalizePagination(page, size)

	users, total, err := h.svc.ListUsers(c.Request.Context(), page, size)
	if err != nil {
		response.FailWithError(c, err)
		return
	}
	response.OK(c, gin.H{
		"list":  users,
		"total": total,
		"page":  page,
		"size":  size,
	})
}

// Create 处理 POST /api/v1/users。
func (h *UserHandler) Create(c *gin.Context) {
	var req createUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		bindError(c, err)
		return
	}

	user, err := h.svc.CreateUser(c.Request.Context(), service.CreateUserInput{
		Name:  req.Name,
		Email: req.Email,
		Age:   req.Age,
	})
	if err != nil {
		response.FailWithError(c, err)
		return
	}
	response.Created(c, user)
}

func parseQueryInt(c *gin.Context, key string, def int) int {
	v, err := strconv.Atoi(c.Query(key))
	if err != nil {
		return def
	}
	return v
}

// bindError 将绑定/校验错误转换为统一的 400 响应。
func bindError(c *gin.Context, err error) {
	var ve validator.ValidationErrors
	if errors.As(err, &ve) {
		details := make(map[string]string, len(ve))
		for _, fe := range ve {
			details[lowerFirst(fe.Field())] = humanize(fe)
		}
		logger.FromContext(c.Request.Context()).Debugw("param validation failed", "details", details)
		response.FailWithData(c, errno.ErrInvalidParam, details)
		return
	}
	response.FailWithData(c, errno.ErrInvalidParam, map[string]string{
		"body": err.Error(),
	})
}

// humanize 将 validator 的错误标签翻译为人类可读描述。
func humanize(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "email":
		return "must be a valid email address"
	case "min":
		return fmt.Sprintf("must be at least %s", fe.Param())
	case "max":
		return fmt.Sprintf("must be at most %s", fe.Param())
	case "gte":
		return fmt.Sprintf("must be greater than or equal to %s", fe.Param())
	case "lte":
		return fmt.Sprintf("must be less than or equal to %s", fe.Param())
	default:
		return "is invalid (" + fe.Tag() + ")"
	}
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
```

---

## 11.4 逐项解释

### binding 标签

| 标签 | 含义 |
|------|------|
| `required` | 必填，零值视为缺失 |
| `min=2` / `max=64` | 字符串按字符数，数字按大小 |
| `email` | 邮箱格式 |
| `omitempty` | 零值时跳过后续校验（年龄可选） |
| `gte=0` / `lte=150` | 数值范围 |

`ShouldBindJSON` 同时完成反序列化和校验。校验失败返回 `validator.ValidationErrors`。

### 为什么错误详情要转成小写字段名

validator 返回的是 Go 结构体字段名 `Name`，而 JSON 字段是 `name`。前端需要按 JSON 字段名定位输入框，所以用 `lowerFirst` 转换。

### `humanize` 为什么不用 validator 的翻译包

`validator` 自带 `universal-translator`，但配置繁琐。本项目只有少量规则，手写一个 `switch` 更直观，也方便改成中文。

### 路径参数校验

```go
id, err := strconv.ParseInt(c.Param("id"), 10, 64)
if err != nil || id <= 0 {
	...
}
```

`"abc"`、`"-1"`、`"0"` 都视为非法，返回 400/40001，并带字段级详情。

### 为什么创建成功返回 201

RESTful 语义：`POST` 创建资源成功返回 `201 Created`。`response.Created` 已经封装好。

### service 错误如何变成 HTTP 响应

`response.FailWithError` 会：

1. `errors.As` 找 `*errno.CodeError`；
2. 找到就按它的 `HTTPStatus` / `Code` 返回；
3. 找不到就记日志并返回 500。

所以 handler 里不需要写一堆 `switch err`。

---

## 11.5 注册路由

`internal/router/router.go`：

```go
func New(cfg *config.Config, health *handler.HealthHandler, user *handler.UserHandler) *gin.Engine {
	// ...

	v1 := engine.Group("/api/v1")
	{
		users := v1.Group("/users")
		{
			users.GET("", user.List)
			users.GET("/:id", user.Get)
			users.POST("", user.Create)
		}
	}

	// ... 404/405 ...
}
```

注意 `users.GET("")` 而不是 `users.GET("/")`。前者匹配 `/api/v1/users`，后者会匹配 `/api/v1/users/`，行为不同。

---

## 11.6 装配 `main.go`

```go
func main() {
	// ... 配置、日志 ...

	// 数据访问层：先用内存实现
	userRepo := repository.NewInMemoryUserRepository()

	// 业务层
	userSvc := service.NewUserService(userRepo)

	// 接口层
	userHandler := handler.NewUserHandler(userSvc)

	health := handler.NewHealthHandler(cfg.App, handler.BuildInfo{Version: "dev"})
	engine := router.New(cfg, health, userHandler)

	// ... 启动 ...
}
```

新增 import：

```go
"go-example/internal/repository"
"go-example/internal/service"
```

---

## 11.7 运行验证

```bash
go run ./cmd/server
```

### 1. 查询预置用户

```bash
curl -s localhost:8080/api/v1/users/1 | jq
```

预期：

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "id": 1,
    "name": "Alice",
    "email": "alice@example.com",
    "age": 28,
    "created_at": "2026-..."
  },
  "trace_id": "..."
}
```

### 2. 分页列表

```bash
curl -s "localhost:8080/api/v1/users?page=1&size=10" | jq
```

预期 `data.list` 有 1 条，`data.total` 为 1。

### 3. 创建用户

```bash
curl -s -X POST localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"Bob","email":"bob@example.com","age":30}' | jq
```

预期 HTTP 201，`data.id` 为 2。

### 4. 邮箱冲突

再执行一次上面的命令，预期：

```json
{"code":41002,"message":"user already exists","trace_id":"..."}
```

HTTP 409。

### 5. 参数校验

```bash
curl -s -X POST localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"A","email":"bad"}' | jq
```

预期：

```json
{
  "code": 40001,
  "message": "invalid request parameter",
  "data": {
    "name": "must be at least 2",
    "email": "must be a valid email address"
  },
  "trace_id": "..."
}
```

### 6. 非法路径参数

```bash
curl -s localhost:8080/api/v1/users/abc | jq
```

预期 400/40001，`data.id` 提示必须是正整数。

### 7. 不存在

```bash
curl -s localhost:8080/api/v1/users/999 | jq
```

预期 404/41001。

---

## 11.8 常见坑

### 坑 1：`users.GET("/")` 与 `users.GET("")`

`"/"` 会匹配带尾斜杠的路径，且可能触发 Gin 的重定向。列表路由用 `""`。

### 坑 2：绑定错误直接返回 `err.Error()`

会把内部类型信息暴露给前端。应该区分 `ValidationErrors` 和 JSON 语法错误，分别给出可读详情。

### 坑 3：忘了 `return`

`response.Fail...` 之后必须 `return`，否则会继续执行后面的成功响应。

### 坑 4：把 service 错误直接 `c.JSON(500, err)`

会泄露内部细节，也破坏统一响应结构。统一走 `response.FailWithError`。

### 坑 5：`omitempty` 对 `Age` 的影响

`age=0` 会被视为零值，跳过 `gte/lte` 校验。这是预期行为（年龄可选）。如果要区分“没传”和“传了 0”，用 `*int`。

---

## 11.9 练习

1. 增加 `PUT /api/v1/users/:id` 更新接口，思考需要哪些校验、service 要加什么方法。
2. 把 `humanize` 改成中文描述。
3. 给列表接口增加按邮箱前缀过滤，注意参数校验和 SQL 注入防护。

---

## 11.10 本章验收

- [ ] 详情、列表、创建三个接口都能跑通；
- [ ] 校验失败返回字段级详情；
- [ ] 邮箱冲突返回 409/41002；
- [ ] 不存在返回 404/41001；
- [ ] 你能解释 `response.FailWithError` 的错误映射流程。

下一章，我们把 `main.go` 整理成一个清晰的“装配清单”。
