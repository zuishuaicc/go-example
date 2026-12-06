// Package handler 接口层（HTTP 处理器 / Controller）。
//
// 职责边界：
//   - 解析与校验入参（路径参数、查询参数、JSON 请求体）；
//   - 调用 service 完成业务；
//   - 用 response 包组装统一响应。
//
// 约定：
//   - 不写业务规则（规则归 service），不做数据访问（归 repository）；
//   - 所有错误经 response.FailWithError / FailWithData 出站，
//     保证响应结构与错误码全站一致；
//   - 注释中的 @Summary 等为 swagger 注解，接 swag 后可自动生成 API 文档。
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
	svc *service.UserService // 业务服务，构造时注入，便于测试时替换
}

// NewUserHandler 构造 UserHandler（依赖注入，保持依赖方向 handler -> service）。
func NewUserHandler(svc *service.UserService) *UserHandler {
	return &UserHandler{svc: svc}
}

// createUserReq 创建用户的 JSON 请求体。
// binding 标签由 gin 内置的 validator 执行，即接口的入参校验规则：
//   - required：必填；
//   - min/max：长度（字符串按字符数）；
//   - email：邮箱格式；
//   - omitempty：可选（值为零值时跳过后续校验）；
//   - gte/lte：数值范围。
type createUserReq struct {
	Name  string `json:"name" binding:"required,min=2,max=64"`   // 用户名：必填，2~64 字符
	Email string `json:"email" binding:"required,email,max=128"` // 邮箱：必填，合法格式，最长 128
	Age   int    `json:"age" binding:"omitempty,gte=0,lte=150"`  // 年龄：可选，0~150
}

// Get godoc
// @Summary  查询用户详情
// @Tags     users
// @Param    id path string true "用户 ID"
// @Success  200 {object} response.Body{data=model.User}
// @Failure  400 {object} response.Body
// @Failure  404 {object} response.Body
// @Router   /api/v1/users/{id} [get]
//
// Get 处理 GET /api/v1/users/:id。
// 处理流程：路径参数校验 -> 调用 service -> 成功返回 200 / 失败按错误码返回。
func (h *UserHandler) Get(c *gin.Context) {
	// 解析路径参数：非数字或非正整数都视为参数非法（400 / 40001）
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		// 携带字段级详情，前端可直接提示 "id 必须是正整数"
		response.FailWithData(c, errno.ErrInvalidParam, map[string]string{
			"id": "must be a positive integer",
		})
		return
	}

	// 传递请求 context：其中携带链路信息，仓储层可用于超时控制
	user, err := h.svc.GetUser(c.Request.Context(), id)
	if err != nil {
		// 统一错误出口：ErrUserNotFound -> 404/41001，未知错误 -> 500
		response.FailWithError(c, err)
		return
	}
	response.OK(c, user)
}

// List godoc
// @Summary  用户分页列表
// @Tags     users
// @Param    page query int false "页码，默认 1"
// @Param    size query int false "每页条数，默认 20，最大 100"
// @Success  200 {object} response.Body
// @Router   /api/v1/users [get]
//
// List 处理 GET /api/v1/users?page=&size=。
// 分页参数的越界归一化在 service 层完成，此处只负责解析。
func (h *UserHandler) List(c *gin.Context) {
	// 缺省值：page=1、size=20；非法值同样回退到默认值
	page := parseQueryInt(c, "page", 1)
	size := parseQueryInt(c, "size", 20)
	// 先归一化再回显：前端看到的 page/size 必须与真正查询用的值一致
	page, size = service.NormalizePagination(page, size)

	users, total, err := h.svc.ListUsers(c.Request.Context(), page, size)
	if err != nil {
		response.FailWithError(c, err)
		return
	}
	// gin.H 就是 map[string]any 的别名，用于拼装分页响应
	response.OK(c, gin.H{
		"list":  users, // 当前页数据
		"total": total, // 总条数（前端据此计算总页数）
		"page":  page,  // 实际生效的页码（越界归一化后的值）
		"size":  size,  // 实际生效的每页条数
	})
}

// Create godoc
// @Summary  创建用户
// @Tags     users
// @Accept   json
// @Param    body body createUserReq true "用户信息"
// @Success  201 {object} response.Body{data=model.User}
// @Failure  400 {object} response.Body
// @Failure  409 {object} response.Body
// @Router   /api/v1/users [post]
//
// Create 处理 POST /api/v1/users。
// 处理流程：请求体绑定 + 校验 -> 调用 service（含邮箱查重）-> 201 / 4xx。
func (h *UserHandler) Create(c *gin.Context) {
	// ShouldBindJSON 同时完成 JSON 反序列化与 binding 标签校验
	var req createUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		bindError(c, err) // 把校验错误翻译为字段级详情
		return
	}

	// 请求体 -> service 入参（显式转换，保持层间契约独立）
	user, err := h.svc.CreateUser(c.Request.Context(), service.CreateUserInput{
		Name:  req.Name,
		Email: req.Email,
		Age:   req.Age,
	})
	if err != nil {
		// ErrUserExists -> 409/41002；其他 -> 500
		response.FailWithError(c, err)
		return
	}
	// 创建成功按 RESTful 约定返回 201
	response.Created(c, user)
}

// parseQueryInt 解析整型查询参数。
// 参数缺失或非法（非数字）时返回默认值 def，保证列表接口对脏参数健壮。
func parseQueryInt(c *gin.Context, key string, def int) int {
	v, err := strconv.Atoi(c.Query(key))
	if err != nil {
		return def
	}
	return v
}

// bindError 将请求绑定/校验错误转换为统一的 400 响应。
//
// 两类错误分别处理：
//   - validator.ValidationErrors：字段级规则失败，逐字段翻译为
//     {字段名: 可读原因}，前端可直接定位出错输入框；
//   - 其他错误（JSON 语法错误、类型不匹配等）：归入 body 字段返回。
//
// 原始错误同时写入 debug 级日志（含 trace_id），便于服务端复现。
func bindError(c *gin.Context, err error) {
	// errors.As 精确匹配校验错误类型（而非字符串匹配，重命名也安全）
	var ve validator.ValidationErrors
	if errors.As(err, &ve) {
		details := make(map[string]string, len(ve))
		for _, fe := range ve {
			// fe.Field() 返回结构体字段名（如 "Name"），转为小写开头与 json 字段名对齐
			details[lowerFirst(fe.Field())] = humanize(fe)
		}
		logger.FromContext(c.Request.Context()).Debugw("param validation failed", "details", details)
		response.FailWithData(c, errno.ErrInvalidParam, details)
		return
	}
	// JSON 语法错误（如尾逗号、字段类型错误）：原文放入 body 字段
	response.FailWithData(c, errno.ErrInvalidParam, map[string]string{
		"body": err.Error(),
	})
}

// humanize 将 validator 的错误标签翻译为人类可读的英文描述。
// fe.Param() 携带规则参数（如 min=2 中的 "2"），拼进文案便于用户理解。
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
		// 未覆盖的标签兜底输出，保证任何校验失败都有可读原因
		return "is invalid (" + fe.Tag() + ")"
	}
}

// lowerFirst 把字符串首字母转为小写：
// validator 返回结构体字段名 "Name"，转换后 "name" 与 JSON 字段名保持一致。
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
