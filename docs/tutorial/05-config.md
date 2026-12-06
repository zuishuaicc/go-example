# 第 05 章：Viper 配置管理

> 本章目标：把端口、环境、数据库参数从代码里抽出来，建立“默认值 < 配置文件 < 环境变量”的配置体系。

---

## 5.1 先看痛点

现在端口写死在 `engine.Run(":8080")`，环境写死为 `"dev"`。上线时会遇到：

- 测试环境要连测试库，生产要连生产库，不能改代码重编译；
- 容器里通常通过环境变量注入密码，不能把密码打进镜像；
- 某个配置漏了，服务启动到一半才报错，排查成本高。

本章用 Viper 解决这三个问题。

---

## 5.2 本章你将得到

```bash
# 默认配置
go run ./cmd/server

# 环境变量覆盖端口与日志级别
HTTP_ADDR=:9090 LOG_LEVEL=debug go run ./cmd/server

# 数据库密码只走环境变量
DATABASE_PASSWORD=secret go run ./cmd/server
```

启动失败时，会在启动阶段直接报错，而不是运行到一半才崩。

---

## 5.3 引入 Viper

```bash
go get github.com/spf13/viper@v1.21.0
go mod tidy
```

---

## 5.4 配置结构：`internal/config/config.go`

新建文件：

```go
// Package config 负责应用配置的加载、默认值填充与合法性校验。
package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config 应用总配置，是配置文件顶层结构的映射。
type Config struct {
	App      AppConfig      `mapstructure:"app"`
	Log      LogConfig      `mapstructure:"log"`
	HTTP     HTTPConfig     `mapstructure:"http"`
	Database DatabaseConfig `mapstructure:"database"`
}

type AppConfig struct {
	Name string `mapstructure:"name"`
	Env  string `mapstructure:"env"`
}

type LogConfig struct {
	Level      string `mapstructure:"level"`
	Encoding   string `mapstructure:"encoding"`
	OutputPath string `mapstructure:"output_path"`
}

type HTTPConfig struct {
	Addr              string        `mapstructure:"addr"`
	ReadHeaderTimeout time.Duration `mapstructure:"read_header_timeout"`
	WriteTimeout      time.Duration `mapstructure:"write_timeout"`
	IdleTimeout       time.Duration `mapstructure:"idle_timeout"`
	ShutdownTimeout   time.Duration `mapstructure:"shutdown_timeout"`
	TrustedProxies    []string      `mapstructure:"trusted_proxies"`
	CORSAllowOrigins  []string      `mapstructure:"cors_allow_origins"`
}

func (c *Config) IsProd() bool {
	return c.App.Env == "prod" || c.App.Env == "production"
}

type DatabaseConfig struct {
	DSN             string        `mapstructure:"dsn"`
	Host            string        `mapstructure:"host"`
	Port            int           `mapstructure:"port"`
	User            string        `mapstructure:"user"`
	Password        string        `mapstructure:"password"`
	DBName          string        `mapstructure:"dbname"`
	SSLMode         string        `mapstructure:"sslmode"`
	MaxOpenConns    int           `mapstructure:"max_open_conns"`
	MaxIdleConns    int           `mapstructure:"max_idle_conns"`
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`
	ConnMaxIdleTime time.Duration `mapstructure:"conn_max_idle_time"`
}

// BuildDSN 生成 PostgreSQL 连接串。
func (c DatabaseConfig) BuildDSN() string {
	if c.DSN != "" {
		return c.DSN
	}
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		c.Host, c.Port, c.User, c.Password, c.DBName, c.SSLMode,
	)
}

// Load 加载配置：默认值 < 配置文件 < 环境变量。
func Load(path string) (*Config, error) {
	v := viper.New()

	setDefaults(v)

	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	if path != "" {
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("read config %q: %w", path, err)
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}

	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func setDefaults(v *viper.Viper) {
	v.SetDefault("app.name", "go-example")
	v.SetDefault("app.env", "dev")

	v.SetDefault("log.level", "info")
	v.SetDefault("log.encoding", "console")
	v.SetDefault("log.output_path", "stdout")

	v.SetDefault("http.addr", ":8080")
	v.SetDefault("http.read_header_timeout", 5*time.Second)
	v.SetDefault("http.write_timeout", 10*time.Second)
	v.SetDefault("http.idle_timeout", 60*time.Second)
	v.SetDefault("http.shutdown_timeout", 10*time.Second)
	v.SetDefault("http.trusted_proxies", []string{})
	v.SetDefault("http.cors_allow_origins", []string{"*"})

	v.SetDefault("database.dsn", "")
	v.SetDefault("database.host", "127.0.0.1")
	v.SetDefault("database.port", 5432)
	v.SetDefault("database.user", "postgres")
	v.SetDefault("database.password", "postgres")
	v.SetDefault("database.dbname", "go_example")
	v.SetDefault("database.sslmode", "disable")
	v.SetDefault("database.max_open_conns", 20)
	v.SetDefault("database.max_idle_conns", 10)
	v.SetDefault("database.conn_max_lifetime", 30*time.Minute)
	v.SetDefault("database.conn_max_idle_time", 5*time.Minute)
}

func validate(cfg *Config) error {
	switch cfg.App.Env {
	case "dev", "test", "prod", "production":
	default:
		return fmt.Errorf("invalid app.env %q: must be dev/test/prod", cfg.App.Env)
	}
	if cfg.HTTP.Addr == "" {
		return fmt.Errorf("http.addr must not be empty")
	}
	if cfg.Database.DSN == "" {
		if cfg.Database.DBName == "" {
			return fmt.Errorf("database.dbname must not be empty (or set database.dsn)")
		}
		if cfg.Database.Host == "" {
			return fmt.Errorf("database.host must not be empty (or set database.dsn)")
		}
		if cfg.Database.Port <= 0 || cfg.Database.Port > 65535 {
			return fmt.Errorf("database.port %d out of range 1-65535", cfg.Database.Port)
		}
	}
	return nil
}
```

### 三个关键点

**1. `viper.New()` 而不是全局 `viper`**

全局对象会在测试之间互相污染。独立实例更安全。

**2. 先 `SetDefault` 再 `AutomaticEnv`**

Viper 只能解析“已知 key”。注册默认值后，即使没有配置文件，`DATABASE_PASSWORD` 这类环境变量也能生效。

**3. 环境变量命名规则**

配置 key 的 `.` 换成 `_` 并大写：

| 配置 key | 环境变量 |
|----------|----------|
| `http.addr` | `HTTP_ADDR` |
| `log.level` | `LOG_LEVEL` |
| `database.password` | `DATABASE_PASSWORD` |
| `http.shutdown_timeout` | `HTTP_SHUTDOWN_TIMEOUT` |

### 生产级 `validate` 的完整规则

本章代码里的 `validate` 只覆盖最关键的几项，方便先跑通。仓库最终版本会在启动阶段做更完整的校验，任何一条不满足都直接退出：

| 分组 | 校验规则 |
|------|----------|
| `app` | `name` 非空；`env` ∈ `dev/test/prod/production` |
| `log` | `level` ∈ `debug/info/warn/error`；`encoding` ∈ `json/console`；`output_path` 非空 |
| `http` | `addr` 非空；四个超时参数都 > 0；CORS 来源不能有空串；`trusted_proxies` 必须是合法 IP 或 CIDR |
| `database` | `dsn` 为空时 `dbname/host` 非空、`port` 在 1~65535、`sslmode` 合法；`max_open_conns > 0`；`0 <= max_idle_conns <= max_open_conns`；两个连接生命周期参数 >= 0 |

校验前还会先做 `normalize`：`TrimSpace` + 对 `env/level/encoding/sslmode` 转小写，避免 `"PROD "`、`"JSON"` 这类写法被误判。

对应测试在 `internal/config/config_test.go`，用表驱动覆盖每个失败分支：

```bash
go test ./internal/config -v
```

> 这就是“配置即契约”：配置错误在启动时暴露，而不是运行到一半才发现日志级别拼错。

---

## 5.5 配置文件：`configs/config.yaml`

新建文件：

```yaml
app:
  name: go-example
  env: dev

log:
  level: info
  encoding: console
  output_path: stdout

http:
  addr: ":8080"
  read_header_timeout: 5s
  write_timeout: 10s
  idle_timeout: 60s
  shutdown_timeout: 10s
  trusted_proxies: []
  cors_allow_origins:
    - "*"

database:
  dsn: ""
  host: 127.0.0.1
  port: 5432
  user: postgres
  # 教程环境用 postgres；生产请用 DATABASE_PASSWORD 环境变量覆盖，不要把密码写进文件
  password: "postgres"
  dbname: go_example
  sslmode: disable
  max_open_conns: 20
  max_idle_conns: 10
  conn_max_lifetime: 30m
  conn_max_idle_time: 5m
```

> 如果你本机的 PostgreSQL 密码不同，改这里或设置 `DATABASE_PASSWORD`。**不要把生产密码提交到 git。**

---

## 5.6 改造健康检查

`internal/handler/health.go` 的构造函数改为接收 `config.AppConfig`：

```go
import "go-example/internal/config"

type HealthHandler struct {
	app   config.AppConfig
	build BuildInfo
	start time.Time
}

func NewHealthHandler(app config.AppConfig, build BuildInfo) *HealthHandler {
	return &HealthHandler{app: app, build: build, start: time.Now()}
}

func (h *HealthHandler) Healthz(c *gin.Context) {
	response.OK(c, gin.H{
		"status":         "up",
		"app":            h.app.Name,
		"env":            h.app.Env,
		"version":        h.build.Version,
		"git_commit":     h.build.GitCommit,
		"build_time":     h.build.BuildTime,
		"uptime_seconds": int64(time.Since(h.start).Seconds()),
	})
}
```

---

## 5.7 改造路由

`internal/router/router.go` 的 `New` 增加配置参数：

```go
import (
	"github.com/gin-gonic/gin"

	"go-example/internal/config"
	"go-example/internal/errno"
	"go-example/internal/handler"
	"go-example/internal/response"
)

func New(cfg *config.Config, health *handler.HealthHandler) *gin.Engine {
	// 1. 运行模式
	if cfg.IsProd() {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.DebugMode)
	}

	// 2. 引擎与可信代理
	engine := gin.New()
	_ = engine.SetTrustedProxies(cfg.HTTP.TrustedProxies)

	// 3. 中间件后续章节再注册

	engine.GET("/healthz", health.Healthz)
	engine.GET("/readyz", health.Readyz)

	v1 := engine.Group("/api/v1")
	{
		_ = v1
	}

	engine.HandleMethodNotAllowed = true
	engine.NoRoute(func(c *gin.Context) {
		response.FailWithData(c, errno.ErrNotFound, map[string]string{
			"path": c.Request.URL.Path,
		})
	})
	engine.NoMethod(func(c *gin.Context) {
		response.FailWithData(c, errno.ErrMethodNotAllowed, map[string]string{
			"method": c.Request.Method,
			"path":   c.Request.URL.Path,
		})
	})

	return engine
}
```

---

## 5.8 改造 `main.go`

```go
package main

import (
	"flag"
	"fmt"
	"os"

	"go-example/internal/config"
	"go-example/internal/handler"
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

	health := handler.NewHealthHandler(cfg.App, handler.BuildInfo{
		Version: "dev",
	})

	engine := router.New(cfg, health)

	if err := engine.Run(cfg.HTTP.Addr); err != nil {
		fmt.Fprintf(os.Stderr, "server exited: %v\n", err)
		os.Exit(1)
	}
}
```

---

## 5.9 运行验证

### 验证 1：默认配置

```bash
go run ./cmd/server
curl -s localhost:8080/healthz | jq
```

预期包含：

```json
{"code":0,"message":"success","data":{"app":"go-example","env":"dev","status":"up",...}}
```

### 验证 2：环境变量覆盖

```bash
HTTP_ADDR=:9090 APP_ENV=prod go run ./cmd/server
curl -s localhost:9090/healthz | jq
```

预期 `env` 变成 `prod`，端口变成 9090。

### 验证 3：非法配置快速失败

```bash
APP_ENV=staging go run ./cmd/server
```

预期：

```text
load config failed: invalid app.env "staging": must be dev/test/prod
```

进程直接退出，不会带着非法配置启动。

### 验证 4：配置文件不存在

```bash
go run ./cmd/server -c configs/nope.yaml
```

预期报错 `read config ... no such file or directory`。

---

## 5.10 常见坑

### 坑 1：环境变量没生效

检查 key 是否在 `setDefaults` 里注册过。Viper 对未知 key 的环境变量不会自动识别。

### 坑 2：`time.Duration` 解析失败

配置文件写 `5s`，结构体是 `time.Duration`。Viper 默认带 `StringToTimeDurationHookFunc`，能正确解析。如果你自己换成 `mapstructure` 解码，记得手动加 hook。

### 坑 3：密码进了 git

`configs/config.yaml` 只放本地开发密码。生产用环境变量或密钥管理服务。可以加一个 `configs/config.example.yaml` 放模板。

### 坑 4：`ReadInConfig` 找不到文件

`SetConfigFile` 是精确路径，不会自动搜索。容器里工作目录变化时，注意 `-c` 参数要指向正确位置。

---

## 5.11 练习

1. 增加 `app.version` 配置项，并让 `/healthz` 优先使用它。
2. 给 `validate` 增加 `log.encoding` 合法性校验，并在 `internal/config/config_test.go` 补一条表驱动用例。
3. 把 `configs/config.yaml` 复制一份 `configs/config.prod.yaml`，用 `-c` 切换，观察差异。

---

## 5.12 本章验收

- [ ] 默认配置能启动；
- [ ] `HTTP_ADDR`、`APP_ENV` 能覆盖配置文件；
- [ ] 非法配置启动即失败；
- [ ] 非法日志级别、超时、连接池参数也会启动即失败；
- [ ] `go test ./internal/config` 通过；
- [ ] 你能解释三层优先级。

下一章，我们接入 Zap，让日志从 `fmt.Printf` 升级为结构化输出。
