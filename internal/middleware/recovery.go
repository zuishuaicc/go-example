package middleware

import (
	"fmt"
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"go-example/internal/errno"
	"go-example/internal/logger"
	"go-example/internal/response"
)

// Recovery panic 恢复中间件。
//
// 职责：
//  1. 进程保活：任何 handler 的 panic 都不会导致整个服务崩溃，
//     仅当前请求失败，其余请求继续处理；
//  2. 信息留存：把 panic 值与完整堆栈写入 error 级日志（含 trace_id），
//     供事后定位；
//  3. 响应兜底：对客户端返回统一的 500 结构化响应，不泄露内部堆栈。
//
// 注意：本中间件必须注册在 AccessLog 之后（即位于其内层），
// 这样 panic 被此处拦截后，外层 AccessLog 才能正常记录这条请求。
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		// defer + recover 是 Go 捕获 panic 的标准方式：
		// panic 沿调用栈向上冒泡时会执行已注册的 defer，此处将其截获
		defer func() {
			if r := recover(); r != nil {
				// 记录 panic 值 + 完整 goroutine 堆栈，trace_id 由请求级 logger 自动带上
				logger.FromContext(c.Request.Context()).Errorw("panic recovered",
					"error", fmt.Sprintf("%v", r), // panic 原始值
					"stack", string(debug.Stack()), // 完整调用栈，定位崩溃点
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
				)

				// Written() 判断响应是否已开始写入：
				//   - 未写入：正常返回统一 500 JSON；
				//   - 已写入（如响应写到一半才 panic）：不能再改状态码，
				//     只能中断链路，避免写出混合了成功与错误的脏响应。
				if !c.Writer.Written() {
					response.Fail(c, errno.ErrInternal)
				} else {
					c.Abort()
				}
			}
		}()

		// 放行到下一个中间件 / handler；若下游 panic，将被上方 defer 捕获
		c.Next()
	}
}
