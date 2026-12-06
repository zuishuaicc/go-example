package handler

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"

	"go-example/internal/config"
	"go-example/internal/errno"
	"go-example/internal/logger"
	"go-example/internal/response"
)

// readyTimeout 就绪探活的超时上限。
// 探针必须快速返回：K8s 默认 readinessProbe 超时只有 1s 左右，
// 若依赖探测本身卡住，会让探针整体超时并误判实例不可用。
const readyTimeout = 2 * time.Second

// ReadinessChecker 就绪检查函数：返回 nil 表示依赖可用。
// 用函数而非具体类型，避免 handler 层直接依赖数据库驱动，
// 测试时传入一个返回固定错误的闭包即可模拟依赖故障。
type ReadinessChecker func(ctx context.Context) error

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
	ready ReadinessChecker // 就绪检查（可为 nil，表示无外部依赖）
}

// NewHealthHandler 构造 HealthHandler。
// start 取当前时间：进程启动即记录，后续探针据此算 uptime。
//
// ready 为可选参数：传入数据库 Ping 等检查函数后，/readyz 会真实探活；
// 不传则保持"无外部依赖、恒为就绪"的兼容行为（便于分章教学与单元测试）。
func NewHealthHandler(app config.AppConfig, build BuildInfo, ready ...ReadinessChecker) *HealthHandler {
	h := &HealthHandler{app: app, build: build, start: time.Now()}
	if len(ready) > 0 {
		h.ready = ready[0]
	}
	return h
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
// 语义：所有下游依赖可用才返回 200；否则返回 503，
// 让 K8s / 负载均衡停止把流量路由到本实例。
//
// 与 /healthz 的区别：/healthz 只表示"进程活着"，依赖故障时不应重启进程；
// /readyz 表示"能对外服务"，数据库不可用时应摘除流量但保留进程。
func (h *HealthHandler) Readyz(c *gin.Context) {
	// 未注入检查函数：无外部依赖，直接就绪（兼容早期章节的装配方式）
	if h.ready == nil {
		response.OK(c, gin.H{
			"ready":  true,
			"checks": gin.H{"storage": "ok"},
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), readyTimeout)
	defer cancel()

	if err := h.ready(ctx); err != nil {
		// 探针失败属于预期内的依赖波动，记 warn 而非 error，避免告警噪音
		logger.FromContext(c.Request.Context()).Warnw("readiness check failed", "error", err)
		response.FailWithData(c, errno.ErrServiceUnavailable, gin.H{
			"ready":  false,
			"checks": gin.H{"storage": "down"},
		})
		return
	}

	response.OK(c, gin.H{
		"ready":  true,
		"checks": gin.H{"storage": "ok"},
	})
}
