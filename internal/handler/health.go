package handler

import (
	"time"

	"github.com/gin-gonic/gin"

	"go-example/internal/config"
	"go-example/internal/response"
)

// BuildInfo 构建期信息。
// 三个字段由编译时 -ldflags 注入（见 Makefile / Dockerfile），
// 运行时只读，用于 /healthz 展示版本与日志溯源（"这个实例跑的是哪个版本？"）。
type BuildInfo struct {
	Version   string // 语义化版本号，如 v1.2.0；未注入时为 "dev"
	GitCommit string // 提交哈希，可关联代码仓库的精确改动
	BuildTime string // 代码最后提交时间（UTC，构建时注入），判断二进制是否过旧
}

// HealthHandler 存活/就绪探针处理器。
// 除探针数据外还携带应用名、环境与版本，运维可直接 curl 获取实例画像。
type HealthHandler struct {
	app   config.AppConfig // 应用配置（名称、环境）
	build BuildInfo        // 构建期注入的版本信息
	start time.Time        // 进程启动时刻，用于计算运行时长
}

// NewHealthHandler 构造 HealthHandler。
// start 取当前时间：进程启动即记录，后续探针据此算 uptime。
func NewHealthHandler(app config.AppConfig, build BuildInfo) *HealthHandler {
	return &HealthHandler{app: app, build: build, start: time.Now()}
}

// Healthz 存活探针（liveness probe，K8s / 负载均衡探活）。
// 语义：进程还活着就返回 200；不检查下游依赖（依赖故障时不应重启进程）。
// 附带版本与 uptime，便于运维确认实例状态与发布结果。
func (h *HealthHandler) Healthz(c *gin.Context) {
	response.OK(c, gin.H{
		"status":         "up",                                 // 存活状态
		"app":            h.app.Name,                           // 应用名
		"env":            h.app.Env,                            // 运行环境
		"version":        h.build.Version,                      // 构建版本
		"git_commit":     h.build.GitCommit,                    // 提交哈希
		"build_time":     h.build.BuildTime,                    // 代码最后提交时间
		"uptime_seconds": int64(time.Since(h.start).Seconds()), // 进程运行秒数
	})
}

// Readyz 就绪探针（readiness probe）。
// 语义：所有下游依赖可用才返回 200；否则应返回 503，
// 让 K8s / 负载均衡停止把流量路由到本实例。
// 当前仅有内存存储，恒为就绪；接入 MySQL / Redis 后在此追加真实探活
// （如 SELECT 1、Ping），并把结果放进 checks 便于排查。
func (h *HealthHandler) Readyz(c *gin.Context) {
	response.OK(c, gin.H{
		"ready": true, // 总体就绪结论
		"checks": gin.H{
			"storage": "ok", // 存储依赖检查结果
		},
	})
}
