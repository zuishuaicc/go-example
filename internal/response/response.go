// Package response 定义统一的 JSON 响应结构与写入方法。
//
// 响应格式（所有接口一致，前端只需解析一套结构）：
//
//	{
//	  "code": 0,           // 0 成功；非 0 为业务错误码（见 internal/errno）
//	  "message": "success",// 人类可读描述，可直接展示给用户
//	  "data": {...},       // 业务数据；失败时可携带字段级错误详情
//	  "trace_id": "..."    // 请求链路 ID，可据此在服务端日志中检索全链路
//	}
//
// 状态码约定：
//   - 成功：200（查询）、201（创建）
//   - 失败：由错误码携带的 HTTPStatus 决定（400/401/403/404/405/409/429/500/503）
package response

import (
	"errors"

	"github.com/gin-gonic/gin"

	"go-example/internal/errno"
	"go-example/internal/logger"
)

// Body 统一响应体。
type Body struct {
	Code    int    `json:"code"`           // 业务错误码：0 表示成功
	Message string `json:"message"`        // 结果描述
	Data    any    `json:"data,omitempty"` // 业务数据；为 nil 时整个字段不出现在 JSON 中
	TraceID string `json:"trace_id"`       // 链路 ID，与响应头 X-Request-Id 一致
}

// OK 写入 200 成功响应。
// data 为业务数据（struct / map / 切片均可），nil 时只返回 code 与 trace_id。
func OK(c *gin.Context, data any) {
	write(c, 200, 0, "success", data)
}

// Created 写入 201 资源创建成功响应（RESTful 语义：POST 创建后返回 201）。
func Created(c *gin.Context, data any) {
	write(c, 201, 0, "success", data)
}

// Fail 按错误码写入失败响应，并中断后续处理器（Abort）。
// 适用于 handler 已明确错误类型的场景。
func Fail(c *gin.Context, err *errno.CodeError) {
	FailWithData(c, err, nil)
}

// FailWithData 写入失败响应并携带附加数据。
// 典型用途：参数校验失败时把字段级详情放进 data，前端可直接高亮出错字段：
//
//	{"code":40001,"message":"invalid request parameter",
//	 "data":{"name":"must be at least 2","email":"must be a valid email address"}}
//
// err 为 nil 时兜底为 500，防止误用导致空响应。
func FailWithData(c *gin.Context, err *errno.CodeError, data any) {
	if err == nil {
		err = errno.ErrInternal
	}
	writeAbort(c, err.HTTPStatus, err.Code, err.Message, data)
}

// FailWithError 将任意 error 统一映射为失败响应，是 handler 处理 service 错误的推荐入口：
//   - err == nil：按成功处理（写 200）；
//   - *errno.CodeError：按其携带的状态码与错误码返回（业务错误，直接透传）；
//   - 其他未知错误：先用请求级 logger 记录完整错误，再统一返回 500，
//     绝不把内部细节（SQL、堆栈、文件路径）泄露给调用方。
func FailWithError(c *gin.Context, err error) {
	if err == nil {
		OK(c, nil)
		return
	}
	// errors.As 会沿错误链解包，兼容 fmt.Errorf("%w") 包装过的业务错误
	var ce *errno.CodeError
	if errors.As(err, &ce) {
		Fail(c, ce)
		return
	}
	// 未知错误：完整信息入日志（含 trace_id），响应只给通用文案
	logger.FromContext(c.Request.Context()).Errorw("unexpected error", "error", err)
	Fail(c, errno.ErrInternal)
}

// write 写入普通（非中断）JSON 响应。
// 参数 status 为 HTTP 状态码，code/message/data 为响应体内容。
func write(c *gin.Context, status, code int, message string, data any) {
	c.JSON(status, Body{
		Code:    code,
		Message: message,
		Data:    data,
		TraceID: traceID(c),
	})
}

// writeAbort 写入 JSON 响应并中断后续处理器（Abort），
// 防止失败后仍执行链路上剩余的 handler 造成二次写入。
func writeAbort(c *gin.Context, status, code int, message string, data any) {
	c.AbortWithStatusJSON(status, Body{
		Code:    code,
		Message: message,
		Data:    data,
		TraceID: traceID(c),
	})
}

// traceID 从请求 context 中取出链路 ID（由中间件 RequestID 注入），
// 保证响应体与服务端日志中的链路 ID 始终一致。
func traceID(c *gin.Context) string {
	return logger.RequestID(c.Request.Context())
}
