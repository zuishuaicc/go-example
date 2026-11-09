// Package router 负责装配全局中间件与业务路由，是唯一知道
// "哪些中间件 + 哪些 handler" 组合在一起的地方。
//
// 装配顺序即洋葱模型的执行顺序（由外到内）：
//
//	RequestID -> CORS -> AccessLog -> Recovery -> 路由 -> handler
//
// 404 / 405 也走统一响应结构，保证任何请求的返回格式一致。
package router

import (
	"github.com/gin-gonic/gin"

	"go-example/internal/config"
	"go-example/internal/errno"
	"go-example/internal/handler"
	"go-example/internal/middleware"
	"go-example/internal/response"
)

// New 构造并返回装配完成的 gin 引擎。
//
// 参数：
//   - cfg：全局配置（决定运行模式、可信代理、CORS 来源）；
//   - health：健康探针处理器；
//   - user：用户业务处理器。
//
// 步骤：运行模式 -> 引擎与代理 -> 全局中间件 -> 探针路由 -> 业务路由 -> 兜底路由。
func New(cfg *config.Config, health *handler.HealthHandler, user *handler.UserHandler) *gin.Engine {
	// 1. 运行模式：生产关闭 debug 路由打印与栈信息，减少开销与信息暴露
	if cfg.IsProd() {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.DebugMode)
	}

	// 2. 用 gin.New() 而非 gin.Default()：中间件全部显式注册，
	//    避免默认 Logger/Recovery 与自定义实现重复
	engine := gin.New()
	// 可信代理：决定 ClientIP 是否采信 X-Forwarded-For。
	// 空列表 = 不信任任何代理头，防止客户端伪造来源 IP 绕过风控
	_ = engine.SetTrustedProxies(cfg.HTTP.TrustedProxies)

	// 3. 全局中间件（顺序即优先级，注释见包说明）
	engine.Use(
		middleware.RequestID(),                     // 最先：注入 trace_id
		middleware.CORS(cfg.HTTP.CORSAllowOrigins), // 跨域放行（含预检短路）
		middleware.AccessLog(),                     // 访问日志（能记录到 500）
		middleware.Recovery(),                      // panic 兜底（最内层）
	)

	// 4. 健康探针：不带 /api 前缀，供 K8s liveness/readiness 与负载均衡使用
	engine.GET("/healthz", health.Healthz)
	engine.GET("/readyz", health.Readyz)

	// 5. 业务路由：按 /api/v1 前缀做版本管理，方便未来并行维护多版本接口
	v1 := engine.Group("/api/v1")
	{
		users := v1.Group("/users") // 用户资源子路由
		{
			users.GET("", user.List)    // GET    /api/v1/users     分页列表
			users.GET("/:id", user.Get) // GET    /api/v1/users/:id 详情
			users.POST("", user.Create) // POST   /api/v1/users     创建
		}
	}

	// 6. 兜底路由：未匹配的请求返回统一 404 结构，
	//    而非 gin 默认的纯文本，保证响应格式全站一致
	engine.HandleMethodNotAllowed = true // 开启 405 检测（路径匹配但方法不匹配）
	engine.NoRoute(func(c *gin.Context) {
		response.FailWithData(c, errno.ErrNotFound, map[string]string{
			"path": c.Request.URL.Path, // 回显未找到的路径，便于前端排查拼写
		})
	})
	engine.NoMethod(func(c *gin.Context) {
		response.FailWithData(c, errno.ErrMethodNotAllowed, map[string]string{
			"method": c.Request.Method, // 回显被拒绝的方法
			"path":   c.Request.URL.Path,
		})
	})

	return engine
}
