// Package errno 定义全局错误码与统一错误类型。
//
// 设计目的：
//   - 将"业务错误"与"系统未知错误"分离，前端可按 code 精确处理；
//   - 错误码与 HTTP 状态码一一对应，语义直观（404 -> 404xx 段）；
//   - 错误信息集中管理，避免各 handler 散落硬编码。
//
// 错误码编码规则（十进制分段）：
//
//	0        成功
//	4xxxx    通用错误：400xx 参数/校验，401xx 认证，403xx 权限，
//	          404xx 资源，405xx 方法，409xx 冲突，429xx 限流
//	41xxx    业务错误（按模块分段：用户模块占 410xx，新增模块顺延 411xx、412xx...）
//	5xxxx    服务端错误：50000 未知异常，503xx 依赖不可用
//
// 使用方式：service/handler 直接返回包级错误变量（它们是共享的只读单例），
// 由 response.FailWithError 统一转为 JSON 响应。
package errno

import "fmt"

// CodeError 是携带 HTTP 状态码与业务错误码的统一错误类型，
// 同时实现 error 接口，可作为普通错误在各层之间传递。
type CodeError struct {
	HTTPStatus int    `json:"-"`       // HTTP 状态码：决定响应行，不参与 JSON 序列化
	Code       int    `json:"code"`    // 业务错误码：出现在响应体，前端据此分支处理
	Message    string `json:"message"` // 面向调用方的错误描述（可直接展示）
}

// Error 实现 error 接口，格式化为便于日志检索的单行文本。
// 日志中会包含 code 与 http 两个维度，方便按错误码聚合统计。
func (e *CodeError) Error() string {
	return fmt.Sprintf("code=%d http=%d message=%s", e.Code, e.HTTPStatus, e.Message)
}

// 通用错误：与具体业务无关，任何模块均可复用。
var (
	// ErrInvalidParam 请求参数非法（JSON 缺字段、格式错误、路径参数不合法等）
	ErrInvalidParam = &CodeError{HTTPStatus: 400, Code: 40001, Message: "invalid request parameter"}
	// ErrUnauthorized 未认证（缺 token 或 token 无效），预留认证扩展
	ErrUnauthorized = &CodeError{HTTPStatus: 401, Code: 40101, Message: "unauthorized"}
	// ErrForbidden 已认证但无权限访问该资源
	ErrForbidden = &CodeError{HTTPStatus: 403, Code: 40301, Message: "forbidden"}
	// ErrNotFound 通用资源不存在（路由未匹配时由 router 使用）
	ErrNotFound = &CodeError{HTTPStatus: 404, Code: 40404, Message: "resource not found"}
	// ErrMethodNotAllowed 路径存在但 HTTP 方法不支持
	ErrMethodNotAllowed = &CodeError{HTTPStatus: 405, Code: 40501, Message: "method not allowed"}
	// ErrConflict 资源冲突（通用 409，具体冲突优先使用业务段错误码）
	ErrConflict = &CodeError{HTTPStatus: 409, Code: 40901, Message: "resource conflict"}
	// ErrTooManyRequests 触发限流（预留，接入限流中间件后启用）
	ErrTooManyRequests = &CodeError{HTTPStatus: 429, Code: 42901, Message: "too many requests"}
	// ErrInternal 服务端未知异常：详情只写日志，响应不泄露内部信息
	ErrInternal = &CodeError{HTTPStatus: 500, Code: 50000, Message: "internal server error"}
	// ErrServiceUnavailable 依赖不可用（数据库/缓存宕机等场景预留）
	ErrServiceUnavailable = &CodeError{HTTPStatus: 503, Code: 50301, Message: "service unavailable"}
)

// 用户模块业务错误（410xx 段）：与用户资源强绑定，仅在 service 层产生。
var (
	// ErrUserNotFound 按 ID/邮箱查询用户不存在
	ErrUserNotFound = &CodeError{HTTPStatus: 404, Code: 41001, Message: "user not found"}
	// ErrUserExists 创建用户时邮箱已存在（唯一性约束）
	ErrUserExists = &CodeError{HTTPStatus: 409, Code: 41002, Message: "user already exists"}
)
