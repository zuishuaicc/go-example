// Package middleware 提供通用 HTTP 中间件。
//
// 注册顺序（gin 洋葱模型，由外到内）：
//
//	RequestID -> CORS -> AccessLog -> Recovery -> 业务路由
//
// 顺序设计的依据：
//   - RequestID 最先执行：后续所有中间件与 handler 都能拿到 trace_id；
//   - AccessLog 位于 Recovery 外层：panic 被 Recovery 捕获后，
//     AccessLog 的 c.Next() 正常返回，该请求仍会留下访问日志（含 500 状态）；
//   - Recovery 紧贴业务路由：panic 一发生即被拦截，返回统一 500，进程不崩溃；
//   - CORS 位于 AccessLog 外层：即使发生 panic，CORS 的后置逻辑也会执行，
//     浏览器端不会因缺少跨域头而无法读取错误响应。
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
// 客户端可自带该头实现全链路贯通（如网关生成后透传），服务端校验后回传。
const HeaderRequestID = "X-Request-Id"

// requestIDMaxLen 允许客户端传入的链路 ID 最大长度。
// 过长会污染日志与响应头，甚至触发代理的头部大小限制。
const requestIDMaxLen = 128

// validRequestID 校验外部传入的链路 ID 是否可安全复用。
//
// 允许的字符集刻意收窄为 [A-Za-z0-9._:-]：
//   - 拒绝空格、换行、引号等，防止日志伪造（log injection）与响应头注入；
//   - 覆盖常见格式：UUID、十六进制、W3C traceparent 的 trace-id、
//     以及网关常用的 "服务名-序号" 形式。
//
// 不合法时调用方会重新生成 ID，而不是拒绝请求：
// 链路 ID 只是可观测性辅助信息，不应影响业务可用性。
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

// RequestID 解析或生成请求链路 ID，并完成三处注入：
//  1. 响应头 X-Request-Id：客户端可从任意响应中拿到本次链路 ID；
//  2. 请求 context：response 包写入响应体 trace_id 时读取；
//  3. 请求级 logger：本请求后续所有日志自动携带 trace_id 字段。
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 优先复用上游（网关/前端）传入的 ID，保证跨服务链路一致；
		// 但必须校验字符集与长度，避免把不可信输入直接写进日志和响应头
		id := strings.TrimSpace(c.GetHeader(HeaderRequestID))
		if !validRequestID(id) {
			id = newRequestID()
		}
		// 写入响应头，客户端与日志平台均可据此关联
		c.Header(HeaderRequestID, id)

		// 组装请求级 context：链路 ID + 绑定了 trace_id 字段的 logger
		ctx := logger.WithRequestID(c.Request.Context(), id)
		ctx = logger.WithLogger(ctx, logger.S().With("trace_id", id))
		c.Request = c.Request.WithContext(ctx)

		// 放行到下一个中间件 / handler
		c.Next()
	}
}

// newRequestID 生成 32 位十六进制随机 ID（16 字节 = 128 位熵）。
// 使用 crypto/rand 而非 math/rand：不可预测，避免被恶意构造碰撞。
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// 理论上不会发生；降级为纳秒级时间戳的十六进制，保证链路 ID 永不为空
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}
