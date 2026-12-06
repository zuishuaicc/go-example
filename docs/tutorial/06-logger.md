# 第 06 章：Zap 结构化日志

> 本章目标：用 Zap 替换 `fmt`，支持 console/json 双格式、级别过滤、caller 与错误堆栈。

---

## 6.1 先看痛点

现在的日志是：

```go
fmt.Fprintf(os.Stderr, "load config failed: %v\n", err)
```

问题：

- 非结构化，日志平台无法按字段检索；
- 没有级别，无法区分 info/warn/error；
- 没有时间、文件名、行号，排障靠猜；
- 生产要 JSON，开发要可读，`fmt` 做不到切换。

本章建立统一的日志入口，后续所有包都通过 `logger.S()` 或 `logger.L()` 打日志。

---

## 6.2 本章你将得到

开发模式：

```text
2026-11-06T10:00:00.000+0800  INFO  server/main.go:30  application starting  {"app": "go-example", "env": "dev"}
```

生产模式：

```json
{"level":"INFO","ts":"2026-11-06T10:00:00.000+0800","caller":"server/main.go:30","msg":"application starting","app":"go-example","env":"dev"}
```

---

## 6.3 引入 Zap

```bash
go get go.uber.org/zap@v1.28.0
go mod tidy
```

---

## 6.4 日志封装：`internal/logger/logger.go`

新建文件：

```go
// Package logger 封装 zap 结构化日志。
package logger

import (
	"fmt"
	"sync"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"go-example/internal/config"
)

var (
	mu     sync.RWMutex
	global *zap.Logger
	sugar  *zap.SugaredLogger
)

// Init 根据配置初始化全局日志实例。
func Init(cfg config.LogConfig) error {
	level, err := zapcore.ParseLevel(cfg.Level)
	if err != nil {
		return fmt.Errorf("invalid log.level %q: %w", cfg.Level, err)
	}

	encCfg := zap.NewProductionEncoderConfig()
	encCfg.TimeKey = "ts"
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder
	encCfg.EncodeLevel = zapcore.CapitalLevelEncoder
	encCfg.EncodeDuration = zapcore.MillisDurationEncoder

	var encoder zapcore.Encoder
	if cfg.Encoding == "console" {
		encoder = zapcore.NewConsoleEncoder(encCfg)
	} else {
		encoder = zapcore.NewJSONEncoder(encCfg)
	}

	ws, _, err := zap.Open(cfg.OutputPath)
	if err != nil {
		return fmt.Errorf("open log output %q: %w", cfg.OutputPath, err)
	}

	core := zapcore.NewCore(encoder, ws, level)
	log := zap.New(core, zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel))

	swap(log)
	return nil
}

// swap 原子替换全局实例；替换前先 Sync 旧实例，避免日志丢失。
func swap(log *zap.Logger) {
	mu.Lock()
	defer mu.Unlock()
	if global != nil {
		_ = global.Sync()
	}
	global = log
	sugar = log.Sugar()
}

// L 返回强类型 logger。
func L() *zap.Logger {
	mu.RLock()
	defer mu.RUnlock()
	if global == nil {
		return zap.NewNop()
	}
	return global
}

// S 返回语法糖 logger（kv 风格）。
func S() *zap.SugaredLogger {
	mu.RLock()
	defer mu.RUnlock()
	if sugar == nil {
		return zap.NewNop().Sugar()
	}
	return sugar
}

// Sync 刷新日志缓冲区。
func Sync() error {
	mu.RLock()
	defer mu.RUnlock()
	if global == nil {
		return nil
	}
	return global.Sync()
}
```

### 关键设计

**1. 为什么同时暴露 `L()` 和 `S()`**

- `L()` 返回 `*zap.Logger`，适合需要 `zap.Field` 的场景，性能更好；
- `S()` 返回 `*zap.SugaredLogger`，支持 `Infow("msg", "k", "v")`，写起来更快。

两者指向同一个底层 core，写入同一份日志流。

**2. 未初始化时返回 no-op**

`zap.NewNop()` 不会 panic，调用方无需判空。测试里不初始化日志也能跑。

**3. 读写锁保护**

`Init` 可能被重复调用（测试），`swap` 先 Sync 旧实例再替换，保证不丢日志。

**4. `AddStacktrace(ErrorLevel)`**

error 及以上自动带堆栈，线上排障关键。info/debug 不带，避免日志膨胀。

---

## 6.5 改造 `main.go`

```go
package main

import (
	"flag"
	"fmt"
	"os"

	"go-example/internal/config"
	"go-example/internal/handler"
	"go-example/internal/logger"
	"go-example/internal/router"
)

func main() {
	var cfgPath string
	flag.StringVar(&cfgPath, "c", "configs/config.yaml", "配置文件路径")
	flag.Parse()

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config failed: %v\n", err)
		os.Exit(1)
	}

	if err := logger.Init(cfg.Log); err != nil {
		fmt.Fprintf(os.Stderr, "init logger failed: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = logger.Sync() }()

	health := handler.NewHealthHandler(cfg.App, handler.BuildInfo{
		Version: "dev",
	})
	engine := router.New(cfg, health)

	logger.S().Infow("application starting",
		"app", cfg.App.Name,
		"env", cfg.App.Env,
		"addr", cfg.HTTP.Addr,
	)

	if err := engine.Run(cfg.HTTP.Addr); err != nil {
		logger.S().Errorw("application exited with error", "error", err)
		os.Exit(1)
	}
}
```

注意：

- 配置加载失败时日志还没初始化，只能用 `fmt.Fprintf(os.Stderr, ...)`；
- `defer logger.Sync()` 保证退出前刷盘；
- 启动日志用结构化字段，不要拼字符串。

---

## 6.6 运行验证

### 验证 1：console 模式

```bash
LOG_ENCODING=console LOG_LEVEL=info go run ./cmd/server
```

预期：

```text
2026-...  INFO  server/main.go:...  application starting  {"app": "go-example", "env": "dev", "addr": ":8080"}
```

### 验证 2：json 模式

```bash
LOG_ENCODING=json LOG_LEVEL=info go run ./cmd/server
```

预期：

```json
{"level":"INFO","ts":"...","caller":"server/main.go:...","msg":"application starting","app":"go-example","env":"dev","addr":":8080"}
```

### 验证 3：级别过滤

```bash
LOG_LEVEL=error go run ./cmd/server
```

启动日志（INFO）不再出现。

### 验证 4：错误堆栈

临时在 `main` 里加：

```go
logger.S().Errorw("test error", "error", fmt.Errorf("boom"))
```

预期 JSON/console 中出现 `stacktrace` 字段。

---

## 6.7 常见坑

### 坑 1：`zap.Open("stdout")` 与文件路径

`zap.Open` 支持 `stdout`、`stderr` 和文件路径。写文件时注意目录要存在，否则 `Init` 返回错误。

### 坑 2：忘记 `Sync`

进程退出前不 Sync，缓冲区日志可能丢失。`main` 里用 `defer` 是标准做法。

### 坑 3：在热路径拼接字符串

不要写：

```go
logger.S().Info("user " + name + " created")
```

应该：

```go
logger.S().Infow("user created", "name", name)
```

后者是结构化字段，日志平台可检索。

### 坑 4：重复初始化

测试中多次调用 `Init` 会替换全局实例。本实现是安全的，但测试之间最好显式重置，避免日志串台。

---

## 6.8 练习

1. 增加一个 `logger.With(kv ...any)` 辅助函数，返回带固定字段的 SugaredLogger。
2. 把日志输出到 `logs/app.log`，验证文件内容。
3. 思考：为什么 `Sync` 的错误在 `main` 里被忽略？什么情况下不能忽略？

---

## 6.9 本章验收

- [ ] `LOG_ENCODING=console/json` 能切换格式；
- [ ] `LOG_LEVEL` 能过滤级别；
- [ ] 启动日志带 caller 与结构化字段；
- [ ] error 日志带堆栈。

下一章，我们让日志自动携带 `trace_id`，把一次请求的所有日志串起来。
