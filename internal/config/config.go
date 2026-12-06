// Package config 负责应用配置的加载、默认值填充与合法性校验。
//
// 配置来源与优先级（从低到高）：
//
//  1. 内置默认值（setDefaults 注册，保证缺配置也能启动）；
//  2. 配置文件（configs/config.yaml，可按 dev/test/prod 维护多份）；
//  3. 环境变量（12-factor 规范，容器 / K8s 部署时推荐）。
//
// 环境变量命名规则：配置 key 中的 "." 替换为 "_" 并整体大写，例如：
//
//	http.addr             -> HTTP_ADDR
//	log.level             -> LOG_LEVEL
//	http.shutdown_timeout -> HTTP_SHUTDOWN_TIMEOUT
//
// 使用示例：
//
//	HTTP_ADDR=:9090 LOG_LEVEL=debug ./server -c configs/config.yaml
package config

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config 应用总配置，是配置文件顶层结构的映射。
type Config struct {
	App      AppConfig      `mapstructure:"app"`      // 应用基础信息（app.*）
	Log      LogConfig      `mapstructure:"log"`      // 日志配置（log.*）
	HTTP     HTTPConfig     `mapstructure:"http"`     // HTTP 服务配置（http.*）
	Database DatabaseConfig `mapstructure:"database"` // PostgreSQL 数据库配置（database.*）
}

// AppConfig 应用基础信息，用于日志、探针与多环境区分。
type AppConfig struct {
	Name string `mapstructure:"name"` // 应用名称，出现在日志与 /healthz 响应中
	Env  string `mapstructure:"env"`  // 运行环境：dev / test / prod，决定 gin 运行模式等
}

// LogConfig 日志配置，对应 internal/logger 的初始化参数。
type LogConfig struct {
	Level      string `mapstructure:"level"`       // 日志级别：debug / info / warn / error
	Encoding   string `mapstructure:"encoding"`    // 输出格式：json（生产）/ console（开发）
	OutputPath string `mapstructure:"output_path"` // 输出目标：stdout / stderr / 文件路径
}

// HTTPConfig HTTP 服务配置。
// 超时参数用于防御慢连接 / 慢攻击（Slowloris），生产环境务必保留非零值。
type HTTPConfig struct {
	Addr              string        `mapstructure:"addr"`                // 监听地址，如 ":8080"
	ReadHeaderTimeout time.Duration `mapstructure:"read_header_timeout"` // 读取请求头超时
	WriteTimeout      time.Duration `mapstructure:"write_timeout"`       // 写响应超时
	IdleTimeout       time.Duration `mapstructure:"idle_timeout"`        // keep-alive 空闲超时
	ShutdownTimeout   time.Duration `mapstructure:"shutdown_timeout"`    // 优雅退出排空在途请求的最长等待
	TrustedProxies    []string      `mapstructure:"trusted_proxies"`     // 可信代理 CIDR 列表，空表示不信任任何代理头
	CORSAllowOrigins  []string      `mapstructure:"cors_allow_origins"`  // CORS 允许来源，["*"] 或空表示全部放行
}

// IsProd 判断当前是否为生产环境（prod 与 production 均视为生产）。
// 生产环境会关闭 gin 调试日志，降低开销、避免泄露路由细节。
func (c *Config) IsProd() bool {
	return c.App.Env == "prod" || c.App.Env == "production"
}

// DatabaseConfig PostgreSQL 数据库配置。
// 提供两种连接方式（二选一）：
//   - DSN 非空：直接使用完整连接串（云 RDS / 复杂参数场景推荐）；
//   - DSN 为空：由下方分段字段拼装，本地与容器部署更直观。
type DatabaseConfig struct {
	DSN             string        `mapstructure:"dsn"`                // 完整 DSN，如 postgres://user:pass@host:5432/db?sslmode=require
	Host            string        `mapstructure:"host"`               // 数据库主机
	Port            int           `mapstructure:"port"`               // 数据库端口，默认 5432
	User            string        `mapstructure:"user"`               // 用户名
	Password        string        `mapstructure:"password"`           // 密码（建议用环境变量 DATABASE_PASSWORD 覆盖，不落盘）
	DBName          string        `mapstructure:"dbname"`             // 库名
	SSLMode         string        `mapstructure:"sslmode"`            // SSL 模式：disable / require / verify-full
	MaxOpenConns    int           `mapstructure:"max_open_conns"`     // 连接池最大连接数（0 表示不限制，不推荐）
	MaxIdleConns    int           `mapstructure:"max_idle_conns"`     // 最大空闲连接数（低于 max_open，减少握手开销）
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`  // 连接最大存活时间，防止被中间设备断连
	ConnMaxIdleTime time.Duration `mapstructure:"conn_max_idle_time"` // 空闲连接回收时间
}

// BuildDSN 生成 PostgreSQL 连接串。
// 分段字段使用 libpq 关键字/值格式，pgx 与 GORM 均原生支持。
// 注意：密码含空格或特殊字符时，请改用完整 DSN 字段并按 URL 规则转义。
func (c DatabaseConfig) BuildDSN() string {
	if c.DSN != "" {
		return c.DSN // 完整 DSN 优先，分段字段全部忽略
	}
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		c.Host, c.Port, c.User, c.Password, c.DBName, c.SSLMode,
	)
}

// Load 加载配置。
//
// 参数 path 为配置文件路径；传空字符串则只使用默认值 + 环境变量
// （容器场景可完全不依赖文件）。
// 返回前会执行 validate，保证拿到的配置一定可用。
func Load(path string) (*Config, error) {
	// 使用独立实例而非 viper 全局对象，避免测试间及多模块间的配置污染
	v := viper.New()

	// 先注册默认值：viper 只能解析"已知 key"，
	// 注册默认值后即使配置文件缺失，环境变量覆盖也能生效
	setDefaults(v)

	// 开启环境变量自动覆盖，并把 key 中的 "." 映射为 "_"
	// 使得 http.addr 可被环境变量 HTTP_ADDR 覆盖
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	// 读取配置文件（可选）
	if path != "" {
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("read config %q: %w", path, err)
		}
	}

	// 按 mapstructure 标签映射到结构体；time.Duration 由 viper 内置钩子完成字符串转换
	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}

	// 业务合法性校验，避免带着非法配置启动
	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// setDefaults 注册全部配置项的内置默认值。
// 注意：这些默认值同时是"已知 key"清单，缺文件时仅用环境变量也能正常解析。
func setDefaults(v *viper.Viper) {
	// 应用基础信息
	v.SetDefault("app.name", "go-example")
	v.SetDefault("app.env", "dev")

	// 日志默认面向开发：info 级别、控制台格式、标准输出
	v.SetDefault("log.level", "info")
	v.SetDefault("log.encoding", "console")
	v.SetDefault("log.output_path", "stdout")

	// HTTP 服务默认参数（生产建议按压测结果调整）
	v.SetDefault("http.addr", ":8080")
	v.SetDefault("http.read_header_timeout", 5*time.Second)
	v.SetDefault("http.write_timeout", 10*time.Second)
	v.SetDefault("http.idle_timeout", 60*time.Second)
	v.SetDefault("http.shutdown_timeout", 10*time.Second)
	v.SetDefault("http.trusted_proxies", []string{})       // 默认不信任任何代理
	v.SetDefault("http.cors_allow_origins", []string{"*"}) // 默认放行全部跨域来源

	// PostgreSQL 默认连接本地容器（与 compose.yaml 保持一致）
	v.SetDefault("database.dsn", "")
	v.SetDefault("database.host", "127.0.0.1")
	v.SetDefault("database.port", 5432)
	v.SetDefault("database.user", "postgres")
	v.SetDefault("database.password", "postgres")
	v.SetDefault("database.dbname", "go_example")
	v.SetDefault("database.sslmode", "disable") // 本地/容器内免 SSL；生产建议 require
	// 连接池默认值：控制并发连接上限，避免耗尽 PostgreSQL 的 max_connections
	v.SetDefault("database.max_open_conns", 20)
	v.SetDefault("database.max_idle_conns", 10)
	v.SetDefault("database.conn_max_lifetime", 30*time.Minute)
	v.SetDefault("database.conn_max_idle_time", 5*time.Minute)
}

// normalize 统一大小写与首尾空格，避免 "PROD "、"JSON" 这类配置被判为非法。
func (c *Config) normalize() {
	c.App.Name = strings.TrimSpace(c.App.Name)
	c.App.Env = strings.ToLower(strings.TrimSpace(c.App.Env))
	c.Log.Level = strings.ToLower(strings.TrimSpace(c.Log.Level))
	c.Log.Encoding = strings.ToLower(strings.TrimSpace(c.Log.Encoding))
	c.Log.OutputPath = strings.TrimSpace(c.Log.OutputPath)
	c.HTTP.Addr = strings.TrimSpace(c.HTTP.Addr)
	c.Database.SSLMode = strings.ToLower(strings.TrimSpace(c.Database.SSLMode))
	for i := range c.HTTP.CORSAllowOrigins {
		c.HTTP.CORSAllowOrigins[i] = strings.TrimSpace(c.HTTP.CORSAllowOrigins[i])
	}
	for i := range c.HTTP.TrustedProxies {
		c.HTTP.TrustedProxies[i] = strings.TrimSpace(c.HTTP.TrustedProxies[i])
	}
}

// validate 校验关键配置项，任何非法值都在启动阶段直接报错（快速失败）。
func validate(cfg *Config) error {
	cfg.normalize()

	if cfg.App.Name == "" {
		return fmt.Errorf("app.name must not be empty")
	}
	// 运行环境必须是约定值之一
	switch cfg.App.Env {
	case "dev", "test", "prod", "production":
	default:
		return fmt.Errorf("invalid app.env %q: must be dev/test/prod", cfg.App.Env)
	}

	// 日志配置：级别与编码在初始化前就校验，避免运行到一半才发现配置错误
	switch cfg.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid log.level %q: must be debug/info/warn/error", cfg.Log.Level)
	}
	switch cfg.Log.Encoding {
	case "json", "console":
	default:
		return fmt.Errorf("invalid log.encoding %q: must be json/console", cfg.Log.Encoding)
	}
	if cfg.Log.OutputPath == "" {
		return fmt.Errorf("log.output_path must not be empty")
	}

	// HTTP 超时：零值会关闭保护，生产环境必须显式设置正数
	if cfg.HTTP.Addr == "" {
		return fmt.Errorf("http.addr must not be empty")
	}
	if cfg.HTTP.ReadHeaderTimeout <= 0 {
		return fmt.Errorf("http.read_header_timeout must be > 0")
	}
	if cfg.HTTP.WriteTimeout <= 0 {
		return fmt.Errorf("http.write_timeout must be > 0")
	}
	if cfg.HTTP.IdleTimeout <= 0 {
		return fmt.Errorf("http.idle_timeout must be > 0")
	}
	if cfg.HTTP.ShutdownTimeout <= 0 {
		return fmt.Errorf("http.shutdown_timeout must be > 0")
	}
	for _, origin := range cfg.HTTP.CORSAllowOrigins {
		if origin == "" {
			return fmt.Errorf("http.cors_allow_origins contains an empty entry")
		}
	}
	for _, proxy := range cfg.HTTP.TrustedProxies {
		if !validProxy(proxy) {
			return fmt.Errorf("http.trusted_proxies contains invalid IP/CIDR %q", proxy)
		}
	}

	// 数据库校验：使用完整 DSN 时跳过分段字段检查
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
		switch cfg.Database.SSLMode {
		case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		default:
			return fmt.Errorf("invalid database.sslmode %q", cfg.Database.SSLMode)
		}
	}
	if cfg.Database.MaxOpenConns <= 0 {
		return fmt.Errorf("database.max_open_conns must be > 0")
	}
	if cfg.Database.MaxIdleConns < 0 || cfg.Database.MaxIdleConns > cfg.Database.MaxOpenConns {
		return fmt.Errorf("database.max_idle_conns must be between 0 and max_open_conns")
	}
	if cfg.Database.ConnMaxLifetime < 0 {
		return fmt.Errorf("database.conn_max_lifetime must be >= 0")
	}
	if cfg.Database.ConnMaxIdleTime < 0 {
		return fmt.Errorf("database.conn_max_idle_time must be >= 0")
	}
	return nil
}

// validProxy 校验可信代理条目：支持单个 IP 或 CIDR，拒绝空值和非法写法。
func validProxy(s string) bool {
	if s == "" {
		return false
	}
	if net.ParseIP(s) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(s)
	return err == nil
}
