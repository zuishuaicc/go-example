package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestValidRequestID 覆盖链路 ID 的字符集与长度边界。
func TestValidRequestID(t *testing.T) {
	valid := []string{
		"my-trace-id",
		"550e8400-e29b-41d4-a716-446655440000",
		"4bf92f3577b34da6a3ce929d0e0e4736",
		"gateway_01:abc.def",
		strings.Repeat("a", requestIDMaxLen),
	}
	for _, id := range valid {
		if !validRequestID(id) {
			t.Errorf("validRequestID(%q) = false, want true", id)
		}
	}

	invalid := []string{
		"",
		"has space",
		"line\nbreak",
		"quote\"injection",
		"中文",
		strings.Repeat("a", requestIDMaxLen+1),
	}
	for _, id := range invalid {
		if validRequestID(id) {
			t.Errorf("validRequestID(%q) = true, want false", id)
		}
	}
}

// TestRequestIDRejectsUnsafeInput 验证中间件不会把不可信输入原样写回响应头。
func TestRequestIDRejectsUnsafeInput(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(RequestID())
	engine.GET("/", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderRequestID, "bad id with spaces")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	got := w.Header().Get(HeaderRequestID)
	if got == "" {
		t.Fatal("response missing X-Request-Id")
	}
	if got == "bad id with spaces" {
		t.Fatal("unsafe client request id was echoed back")
	}
	if !validRequestID(got) {
		t.Fatalf("generated request id %q is not valid", got)
	}
}

// TestRequestIDKeepsSafeInput 验证合法 ID 仍会原样透传（跨服务链路一致性）。
func TestRequestIDKeepsSafeInput(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(RequestID())
	engine.GET("/", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderRequestID, "gateway-42")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if got := w.Header().Get(HeaderRequestID); got != "gateway-42" {
		t.Fatalf("X-Request-Id = %q, want gateway-42", got)
	}
}
