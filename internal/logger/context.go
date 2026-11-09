package logger

import (
	"context"

	"go.uber.org/zap"
)

// ctxKey 是本包私有的 context key 类型。
// 使用私有自定义类型（而非 string）作为 key，可避免与其他包的 key 冲突。
type ctxKey int

// context key 枚举，iota 自动递增保证取值唯一。
const (
	ctxKeyRequestID ctxKey = iota // 请求链路 ID
	ctxKeyLogger                  // 请求级 logger
)

// WithRequestID 将请求链路 ID 写入 context。
// 由中间件 RequestID 调用，下游可通过 RequestID 随时取回。
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKeyRequestID, id)
}

// RequestID 从 context 读取请求链路 ID。
// 不存在（如后台任务、测试）时返回空字符串，调用方无需额外判空逻辑。
func RequestID(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

// WithLogger 将请求级 logger 写入 context。
// 该 logger 已附加 trace_id 字段，后续所有日志自动带上链路信息。
func WithLogger(ctx context.Context, log *zap.SugaredLogger) context.Context {
	return context.WithValue(ctx, ctxKeyLogger, log)
}

// FromContext 取出请求级 logger；不存在时回退到全局 logger。
// 这样 handler/service 中的日志无需手动传 trace_id，写法统一且不会遗漏。
func FromContext(ctx context.Context) *zap.SugaredLogger {
	if v, ok := ctx.Value(ctxKeyLogger).(*zap.SugaredLogger); ok && v != nil {
		return v
	}
	return S() // 回退：未经过 RequestID 中间件时使用全局 logger
}
