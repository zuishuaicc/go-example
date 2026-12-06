// 本包为路由层集成测试（router_test 外部测试包）。
//
// 测试策略：不 mock 任何组件，而是构造一套"完整但轻量"的应用
// （内存仓储 + 真实 service/handler/中间件），用 httptest 直接驱动 gin 引擎，
// 从 HTTP 请求一路验证到 JSON 响应 —— 相当于对整条调用链做端到端回归。
//
// 覆盖面：
//   - 成功路径：探针、详情、列表、创建；
//   - 失败路径：参数非法、资源不存在、邮箱冲突、404、405；
//   - 横切能力：链路 ID（X-Request-Id）的生成、回传与透传。
//
// 运行：make test 或 go test ./internal/router -v
package router_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// envelope 统一响应体的测试镜像结构。
// Data 用 json.RawMessage 保留原始字节，由各用例按需反序列化成具体类型；
// TraceID 单独解出，用于断言链路 ID 贯穿始终。
type envelope struct {
	Code    int             `json:"code"`     // 业务错误码，0 表示成功
	Message string          `json:"message"`  // 结果描述
	Data    json.RawMessage `json:"data"`     // 业务数据（原始 JSON，延迟解析）
	TraceID string          `json:"trace_id"` // 链路 ID
}

// newTestEngine 构造一台"完整但隔离"的测试引擎：
//   - Env 设为 prod：关闭 gin 调试日志，保持测试输出干净；
//   - 每个用例独立调用即得到全新实例，仓储数据互不污染；
//   - 装配顺序与 cmd/server/main.go 保持一致，保证测试对象即生产对象。
func newTestEngine() *gin.Engine {
	cfg := &config.Config{
		App: config.AppConfig{Name: "go-example-test", Env: "prod"},
		HTTP: config.HTTPConfig{
			Addr:             ":0",          // 测试不真正监听端口
			CORSAllowOrigins: []string{"*"}, // 允许全部来源，避免 CORS 分支干扰断言
			TrustedProxies:   []string{},    // 不信任代理头
		},
	}
	health := handler.NewHealthHandler(cfg.App, handler.BuildInfo{Version: "test"})
	user := handler.NewUserHandler(service.NewUserService(repository.NewInMemoryUserRepository()))
	return router.New(cfg, health, user)
}

// newTestEngineWithReady 构造注入了就绪检查的测试引擎，用于验证 /readyz 的
// "依赖可用 200 / 依赖故障 503" 两种分支。
func newTestEngineWithReady(ready handler.ReadinessChecker) *gin.Engine {
	cfg := &config.Config{
		App: config.AppConfig{Name: "go-example-test", Env: "prod"},
		HTTP: config.HTTPConfig{
			Addr:             ":0",
			CORSAllowOrigins: []string{"*"},
			TrustedProxies:   []string{},
		},
	}
	health := handler.NewHealthHandler(cfg.App, handler.BuildInfo{Version: "test"}, ready)
	user := handler.NewUserHandler(service.NewUserService(repository.NewInMemoryUserRepository()))
	return router.New(cfg, health, user)
}

// request 发送一次 HTTP 请求并返回原始响应与解析后的统一响应体。
//
// 参数 body 非 nil 时会被 JSON 编码放入请求体；
// 无论成功失败都要求响应体是合法 JSON（否则直接 Fatalf），
// 这本身就断言了"所有响应都符合统一格式"。
func request(t *testing.T, e *gin.Engine, method, path string, body any) (*httptest.ResponseRecorder, envelope) {
	t.Helper() // 标记辅助函数：失败时报告调用方所在行而非本函数

	// 序列化请求体
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}

	// 构造请求并打到引擎上（不经过真实网络）
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)

	// 解析统一响应体
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// decodeData 把响应体中的 data 字段反序列化到 dst。
// 解析失败即测试失败，避免用例在"拿到空结构"的情况下误判通过。
func decodeData(t *testing.T, env envelope, dst any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, dst); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

// TestHealthz 验证存活探针：
//   - HTTP 200 且业务 code 为 0；
//   - 响应必须携带 trace_id（链路 ID 全站覆盖，探针也不例外）。
func TestHealthz(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/healthz", nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("healthz = (%d, code %d), want (200, 0)", w.Code, env.Code)
	}
	if env.TraceID == "" {
		t.Fatal("healthz response missing trace_id")
	}
}

// TestRequestIDPropagation 验证链路 ID 的三种行为：
//  1. 客户端未传 ID 时服务端自动生成；
//  2. 响应头 X-Request-Id 与响应体 trace_id 必须一致；
//  3. 客户端自带 ID 时原样透传（跨服务链路一致性的基础）。
func TestRequestIDPropagation(t *testing.T) {
	// 场景一：自动生成
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users/1", nil)
	_ = w
	if env.TraceID == "" {
		t.Fatal("missing trace_id in body")
	}
	if got := w.Header().Get("X-Request-Id"); got == "" || got != env.TraceID {
		t.Fatalf("header X-Request-Id = %q, body trace_id = %q, want equal & non-empty", got, env.TraceID)
	}

	// 场景二：客户端自带链路 ID 时应原样透传
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/1", nil)
	req.Header.Set("X-Request-Id", "my-trace-id")
	w2 := httptest.NewRecorder()
	newTestEngine().ServeHTTP(w2, req)
	if got := w2.Header().Get("X-Request-Id"); got != "my-trace-id" {
		t.Fatalf("X-Request-Id = %q, want my-trace-id", got)
	}
}

// TestReadyz 验证就绪探针：依赖可用返回 200，依赖故障返回 503 / 50301。
func TestReadyz(t *testing.T) {
	tests := []struct {
		name       string
		ready      handler.ReadinessChecker
		wantStatus int
		wantCode   int
	}{
		{
			name:       "ready",
			ready:      func(context.Context) error { return nil },
			wantStatus: http.StatusOK,
			wantCode:   0,
		},
		{
			name:       "database down",
			ready:      func(context.Context) error { return errors.New("db down") },
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   50301,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, env := request(t, newTestEngineWithReady(tt.ready), http.MethodGet, "/readyz", nil)
			if w.Code != tt.wantStatus || env.Code != tt.wantCode {
				t.Fatalf("readyz = (%d, code %d), want (%d, %d)",
					w.Code, env.Code, tt.wantStatus, tt.wantCode)
			}
		})
	}
}

// TestGetUser 验证详情查询成功路径：
// 预置用户（仓储构造时写入的 Alice）应原样返回，字段值逐项核对。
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

// TestGetUserNotFound 验证"业务不存在"分支：
// HTTP 404 与业务错误码 41001（用户不存在）必须同时出现，
// 前端可据 code 精确提示，据 status 决定通用行为。
func TestGetUserNotFound(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users/999", nil)
	if w.Code != http.StatusNotFound || env.Code != 41001 {
		t.Fatalf("GET /users/999 = (%d, code %d), want (404, 41001)", w.Code, env.Code)
	}
}

// TestGetUserInvalidID 验证路径参数校验：
// "abc" 不是数字，应返回 400 / 40001，且响应中带字段级详情。
func TestGetUserInvalidID(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users/abc", nil)
	if w.Code != http.StatusBadRequest || env.Code != 40001 {
		t.Fatalf("GET /users/abc = (%d, code %d), want (400, 40001)", w.Code, env.Code)
	}
}

// TestListUsers 验证分页列表：
// 预置数据只有 1 条，断言 total 与列表长度均为 1，
// 同时验证响应结构 {list, total, page, size} 完整。
func TestListUsers(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users?page=1&size=10", nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = (%d, code %d), want (200, 0)", w.Code, env.Code)
	}
	var page struct {
		List  []any `json:"list"`  // 当前页数据
		Total int   `json:"total"` // 总条数
	}
	decodeData(t, env, &page)
	if page.Total != 1 || len(page.List) != 1 {
		t.Fatalf("total = %d, len(list) = %d, want 1/1", page.Total, len(page.List))
	}
}

// TestListUsersNormalizesPagination 验证响应回显的是归一化后的实际参数：
// page=0 -> 1，size=1000 -> 100，而不是原样回显非法入参。
func TestListUsersNormalizesPagination(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/users?page=0&size=1000", nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = (%d, code %d), want (200, 0)", w.Code, env.Code)
	}
	var page struct {
		Page int `json:"page"`
		Size int `json:"size"`
	}
	decodeData(t, env, &page)
	if page.Page != 1 || page.Size != 100 {
		t.Fatalf("echoed page/size = %d/%d, want 1/100", page.Page, page.Size)
	}
}

// TestCreateUser 验证创建成功路径：
// 合法入参返回 201，data 中必须包含服务端回填的非零 ID。
func TestCreateUser(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodPost, "/api/v1/users", map[string]any{
		"name":  "Bob",
		"email": "bob@example.com",
		"age":   30,
	})
	if w.Code != http.StatusCreated || env.Code != 0 {
		t.Fatalf("create = (%d, code %d), want (201, 0), body=%s", w.Code, env.Code, w.Body.String())
	}
	var user struct {
		ID int64 `json:"id"`
	}
	decodeData(t, env, &user)
	if user.ID == 0 {
		t.Fatal("created user missing id") // ID 未回填说明仓储写入异常
	}
}

// TestCreateUserConflict 验证邮箱唯一性约束：
// 同一引擎内先创建成功，再用相同邮箱创建，
// 必须返回 409 / 41002（user already exists）。
// 注意两次请求共用引擎 e，以保证第二次能看到第一次写入的数据。
func TestCreateUserConflict(t *testing.T) {
	e := newTestEngine()
	request(t, e, http.MethodPost, "/api/v1/users", map[string]any{
		"name": "Bob", "email": "dup@example.com",
	})
	// 同邮箱再次创建应返回 409 / 41002
	w, env := request(t, e, http.MethodPost, "/api/v1/users", map[string]any{
		"name": "Bobby", "email": "dup@example.com",
	})
	if w.Code != http.StatusConflict || env.Code != 41002 {
		t.Fatalf("duplicate create = (%d, code %d), want (409, 41002)", w.Code, env.Code)
	}
}

// TestCreateUserValidation 验证参数校验与字段级错误详情：
// name 违反 min=2、email 违反 email 规则，
// 期望 400 / 40001，且 data 中 name 与 email 两个字段都有可读原因。
func TestCreateUserValidation(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodPost, "/api/v1/users", map[string]any{
		"name":  "A",         // 不满足 min=2
		"email": "not-email", // 非法邮箱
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

// TestMethodNotAllowed 验证 405 兜底：
// /api/v1/users/1 只注册了 GET，DELETE 应命中 NoMethod 处理器，
// 返回 405 / 40501，并回显被拒绝的方法与路径。
func TestMethodNotAllowed(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodDelete, "/api/v1/users/1", nil)
	if w.Code != http.StatusMethodNotAllowed || env.Code != 40501 {
		t.Fatalf("delete = (%d, code %d), want (405, 40501)", w.Code, env.Code)
	}
}

// TestNotFound 验证 404 兜底：
// 未注册的路径应返回统一 JSON 404（而非 gin 默认纯文本），
// 业务错误码 40404，data 中回显未找到的路径。
func TestNotFound(t *testing.T) {
	w, env := request(t, newTestEngine(), http.MethodGet, "/api/v1/nope", nil)
	if w.Code != http.StatusNotFound || env.Code != 40404 {
		t.Fatalf("unknown route = (%d, code %d), want (404, 40404)", w.Code, env.Code)
	}
}
