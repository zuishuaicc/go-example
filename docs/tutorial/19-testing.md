# 第 19 章：单元测试与集成测试

> 本章目标：不启动真实数据库，用 `httptest` + 内存仓储，对整条 HTTP 链路做端到端回归测试。

---

## 19.1 先看痛点

手动 curl 能验证功能，但：

- 每次改代码都要重新点一遍；
- 容易漏掉边界情况（404、405、非法参数）；
- CI 里没法自动跑；
- 接数据库的测试又慢又依赖环境。

本章用“完整但轻量”的测试引擎解决。

---

## 19.2 测试策略

```mermaid
flowchart LR
    T[httptest] --> E[gin.Engine]
    E --> MW[真实中间件]
    MW --> H[真实 handler]
    H --> S[真实 service]
    S --> R[内存仓储]
```

- 不 mock 任何组件；
- 用内存仓储替代 PostgreSQL；
- 从 HTTP 请求一路验证到 JSON 响应；
- 每个用例独立构造引擎，数据互不污染。

---

## 19.3 新建 `internal/router/router_test.go`

```go
package router_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"go-example/internal/config"
	"go-example/internal/handler"
	"go-example/internal/repository"
	"go-example/internal/router"
	"go-example/internal/service"
)

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	TraceID string          `json:"trace_id"`
}

func newTestEngine() *gin.Engine {
	cfg := &config.Config{
		App: config.AppConfig{Name: "go-example-test", Env: "prod"},
		HTTP: config.HTTPConfig{
			Addr:             ":0",
			CORSAllowOrigins: []string{"*"},
			TrustedProxies:   []string{},
		},
	}
	health := handler.NewHealthHandler(cfg.App, handler.BuildInfo{Version: "test"})
	user := handler.NewUserHandler(service.NewUserService(repository.NewInMemoryUserRepository()))
	return router.New(cfg, health, user)
}

func request(t *testing.T, e *gin.Engine, method, path string, body any) (*httptest.ResponseRecorder, envelope) {
	t.Helper()

	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}

	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)

	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func decodeData(t *testing.T, env envelope, dst any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, dst); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

func TestHealthz(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/healthz", nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("healthz = (%d, code %d), want (200, 0)", w.Code, env.Code)
	}
	if env.TraceID == "" {
		t.Fatal("healthz response missing trace_id")
	}
}

func TestRequestIDPropagation(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users/1", nil)
	if env.TraceID == "" {
		t.Fatal("missing trace_id in body")
	}
	if got := w.Header().Get("X-Request-Id"); got == "" || got != env.TraceID {
		t.Fatalf("header X-Request-Id = %q, body trace_id = %q", got, env.TraceID)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/1", nil)
	req.Header.Set("X-Request-Id", "my-trace-id")
	w2 := httptest.NewRecorder()
	newTestEngine().ServeHTTP(w2, req)
	if got := w2.Header().Get("X-Request-Id"); got != "my-trace-id" {
		t.Fatalf("X-Request-Id = %q, want my-trace-id", got)
	}
}

func TestGetUser(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users/1", nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("GET /users/1 = (%d, code %d), want (200, 0)", w.Code, env.Code)
	}
	var user struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	decodeData(t, env, &user)
	if user.ID != 1 || user.Name != "Alice" || user.Email != "alice@example.com" {
		t.Fatalf("unexpected user: %+v", user)
	}
}

func TestGetUserNotFound(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users/999", nil)
	if w.Code != http.StatusNotFound || env.Code != 41001 {
		t.Fatalf("GET /users/999 = (%d, code %d), want (404, 41001)", w.Code, env.Code)
	}
}

func TestGetUserInvalidID(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users/abc", nil)
	if w.Code != http.StatusBadRequest || env.Code != 40001 {
		t.Fatalf("GET /users/abc = (%d, code %d), want (400, 40001)", w.Code, env.Code)
	}
}

func TestListUsers(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users?page=1&size=10", nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = (%d, code %d), want (200, 0)", w.Code, env.Code)
	}
	var page struct {
		List  []any `json:"list"`
		Total int   `json:"total"`
	}
	decodeData(t, env, &page)
	if page.Total != 1 || len(page.List) != 1 {
		t.Fatalf("total = %d, len(list) = %d, want 1/1", page.Total, len(page.List))
	}
}

func TestCreateUser(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodPost, "/api/v1/users", map[string]any{
		"name":  "Bob",
		"email": "bob@example.com",
		"age":   30,
	})
	if w.Code != http.StatusCreated || env.Code != 0 {
		t.Fatalf("create = (%d, code %d), body=%s", w.Code, env.Code, w.Body.String())
	}
	var user struct {
		ID int64 `json:"id"`
	}
	decodeData(t, env, &user)
	if user.ID == 0 {
		t.Fatal("created user missing id")
	}
}

func TestCreateUserConflict(t *testing.T) {
	e := newTestEngine()
	request(t, e, http.MethodPost, "/api/v1/users", map[string]any{
		"name": "Bob", "email": "dup@example.com",
	})
	w, env := request(t, e, http.MethodPost, "/api/v1/users", map[string]any{
		"name": "Bobby", "email": "dup@example.com",
	})
	if w.Code != http.StatusConflict || env.Code != 41002 {
		t.Fatalf("duplicate create = (%d, code %d), want (409, 41002)", w.Code, env.Code)
	}
}

func TestCreateUserValidation(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodPost, "/api/v1/users", map[string]any{
		"name":  "A",
		"email": "not-email",
	})
	if w.Code != http.StatusBadRequest || env.Code != 40001 {
		t.Fatalf("invalid create = (%d, code %d), want (400, 40001)", w.Code, env.Code)
	}
	var details map[string]string
	decodeData(t, env, &details)
	if details["name"] == "" || details["email"] == "" {
		t.Fatalf("missing field details: %v", details)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodDelete, "/api/v1/users/1", nil)
	if w.Code != http.StatusMethodNotAllowed || env.Code != 40501 {
		t.Fatalf("delete = (%d, code %d), want (405, 40501)", w.Code, env.Code)
	}
}

func TestNotFound(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/nope", nil)
	if w.Code != http.StatusNotFound || env.Code != 40404 {
		t.Fatalf("unknown route = (%d, code %d), want (404, 40404)", w.Code, env.Code)
	}
}
```

---

## 19.4 几个设计点

### 为什么用 `router_test` 外部测试包

`package router_test` 只能访问导出 API，不能碰内部实现。这更接近真实调用方，也避免测试依赖私有细节。

### 为什么每个用例 `newTestEngine()`

每个引擎有独立的内存仓储，数据互不污染。像 `TestCreateUserConflict` 这种需要两次请求共享数据的用例，显式复用同一个 `e`。

### 为什么 `Env: "prod"`

`prod` 会让 Gin 进入 Release 模式，关闭调试日志，测试输出更干净。

### `envelope` 用 `json.RawMessage`

`Data` 的结构因接口而异。先用 `RawMessage` 保留原始字节，再按需反序列化，避免为每个接口写一个 envelope。

### 断言 HTTP 状态码和业务 code

两者都要断言：

- HTTP 状态码给通用客户端/网关看；
- 业务 code 给前端做精确提示。

只断言其中一个，可能漏掉映射错误。

---

## 19.5 运行验证

### 运行全部测试

```bash
go test ./... -count=1
```

预期：

```text
ok  	go-example/internal/router	...
```

### 详细输出

```bash
go test ./internal/router -v
```

### 覆盖率

```bash
go test ./... -count=1 -coverprofile=coverage.out
go tool cover -func=coverage.out
```

### 指定用例

```bash
go test ./internal/router -run TestCreateUserConflict -v
```

### 竞态检测

```bash
go test ./... -count=1 -race
```

内存仓储用 `sync.RWMutex` 保护，并发创建是它最容易出问题的地方。`-race` 会在运行时检测数据竞争，CI 里应始终开启。

本项目除了 `internal/router` 的端到端测试，还有几组更轻的单元测试。**没有引入 testify / gomock / ginkgo 等第三方框架**，全部使用 Go 标准库 `testing`：断言直接写 `if + t.Fatalf`，表驱动用 `[]struct + t.Run`。

| 文件 | 类型 | 覆盖内容 |
|------|------|----------|
| `internal/router/router_test.go` | 集成 / 端到端 | 完整 gin 引擎 + 真实中间件/handler/service + 内存仓储，覆盖成功、失败、404、405、trace_id、`/readyz`、分页回显 |
| `internal/config/config_test.go` | 单元 | 默认值、环境变量覆盖、非法配置快速失败、可信代理 IP/CIDR 校验 |
| `internal/database/gorm_logger_test.go` | 单元 | GORM 日志参数的 printf 格式化、`LogMode` 返回副本 |
| `internal/middleware/request_id_test.go` | 单元 | 链路 ID 的合法透传与非法输入降级 |
| `internal/repository/user_test.go` | 单元 | 并发邮箱唯一性、并发 ID 不重复、分页越界/负数兜底 |
| `internal/service/user_test.go` | 单元 | 分页参数归一化 |
| `internal/handler/health_test.go` | 偏单元 | `/readyz` 在依赖可用/故障时的 200 与 503 |

端到端测试保证“链路通”，单元测试保证“边界对”，两者互补。

### 单独运行某一层

```bash
go test ./internal/config -v
go test ./internal/repository -v
go test ./internal/router -v
```

### 为什么不用第三方测试框架

- 标准库 `testing` 已经覆盖断言、子测试、表驱动、基准测试；
- 少一个依赖，CI 更快，也不会因为框架升级导致测试代码失效；
- 断言失败信息由我们自己控制，可读性足够。

当测试量明显增大、重复断言变多时，再考虑引入 `testify` 这类轻量断言库。

---

## 19.6 常见坑

### 坑 1：测试之间共享引擎

全局引擎会导致数据串台，前一个用例创建的 Bob 影响后一个用例。每个用例独立构造。

### 坑 2：忘记设置 `Content-Type`

`ShouldBindJSON` 依赖 `Content-Type: application/json`。测试里要显式设置。

### 坑 3：只断言 HTTP 200，不断言 body

接口可能返回 200 但 `code` 是错误码。两层都要断言。

### 坑 4：测试依赖真实数据库

本测试用内存仓储，`go test ./...` 不需要 PostgreSQL。这是刻意的设计，保证 CI 快速稳定。

### 坑 5：`t.Fatalf` 后继续执行

`t.Fatalf` 会终止当前测试。辅助函数里用 `t.Helper()` 标记，失败时报告调用方行号。

---

## 19.7 练习

1. 增加 `TestCreateUserInvalidAge`，验证 `age=200` 返回 400。
2. 增加 `TestCORSPreflight`，验证 OPTIONS 返回 204。
3. 增加 `TestPanicRecovery`，临时注册一个 panic 路由，验证返回 500。
4. 思考：如果要测试 PostgreSQL 仓储，应该用 testcontainers 还是单独一套集成测试环境？

---

## 19.8 本章验收

- [ ] `go test ./...` 全绿；
- [ ] `go test ./... -race` 全绿；
- [ ] 不依赖 PostgreSQL；
- [ ] 覆盖成功、失败、404、405、trace_id、`/readyz`；
- [ ] 能说出 `router_test.go` 与其他 `_test.go` 的区别（集成 vs 单元）；
- [ ] 你能解释为什么用内存仓储。

下一章，我们把常用命令固化到 Makefile。
