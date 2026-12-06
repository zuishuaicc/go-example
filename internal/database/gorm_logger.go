package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap/zapcore"
	"gorm.io/gorm"
	// 与本项目的 internal/logger 同名，用别名区分：
	// gormlogger 为 GORM 的日志接口，logger 为本项目的 zap 封装
	gormlogger "gorm.io/gorm/logger"

	"go-example/internal/logger"
)

// defaultSlowThreshold 慢 SQL 阈值：超过该耗时的查询升级为 warn 级别，
// 可在日志平台按 warn + "gorm slow sql" 配置慢查询告警。
const defaultSlowThreshold = 200 * time.Millisecond

// zapLogger 是 gorm logger.Interface 的 zap 适配器。
//
// 价值：
//   - SQL 日志与业务日志写入同一流（同一格式、同一输出目标）；
//   - Trace 中使用 logger.FromContext(ctx)，SQL 日志自动携带 trace_id，
//     一次请求的 HTTP 日志与 SQL 日志可完整串联；
//   - 分级输出：正常查询 debug、慢查询 warn、失败 error。
type zapLogger struct {
	level         gormlogger.LogLevel // gorm 侧日志级别（Silent 时完全静默）
	slowThreshold time.Duration       // 慢 SQL 阈值
}

// newZapLogger 构造适配器。
// gorm 级别固定为 Info（保证 Trace 被调用），实际可见性由 zap 全局级别控制
// （如 log.level=info 时 SQL debug 日志自动隐藏，无需改此处）。
func newZapLogger() *zapLogger {
	return &zapLogger{
		level:         gormlogger.Info,
		slowThreshold: defaultSlowThreshold,
	}
}

// LogMode 返回设置新级别后的副本（gorm 的调用约定：不可修改原实例）。
// 注意返回类型是 gormlogger.Interface（接口约定），不能写成 LogLevel。
func (l *zapLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	cp := *l
	cp.level = level
	return &cp
}

// Info 输出 gorm 的信息级日志（连接建立、迁移进度等）。
// gorm 传入的 data 是 fmt 风格参数，不是 key-value 对，必须用 Sprintf 格式化。
func (l *zapLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	if l.level < gormlogger.Info {
		return
	}
	logger.FromContext(ctx).Info(format(msg, data))
}

// Warn 输出 gorm 的警告级日志。
func (l *zapLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	if l.level < gormlogger.Warn {
		return
	}
	logger.FromContext(ctx).Warn(format(msg, data))
}

// Error 输出 gorm 的错误级日志（含底层驱动错误）。
func (l *zapLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	if l.level < gormlogger.Error {
		return
	}
	logger.FromContext(ctx).Error(format(msg, data))
}

// Trace 是 gorm 每条 SQL 执行后必经的回调：
//
//   - err != nil        -> error 级，SQL 与错误一并落日志；
//   - 耗时 > slowThreshold -> warn 级，慢查询告警的依据；
//   - 其余              -> debug 级，开发期开启 log.level=debug 即可看到全部 SQL。
//
// 参数说明：
//   - begin：SQL 执行起始时刻；
//   - fc：延迟取值函数，返回 (SQL 文本, 影响行数)；
//   - err：SQL 执行错误，nil 表示成功。
func (l *zapLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	// Silent 模式完全静默：连 SQL 拼装都不做
	if l.level == gormlogger.Silent {
		return
	}

	log := logger.FromContext(ctx)
	core := log.Desugar().Core()

	// 先判断这条日志会不会被输出，再决定是否调用 fc 拼装 SQL。
	// fc 内部通常要做 SQL 反格式化，开销不小，过滤级别下不应白做。
	elapsed := time.Since(begin)
	var (
		level zapcore.Level
		msg   string
	)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		// "查无记录"是正常业务分支（如创建用户时邮箱查重未命中），
		// 降为 debug：避免把预期行为记成 error 污染告警规则
		level, msg = zapcore.DebugLevel, "gorm record not found"
	case err != nil:
		level, msg = zapcore.ErrorLevel, "gorm query error"
	case elapsed > l.slowThreshold:
		level, msg = zapcore.WarnLevel, "gorm slow sql"
	default:
		level, msg = zapcore.DebugLevel, "gorm query"
	}
	if !core.Enabled(level) {
		return
	}

	sql, rows := fc()
	fields := []interface{}{
		"elapsed_ms", float64(elapsed.Microseconds()) / 1000, // 保留三位小数的毫秒
		"rows", rows, // 影响/返回行数
		"sql", sql, // SQL 原文（ParameterizedQueries 开启时为参数化形式）
	}

	switch level {
	case zapcore.ErrorLevel:
		log.Errorw(msg, append(fields, "error", err)...)
	case zapcore.WarnLevel:
		log.Warnw(msg, fields...)
	default:
		log.Debugw(msg, fields...)
	}
}

// format 按 gorm 的约定处理 printf 风格参数。
// data 为空时原样返回 msg，避免 msg 中的 % 被误当作格式动词。
func format(msg string, data []interface{}) string {
	if len(data) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, data...)
}
