# 第 13 章：PostgreSQL 连接与连接池

> 本章目标：接上 PostgreSQL，建立连接池，启动时探活，失败快速退出。

---

## 13.1 先看痛点

内存仓储能跑，但进程一重启数据就没了。接数据库又会遇到：

- 连接串怎么拼？密码怎么注入？
- 连接池开多大？不设会怎样？
- 数据库没启动，服务是启动成功还是失败？
- 连接被防火墙静默断开，怎么自动恢复？

本章解决连接层的问题；建表和仓储实现放到后面两章。

---

## 13.2 本章你将得到

```bash
go run ./cmd/server
# 启动成功，日志无数据库错误

# 关掉数据库再启动
docker stop go-example-pg
go run ./cmd/server
# 输出 connect database failed ...，进程退出
```

---

## 13.3 引入依赖

```bash
go get gorm.io/gorm@v1.31.2
go get gorm.io/driver/postgres@v1.6.3
go get github.com/jackc/pgx/v5@v5.11.0
go mod tidy
```

GORM 的 PostgreSQL 驱动底层使用 pgx。

---

## 13.4 启动一个 PostgreSQL

本章还没写 compose，先用 `docker run`：

```bash
docker run -d --name go-example-pg \
  -e POSTGRES_USER=postgres \
  -e POSTGRES_PASSWORD=postgres \
  -e POSTGRES_DB=go_example \
  -p 5432:5432 \
  postgres:18-alpine
```

确认健康：

```bash
docker exec go-example-pg pg_isready -U postgres -d go_example
# /var/run/postgresql:5432 - accepting connections
```

> 如果本机 5432 已被占用，把 `-p 5432:5432` 改成 `-p 5433:5432`，并在配置里改 `database.port: 5433`。

---

## 13.5 新建 `internal/database/database.go`

```go
// Package database 负责 PostgreSQL 连接的建立、连接池管理与关闭。
package database

import (
	"context"
	"fmt"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"go-example/internal/config"
)

const pingTimeout = 5 * time.Second

// Open 连接 PostgreSQL 并配置连接池。
func Open(cfg config.DatabaseConfig) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(cfg.BuildDSN()), &gorm.Config{
		// 单条语句无需隐式事务，省一次 BEGIN/COMMIT
		SkipDefaultTransaction: true,
	})
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql.DB: %w", err)
	}

	// 连接池四项参数
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	// 显式探活：5 秒内连不上就报错
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping postgres %s/%s: %w", cfg.Host, cfg.DBName, err)
	}
	return db, nil
}

// Close 关闭数据库连接池。
func Close(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
```

---

## 13.6 四个连接池参数

| 参数 | 作用 | 不设的后果 |
|------|------|-----------|
| `MaxOpenConns` | 最大打开连接数 | 并发一高可能打满 PostgreSQL 的 `max_connections` |
| `MaxIdleConns` | 最大空闲连接数 | 频繁握手/认证，延迟升高 |
| `ConnMaxLifetime` | 连接最大存活时间 | 中间设备静默断连后，拿到“假死连接” |
| `ConnMaxIdleTime` | 空闲连接回收时间 | 无用连接长期占用数据库资源 |

经验值：

- `MaxOpenConns` 通常 10~50，按数据库规格和压测结果调整；
- `MaxIdleConns` 小于等于 `MaxOpenConns`，常见为一半；
- `ConnMaxLifetime` 30 分钟，小于 LB/防火墙的空闲超时；
- `ConnMaxIdleTime` 5 分钟。

> 连接池不是越大越好。每个连接都占数据库内存，且会增加上下文切换。先压测，再调参。

---

## 13.7 接入 `cmd/server/main.go`

```go
import "go-example/internal/database"

func run() error {
	// ... 配置、日志 ...

	// 连接数据库
	db, err := database.Open(cfg.Database)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer func() {
		if err := database.Close(db); err != nil {
			logger.S().Errorw("close database failed", "error", err)
		}
	}()

	// 本章仍然用内存仓储，下一章迁移，第 15 章换 PostgreSQL 实现
	userRepo := repository.NewInMemoryUserRepository()

	// ... 其余装配 ...
	return nil
}
```

注意：

- `database.Open` 失败立即返回，**不带病启动**；
- `defer Close` 放在 `run`，保证进程退出前释放连接；
- 返回 error 而不是 `os.Exit`，`defer` 才会执行（见第 12 章）；
- 本章虽然连了库，但业务仍走内存，目的是先验证连接层。

### 顺手把 `/readyz` 接上真实探活

有了数据库连接，就不要再让 `/readyz` 恒为 `true`。给 `NewHealthHandler` 多传一个检查函数：

```go
healthHandler := handler.NewHealthHandler(cfg.App, handler.BuildInfo{
	Version: "dev",
}, func(ctx context.Context) error {
	return database.Ping(ctx, db)
})
```

`database.Ping` 内部执行 `sqlDB.PingContext(ctx)`。数据库不可用时 `/readyz` 返回 **503 / 50301**，K8s 会把实例摘出流量，但不会像 `/healthz` 那样触发重启。完整实现见第 22 章。

---

## 13.8 运行验证

### 验证 1：正常连接

```bash
go run ./cmd/server
```

启动成功，日志没有数据库错误。

### 验证 2：数据库不可用时快速失败

```bash
docker stop go-example-pg
go run ./cmd/server
```

预期：

```text
connect database failed ... ping postgres 127.0.0.1/go_example: ...
```

进程退出，不会启动一个连不上库的服务。

### 验证 3：错误密码

```bash
DATABASE_PASSWORD=wrong go run ./cmd/server
```

同样快速失败。错误信息里包含主机和库名，方便排查。

恢复数据库：

```bash
docker start go-example-pg
```

---

## 13.9 常见坑

### 坑 1：`docker run` 后立刻启动应用

PostgreSQL 启动需要几秒。如果应用先起来，会连接失败。用 `pg_isready` 或 `docker logs` 确认就绪。第 21 章的 compose 会用 `healthcheck` + `depends_on` 自动处理。

### 坑 2：密码含特殊字符

分段字段拼 DSN 时，密码里的空格、`@`、`:` 可能破坏连接串。这种情况请用完整 `dsn` 字段并做 URL 转义。

### 坑 3：`MaxOpenConns` 设成 0

`0` 表示不限制，容易打满数据库。生产必须设非零值。

### 坑 4：忘记 `defer Close`

进程退出时连接不会立刻释放，频繁重启可能耗尽数据库连接。优雅退出章节还会再强调。

### 坑 5：容器内连宿主机

容器里的 `127.0.0.1` 指向容器自己。连宿主机数据库要改 `DATABASE_HOST=host.docker.internal`（macOS/Windows）或宿主机 IP（Linux）。

---

## 13.10 练习

1. 把 `pingTimeout` 改成可配置项，加到 `DatabaseConfig`。
2. 用 `docker run` 启动第二个 PostgreSQL（端口 5433），通过 `DATABASE_PORT=5433` 切换。
3. 思考：`ConnMaxLifetime` 为什么要小于负载均衡的空闲超时？

---

## 13.11 本章验收

- [ ] 应用能连上 PostgreSQL；
- [ ] 数据库停止时应用快速失败；
- [ ] 你能解释四个连接池参数；
- [ ] `defer database.Close` 已就位。

下一章，我们让 GORM 自动建表。
