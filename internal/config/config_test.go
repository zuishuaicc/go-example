package config

import (
	"strings"
	"testing"
	"time"
)

// TestLoadDefaults 验证"零配置也能启动"：
// 不读文件、不设环境变量时，默认值必须完整且通过校验。
func TestLoadDefaults(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if cfg.App.Name == "" || cfg.App.Env != "dev" {
		t.Fatalf("unexpected app config: %+v", cfg.App)
	}
	if cfg.HTTP.Addr != ":8080" {
		t.Fatalf("http.addr = %q, want :8080", cfg.HTTP.Addr)
	}
	if cfg.Database.Port != 5432 || cfg.Database.MaxOpenConns <= 0 {
		t.Fatalf("unexpected database defaults: %+v", cfg.Database)
	}
}

// TestLoadEnvOverride 验证环境变量优先级高于默认值，且大小写/空格会被归一化。
func TestLoadEnvOverride(t *testing.T) {
	t.Setenv("APP_ENV", " PROD ")
	t.Setenv("HTTP_ADDR", " :9090 ")
	t.Setenv("LOG_LEVEL", " DEBUG ")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load with env: %v", err)
	}
	if !cfg.IsProd() {
		t.Fatalf("app.env = %q, want normalized prod", cfg.App.Env)
	}
	if cfg.HTTP.Addr != ":9090" {
		t.Fatalf("http.addr = %q, want :9090", cfg.HTTP.Addr)
	}
	if cfg.Log.Level != "debug" {
		t.Fatalf("log.level = %q, want debug", cfg.Log.Level)
	}
}

// TestValidateRejects 覆盖启动期快速失败的关键分支。
// 每个用例都从一份合法默认配置出发，只改一个字段，确保失败原因可定位。
func TestValidateRejects(t *testing.T) {
	base, err := Load("")
	if err != nil {
		t.Fatalf("load base config: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{
			name:   "empty app name",
			mutate: func(c *Config) { c.App.Name = "  " },
			want:   "app.name",
		},
		{
			name:   "invalid env",
			mutate: func(c *Config) { c.App.Env = "staging" },
			want:   "app.env",
		},
		{
			name:   "invalid log level",
			mutate: func(c *Config) { c.Log.Level = "trace" },
			want:   "log.level",
		},
		{
			name:   "invalid log encoding",
			mutate: func(c *Config) { c.Log.Encoding = "xml" },
			want:   "log.encoding",
		},
		{
			name:   "zero read header timeout",
			mutate: func(c *Config) { c.HTTP.ReadHeaderTimeout = 0 },
			want:   "read_header_timeout",
		},
		{
			name:   "zero shutdown timeout",
			mutate: func(c *Config) { c.HTTP.ShutdownTimeout = 0 },
			want:   "shutdown_timeout",
		},
		{
			name:   "invalid trusted proxy",
			mutate: func(c *Config) { c.HTTP.TrustedProxies = []string{"not-an-ip"} },
			want:   "trusted_proxies",
		},
		{
			name:   "invalid ssl mode",
			mutate: func(c *Config) { c.Database.SSLMode = "maybe" },
			want:   "sslmode",
		},
		{
			name:   "idle conns exceed open conns",
			mutate: func(c *Config) { c.Database.MaxIdleConns = c.Database.MaxOpenConns + 1 },
			want:   "max_idle_conns",
		},
		{
			name:   "negative conn lifetime",
			mutate: func(c *Config) { c.Database.ConnMaxLifetime = -time.Second },
			want:   "conn_max_lifetime",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 每个用例复制一份，避免相互影响
			cfg := *base
			tt.mutate(&cfg)
			err := validate(&cfg)
			if err == nil {
				t.Fatalf("validate(%s) = nil, want error containing %q", tt.name, tt.want)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want containing %q", err, tt.want)
			}
		})
	}
}

// TestValidProxy 验证可信代理条目的合法写法：单个 IP 与 CIDR 都应通过。
func TestValidProxy(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.0/8", "::1", "2001:db8::/32"} {
		if !validProxy(s) {
			t.Errorf("validProxy(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "10.0.0.0/33", "localhost", "1.2.3"} {
		if validProxy(s) {
			t.Errorf("validProxy(%q) = true, want false", s)
		}
	}
}
