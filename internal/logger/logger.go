// Package logger 封装 zap 结构化日志，提供两类访问方式：
//
//  1. 全局访问：L() / S()，适合无请求上下文的场景（启动、退出、后台任务）；
//  2. 请求级访问：FromContext(ctx)，自动携带 trace_id 字段，
//     由中间件 RequestID 注入，排障时可按链路 ID 精确检索单次请求的全部日志。
//
// 线程安全：全局实例通过读写锁保护，Init 可重复调用（会替换并关闭旧实例）。
// 输出格式：生产推荐 json（便于日志平台解析），开发推荐 console（人眼友好）。
package logger

import (
	"fmt"
	"sync"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"go-example/internal/config"
)

// 全局日志实例（受 mu 保护）：
//   - global 为强类型 *zap.Logger，供需要 Field API 的调用方使用；
//   - sugar  为语法糖版 *zap.SugaredLogger，供 kv 风格的便捷调用使用；
//   - 二者指向同一个底层 core，写入的是同一份日志流。
var (
	mu     sync.RWMutex
	global *zap.Logger
	sugar  *zap.SugaredLogger
)

// Init 根据配置初始化全局日志实例。
//
// 参数 cfg 为日志配置（级别 / 格式 / 输出目标）。
// 重复调用会原子替换旧实例（替换前先 Sync 旧实例，避免日志丢失）。
// 返回 error 表示配置非法（如未知级别、无法打开输出目标），调用方应终止启动。
func Init(cfg config.LogConfig) error {
	// 解析日志级别，非法值（如 "verbose"）直接报错，防止静默降级
	level, err := zapcore.ParseLevel(cfg.Level)
	if err != nil {
		return fmt.Errorf("invalid log.level %q: %w", cfg.Level, err)
	}

	// 编码器配置：以生产配置为底，统一调整时间字段与可读性
	encCfg := zap.NewProductionEncoderConfig()
	encCfg.TimeKey = "ts"                                 // 时间字段名
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder        // ISO8601 本地时间，便于人工排查
	encCfg.EncodeLevel = zapcore.CapitalLevelEncoder      // 大写级别：INFO / ERROR
	encCfg.EncodeDuration = zapcore.MillisDurationEncoder // 耗时以毫秒为单位

	// 按配置选择编码器：console 适合开发期肉眼阅读，json 适合日志平台采集
	var encoder zapcore.Encoder
	if cfg.Encoding == "console" {
		encoder = zapcore.NewConsoleEncoder(encCfg)
	} else {
		encoder = zapcore.NewJSONEncoder(encCfg)
	}

	// 打开输出目标：支持 "stdout"、"stderr" 或文件路径（zap 内部会处理轮转所需接口）
	ws, _, err := zap.Open(cfg.OutputPath)
	if err != nil {
		return fmt.Errorf("open log output %q: %w", cfg.OutputPath, err)
	}

	// 组装 core：编码器 + 输出目标 + 级别过滤
	core := zapcore.NewCore(encoder, ws, level)
	// AddCaller       -> 日志带上文件名:行号，快速定位代码
	// AddStacktrace   -> error 及以上级别自动附带堆栈，线上排障关键
	log := zap.New(core, zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel))

	swap(log)
	return nil
}

// swap 原子替换全局实例；替换前先刷新旧实例的缓冲，保证日志不丢。
func swap(log *zap.Logger) {
	mu.Lock()
	defer mu.Unlock()
	if global != nil {
		_ = global.Sync()
	}
	global = log
	sugar = log.Sugar()
}

// L 返回强类型全局 logger（需要 zap.Field 结构化参数时使用）。
// 未初始化时返回 no-op logger，保证调用方无需判空即可安全使用。
func L() *zap.Logger {
	mu.RLock()
	defer mu.RUnlock()
	if global == nil {
		return zap.NewNop()
	}
	return global
}

// S 返回语法糖版全局 logger（kv 风格：Infow("msg", "k", "v")）。
// 未初始化时返回 no-op logger，保证调用方无需判空即可安全使用。
func S() *zap.SugaredLogger {
	mu.RLock()
	defer mu.RUnlock()
	if sugar == nil {
		return zap.NewNop().Sugar()
	}
	return sugar
}

// Sync 刷新并关闭日志缓冲区。
// 注意：stdout/stderr 不支持 fsync，zap 会返回特定错误，调用方可忽略；
// 本包的 Sync 透传该错误，由 main 决定是否忽略（当前为忽略）。
func Sync() error {
	mu.RLock()
	defer mu.RUnlock()
	if global == nil {
		return nil // 未初始化视为无需刷新
	}
	return global.Sync()
}
