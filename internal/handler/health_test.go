package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"go-example/internal/config"
)

// newHealthEngine 构造只挂载探针路由的测试引擎。
func newHealthEngine(h *HealthHandler) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	e := gin.New()
	e.GET("/healthz", h.Healthz)
	e.GET("/readyz", h.Readyz)
	return e
}

// TestReadyzWithoutChecker 验证未注入检查函数时保持"恒为就绪"的兼容行为。
func TestReadyzWithoutChecker(t *testing.T) {
	h := NewHealthHandler(config.AppConfig{Name: "test", Env: "test"}, BuildInfo{})
	w := httptest.NewRecorder()
	newHealthEngine(h).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("readyz status = %d, want 200", w.Code)
	}
}

// TestReadyzWithChecker 验证真实探活：依赖可用返回 200，不可用返回 503/50301。
func TestReadyzWithChecker(t *testing.T) {
	tests := []struct {
		name       string
		checker    ReadinessChecker
		wantStatus int
		wantCode   int
	}{
		{
			name:       "healthy",
			checker:    func(context.Context) error { return nil },
			wantStatus: http.StatusOK,
			wantCode:   0,
		},
		{
			name:       "dependency down",
			checker:    func(context.Context) error { return errors.New("connection refused") },
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   50301,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHealthHandler(config.AppConfig{Name: "test", Env: "test"}, BuildInfo{}, tt.checker)
			w := httptest.NewRecorder()
			newHealthEngine(h).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantStatus)
			}
			var body struct {
				Code int `json:"code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body.Code != tt.wantCode {
				t.Fatalf("code = %d, want %d", body.Code, tt.wantCode)
			}
		})
	}
}
