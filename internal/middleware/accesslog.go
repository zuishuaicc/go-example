package middleware

import (
	"time"

	"github.com/gin-gonic/gin"

	"go-example/internal/logger"
)

// healthPaths 需要跳过访问日志的探针路径。
// K8s / 负载均衡每秒都会探测健康接口，全量入日志会带来大量噪音与无谓 IO，
// 因此这两条路径只放行、不记录（panic 仍会被 Recovery 捕获）。
var healthPaths = map[string]struct{}{
	"/healthz": {},
	"/readyz":  {},
}

// AccessLog 记录每条请求的结构化访问日志（access log）。
//
// 字段设计面向日志平台（ELK / Loki / CloudLogging）的聚合与告警：
//   - status + latency_ms：可配置慢请求阈值告警、错误率大盘；
//   - client_ip + user_agent：安全审计与恶意请求排查；
//   - trace_id：与 RequestID 中间件写入的链路 ID 对应，可串联全链路。
//
// 记录时机在 c.Next() 之后，因此能拿到下游（含 Recovery）最终写入的状态码。
func AccessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 健康探针跳过日志
		if _, skip := healthPaths[c.Request.URL.Path]; skip {
			c.Next()
			return
		}

		// 记录起始时间，c.Next() 返回时业务已处理完毕
		start := time.Now()
		c.Next()

		// 使用请求级 logger（自动携带 trace_id 字段）
		logger.FromContext(c.Request.Context()).Infow("http access",
			"method", c.Request.Method, // 请求方法
			"path", c.Request.URL.Path, // 请求路径（不含 query）
			"query", c.Request.URL.RawQuery, // 查询串，保留原始顺序便于复现
			"status", c.Writer.Status(), // 最终 HTTP 状态码
			"latency_ms", time.Since(start).Milliseconds(), // 处理耗时（毫秒）
			"client_ip", c.ClientIP(), // 客户端 IP（结合可信代理配置解析）
			"user_agent", c.Request.UserAgent(), // 客户端标识
			"size", c.Writer.Size(), // 响应体字节数
		)
	}
}
