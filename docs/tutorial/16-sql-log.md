# 第 16 章：SQL 日志与慢查询

> 本章目标：把 GORM 的 SQL 日志接入 Zap，让一次请求的 HTTP 日志与 SQL 日志通过 trace_id 串起来，并识别慢查询。

---

## 16.1 先看痛点

数据库出问题时，你通常只能看到：

```text
ERROR unexpected error {"trace_id":"abc","error":"..."}
```

但不知道是哪条 SQL、耗时多少、影响几行。GORM 默认日志是文本格式，也没有 trace_id。

本章写一个 GORM logger 适配器。

---

## 16.2 本章你将得到

`LOG_LEVEL=debug` 时：

```json
{"level":"DEBUG","msg":"gorm query","trace_id":"my-trace-1","elapsed_ms":1.112,"rows":1,"sql":"SELECT * FROM \"users\" WHERE id = $1"}
```

慢 SQL（>200ms）自动升为 warn：

```json
{"level":"WARN","msg":"gorm slow sql","trace_id":"...","elapsed_ms":312.4,"rows":0,"sql":"..."}
```

---

## 16.3 新建 `internal/database/gorm_logger.go`

```go
package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap/zapcore"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"go-example/internal/logger"
)

const defaultSlowThreshold = 200 * time.Millisecond

// zapLogger 是 gorm logger.Interface 的 zap 适配器。
type zapLogger struct {
	level         gormlogger.LogLevel
	slowThreshold time.Duration
}

func newZapLogger() *zapLogger {
	return &zapLogger{
		level:         gormlogger.Info,
		slowThreshold: defaultSlowThreshold,
	}
}

func (l *zapLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	cp := *l
	cp.level = level
	return &cp
}

func (l *zapLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	if l.level < gormlogger.Info {
		return
	}
	logger.FromContext(ctx).Info(format(msg, data))
}

func (l *zapLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	if l.level < gormlogger.Warn {
		return
	}
	logger.FromContext(ctx).Warn(format(msg, data))
}

func (l *zapLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	if l.level < gormlogger.Error {
		return
	}
	logger.FromContext(ctx).Error(format(msg, data))
}

// Trace 是 GORM 每条 SQL 执行后的回调。
func (l *zapLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	// Silent 模式完全静默：连 SQL 拼装都不做
	if l.level == gormlogger.Silent {
		return
	}

	log := logger.FromContext(ctx)
	core := log.Desugar().Core()

	// 先判断日志级别，再决定是否调用 fc 拼装 SQL
	elapsed := time.Since(begin)
	var (
		level zapcore.Level
		msg   string
	)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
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
		"elapsed_ms", float64(elapsed.Microseconds()) / 1000,
		"rows", rows,
		"sql", sql,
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
func format(msg string, data []interface{}) string {
	if len(data) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, data...)
}
```

---

## 16.4 接入 `database.Open`

```go
func Open(cfg config.DatabaseConfig) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(cfg.BuildDSN()), &gorm.Config{
		Logger: newZapLogger(), // SQL 日志走 zap
		SkipDefaultTransaction: true,
	})
	// ...
}
```

---

## 16.5 逐项解释

### 为什么 `Trace` 里用 `logger.FromContext(ctx)`

GORM 执行 SQL 时会带上查询的 context。这个 context 来自 `r.db.WithContext(ctx)`，而 `ctx` 是 handler 传下来的，里面已经有请求级 logger。

所以 SQL 日志自动带 `trace_id`，不需要手动传。

> 启动迁移、种子数据用的是 `context.Background()`，trace_id 为空，这是正常的。

### 为什么 `gormlogger.Info` 级别

`zapLogger.level` 固定为 `Info`，保证 GORM 会调用 `Trace`。实际日志是否输出，由 Zap 的全局级别决定：

- `LOG_LEVEL=debug`：看到所有 SQL；
- `LOG_LEVEL=info`：SQL debug 日志自动隐藏；
- 慢 SQL 是 warn，info 级别仍然可见。

这样不需要改代码就能切换。

### 四级分流

| 情况 | 级别 | 原因 |
|------|------|------|
| `ErrRecordNotFound` | debug | 正常业务分支（如查重未命中），不应污染告警 |
| 其他错误 | error | 真正的 SQL 失败 |
| 耗时 > 200ms | warn | 慢查询告警依据 |
| 正常 | debug | 开发期排查，生产隐藏 |

### `fc()` 为什么延迟调用

`fc` 返回 SQL 文本和影响行数。GORM 把它设计成函数，是为了在不需要输出时省掉字符串拼接开销——SQL 反格式化并不便宜。

所以 `Trace` 里先判断这条日志会不会被输出：

```go
if !core.Enabled(level) {
	return
}
sql, rows := fc()
```

生产 `LOG_LEVEL=info` 时，正常查询是 debug 级别，直接返回，`fc()` 一次都不会调用。

### `Info/Warn/Error` 的 `data` 是 printf 参数

GORM 这三个方法的签名虽然叫 `data ...interface{}`，但语义是 `fmt.Sprintf(msg, data...)` 的格式参数，不是 `k, v` 对。早期实现把它们直接传给 `Infow`，参数个数为奇数时会被 zap 当成缺失 key，字段语义完全错位。

正确做法是先用 `format` 格式化：

```go
func format(msg string, data []interface{}) string {
	if len(data) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, data...)
}
```

`len(data) == 0` 时原样返回，避免 msg 里的 `%` 被误当成格式动词。

### `LogMode(Silent)` 必须真正静默

`LogMode` 返回带新级别的副本，但只在 `Trace` 里存着不用是没意义的。现在：

- `Silent`：直接返回，连 SQL 都不拼；
- `Error` / `Warn` / `Info`：`Info/Warn/Error` 三个方法按级别过滤，`Trace` 再按 Zap 全局级别过滤。

---

## 16.6 运行验证

### 验证 1：debug 看 SQL

```bash
LOG_LEVEL=debug LOG_ENCODING=json go run ./cmd/server
```

另开终端：

```bash
curl -s -H 'X-Request-Id: sql-demo-1' localhost:8080/api/v1/users/1 > /dev/null
```

服务端日志应出现：

```json
{"level":"DEBUG","msg":"gorm query","trace_id":"sql-demo-1","elapsed_ms":1.112,"rows":1,"sql":"SELECT * FROM \"users\" WHERE id = $1"}
```

注意 `trace_id` 与请求头一致。

### 验证 2：info 隐藏 SQL

```bash
LOG_LEVEL=info go run ./cmd/server
```

再请求一次，正常 SQL 日志消失，只剩访问日志（第 17 章接入）。

### 验证 3：慢 SQL

临时把阈值改小：

```go
const defaultSlowThreshold = 1 * time.Millisecond
```

重启后请求，日志出现：

```json
{"level":"WARN","msg":"gorm slow sql","trace_id":"...","elapsed_ms":2.3,...}
```

验证完改回 200ms。

### 验证 4：查询失败

把数据库停掉再请求，日志出现 `gorm query error`，响应是 500。

---

## 16.7 常见坑

### 坑 1：忘了 `WithContext`

如果仓储查询没有 `WithContext(ctx)`，GORM 拿到的是 `context.Background()`，SQL 日志就没有 trace_id。

### 坑 2：把 `record not found` 记成 error

查重未命中是正常分支。记成 error 会污染告警，导致真正的错误被淹没。

### 坑 3：慢查询阈值写死

200ms 是经验值。不同业务差异很大，建议做成配置项，按接口设置不同阈值。

### 坑 4：SQL 日志泄露敏感参数

GORM 默认会输出带参数的 SQL。如果查询包含密码、身份证等，建议开启 `ParameterizedQueries`，只输出占位符。

```go
&gorm.Config{
	Logger: newZapLogger().LogMode(gormlogger.Info),
}
```

更彻底的做法是在适配器里配置 `ParameterizedQueries: true`。

### 坑 5：日志量过大

生产 `LOG_LEVEL=info` 时 SQL debug 不输出，只保留慢 SQL 和错误，日志量可控。不要在 生产开 debug。

---

## 16.8 练习

1. 把慢查询阈值改成配置项 `database.slow_threshold`。
2. 给 `Trace` 增加 `trace_id` 为空时的降级字段（如 `"trace_id": "-"`）。
3. 思考：如何统计“每个接口的平均 SQL 耗时”？需要哪些字段？

---

## 16.9 本章验收

- [ ] SQL 日志进入 Zap，格式统一；
- [ ] SQL 日志带 trace_id；
- [ ] debug 可见、info 隐藏；
- [ ] 慢 SQL 升为 warn；
- [ ] `record not found` 不污染 error。

下一章，我们把 CORS、访问日志、panic 恢复补齐。
