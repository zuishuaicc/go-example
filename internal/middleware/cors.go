package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// CORS 跨域（Cross-Origin Resource Sharing）预检与放行中间件。
//
// allowOrigins 语义：
//   - 空切片或包含 "*"：允许所有来源（开发默认，生产建议显式列举域名）；
//   - 其他：仅放行列表中的来源，命中时回写具体 Origin 并加 Vary: Origin，
//     便于 CDN / 代理正确缓存不同来源的响应。
//
// 浏览器对"非简单请求"（自定义头、PUT/DELETE 等）会先发 OPTIONS 预检，
// 本中间件对预检直接短路返回 204，不进入业务路由。
func CORS(allowOrigins []string) gin.HandlerFunc {
	// 是否通配放行
	allowAll := len(allowOrigins) == 0 || contains(allowOrigins, "*")

	// 预编译为 map，命中判断为 O(1)；map 空结构体不占额外内存
	allowed := make(map[string]struct{}, len(allowOrigins))
	for _, o := range allowOrigins {
		allowed[strings.TrimSpace(o)] = struct{}{} // 顺带容忍配置中的首尾空格
	}

	// 允许的请求方法、请求头、可被 JS 读取的响应头、预检缓存时长（秒）
	const (
		allowMethods  = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
		allowHeaders  = "Authorization, Content-Type, X-Request-Id, X-Trace-Id"
		exposeHeaders = "X-Request-Id" // 允许前端 JS 读取链路 ID，便于报障时提供
		maxAge        = "86400"        // 预检结果缓存 24 小时，减少预检次数
	)

	return func(c *gin.Context) {
		// 仅当请求跨域（带 Origin 头）时才需要写 CORS 头
		origin := c.GetHeader("Origin")
		if origin != "" {
			if allowAll {
				// 通配模式：允许任意来源（此时浏览器不允许携带凭证）
				c.Header("Access-Control-Allow-Origin", "*")
			} else if _, ok := allowed[origin]; ok {
				// 白名单模式：回显具体来源 + Vary，保证缓存按来源隔离
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Vary", "Origin")
			}
			// 其余 CORS 头对两种模式都要下发
			c.Header("Access-Control-Allow-Methods", allowMethods)
			c.Header("Access-Control-Allow-Headers", allowHeaders)
			c.Header("Access-Control-Expose-Headers", exposeHeaders)
			c.Header("Access-Control-Max-Age", maxAge)

			// Private Network Access：浏览器从公网页面访问内网服务时的额外预检
			if c.GetHeader("Access-Control-Request-Private-Network") == "true" {
				c.Header("Access-Control-Allow-Private-Network", "true")
			}
		}

		// CORS 预检请求（OPTIONS）直接短路返回 204，不再向下执行，
		// 避免预检被业务鉴权逻辑拦截或产生无谓的业务日志
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// contains 判断字符串切片中是否包含目标元素（精确匹配）。
func contains(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
