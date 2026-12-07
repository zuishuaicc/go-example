# go-example

企业级 Go Web 服务端脚手架（Gin），开箱即用，聚焦工程规范。

> 📚 **想从 0 搭建这个项目？** 完整课件见 [docs/tutorial/README.md](docs/tutorial/README.md)，共 23 章，每章都可运行、可验收。
>
> 本地预览：`cd docs && pnpm install && pnpm dev`（VitePress，http://localhost:5173/go-example/）。

## 特性

- **Gin** 路由与分组，404/405 统一响应
- **Viper** 配置管理：多环境配置文件 + 环境变量覆盖（12-factor）
- **Zap** 结构化日志：JSON/Console 双模式、错误堆栈、`trace_id` 贯穿全链路
- **PostgreSQL + GORM**：连接池调优、启动探活、AutoMigrate 建表、邮箱唯一索引兜底查重
- **SQL 日志入 zap**：与业务日志同流并携带 `trace_id`，慢 SQL（>200ms）自动升为 warn 可配告警
- **四层架构**：router（路由）→ handler（参数校验/响应）→ service（业务规则）→ repository（数据访问），仓储为接口实现，可无缝换存储
- **统一响应体** 与 **全局错误码**，业务错误与系统错误分离，未知错误不泄露内部细节
- **中间件**：链路 ID、CORS、访问日志、panic 恢复（捕获后记堆栈并返回 500）
- **优雅退出**：SIGINT/SIGTERM 后排空在途请求，再关闭数据库连接（可配置超时）
- **生产加固**：HTTP 读写超时、可信代理白名单、非 root Docker 运行
- **健康探针**：`/healthz`（存活）、`/readyz`（就绪，真实 Ping 数据库，故障返回 503），返回构建版本信息
- **测试**：路由层集成测试 + 各层单元测试（httptest、内存仓储、并发竞态），`make test` / `make test-race` 一键执行，无需数据库
- **CI**：GitHub Actions 自动执行格式检查、`go vet`、`go test -race` 与构建

## 目录结构

```
go-example/
├── cmd/server/main.go          # 入口：装配依赖、启动与退出
├── configs/config.yaml         # 配置文件（含 database 段）
├── compose.yaml                # 编排：PostgreSQL + 应用（make stack-up）
├── internal/
│   ├── config/                 # 配置加载（Viper）
│   ├── logger/                 # 日志（Zap + context 链路日志）
│   ├── database/               # PostgreSQL 连接、连接池、迁移、SQL 日志适配
│   ├── errno/                  # 全局错误码
│   ├── response/               # 统一响应体
│   ├── middleware/             # RequestID / CORS / AccessLog / Recovery
│   ├── model/                  # 领域模型（含 GORM 表映射）
│   ├── repository/             # 数据访问层（user_postgres.go / user.go 内存版）
│   ├── service/                # 业务逻辑层
│   ├── handler/                # 接口层（参数校验、协议转换）
│   ├── router/                 # 路由与中间件装配（含集成测试）
│   └── server/                 # HTTP Server 与优雅退出
├── .air.toml                   # Air 热重载配置（仅本地开发）
├── Dockerfile                  # 多阶段构建，非 root 运行
├── Makefile                    # 常用命令
├── docs/                       # 课件站点（VitePress，独立 pnpm 依赖）
└── go.mod
```

## 快速开始

方式一：Docker 一键起整套（PostgreSQL + 应用，自动等待 PG 健康后启动应用）：

```bash
make stack-up   # 构建应用镜像并启动整套（默认 :8080 与 :5432）
make logs       # 查看运行日志
make db-down    # 停止整套（数据卷保留）
```

方式二：本地开发（依赖已运行的 PostgreSQL）：

```bash
make db-up      # 仅启动本地 PostgreSQL（宿主机已有 5432 实例可跳过）
make tidy       # 整理依赖
make test       # 运行测试（内存仓储，无需数据库）
make run        # 本地启动（默认 :8080，连接 database 段配置的 PostgreSQL）
make dev        # 热重载启动（需先安装 air，见下方说明）
```

`make dev` 使用 Air 监听 Go 源码和配置文件，保存后自动重新编译并重启，适合边改边调。首次使用先安装：

```bash
go install github.com/air-verse/air@latest
```

如果提示 `air: command not found`，把 Go 的 bin 目录加入 `PATH`：

```bash
export PATH="$(go env GOPATH)/bin:$PATH"
```

首次启动会自动执行 `AutoMigrate` 建表（`users`），并在空表时写入演示用户 Alice。

## 示例接口

### 1. 健康检查

```bash
curl -s localhost:8080/healthz | jq
```

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "app": "go-example",
    "env": "dev",
    "build_time": "2026-11-06T00:00:00Z",
    "git_commit": "unknown",
    "status": "up",
    "uptime_seconds": 3,
    "version": "dev"
  },
  "trace_id": "5f1c...e9a2"
}
```

### 2. 查询用户

```bash
curl -s localhost:8080/api/v1/users/1 | jq
```

```json
{
  "code": 0,
  "message": "success",
  "data": { "id": 1, "name": "Alice", "email": "alice@example.com", "age": 28, "created_at": "2026-11-06T08:00:00Z" },
  "trace_id": "5f1c...e9a2"
}
```

用户不存在时返回 404 与业务错误码：

```json
{ "code": 41001, "message": "user not found", "trace_id": "..." }
```

### 3. 用户分页列表

```bash
curl -s "localhost:8080/api/v1/users?page=1&size=10" | jq
```

### 4. 创建用户（参数校验 + 唯一性约束）

```bash
curl -s -X POST localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -H 'X-Request-Id: my-trace-1' \
  -d '{"name":"Bob","email":"bob@example.com","age":30}' | jq
```

- 成功：`201`，`code=0`，返回创建的用户
- 校验失败：`400`，`code=40001`，`data` 携带字段级详情，便于前端定位：

```json
{
  "code": 40001,
  "message": "invalid request parameter",
  "data": { "name": "must be at least 2", "email": "must be a valid email address" },
  "trace_id": "..."
}
```

- 邮箱重复：`409`，`code=41002`

### 链路追踪

任意请求可通过 `X-Request-Id` 头携带链路 ID（缺省自动生成），该值同时出现在：
响应体 `trace_id`、响应头 `X-Request-Id`、服务端日志 —— 排障时用它检索全链路日志。

客户端传入的值会先做字符集与长度校验（仅允许 `[A-Za-z0-9._:-]`，最长 128），
不合法时服务端丢弃并重新生成，避免日志伪造与响应头注入。

## 错误码约定

| 区段 | 含义 | 示例 |
|------|------|------|
| `0` | 成功 | - |
| `400xx` | 参数/校验类 | 40001 参数非法 |
| `401xx` / `403xx` | 认证 / 权限 | 40101 未认证 |
| `404xx` / `405xx` / `409xx` | 资源 / 方法 / 冲突 | 40404 路由不存在 |
| `41xxx` | 业务错误（按模块分段） | 41001 用户不存在，41002 邮箱已存在 |
| `5xxxx` | 服务端错误 | 50000 未知异常（详情仅入日志） |

## 配置说明

优先级：**环境变量 > 配置文件 > 内置默认值**。

环境变量命名 = 配置 key 中 `.` 替换为 `_` 并大写，例如：

```bash
HTTP_ADDR=:9090 LOG_LEVEL=debug LOG_ENCODING=json APP_ENV=prod make run
```

数据库密码建议只走环境变量（不落盘）：

```bash
DATABASE_PASSWORD=secret DATABASE_HOST=10.0.0.8 make run
```

## 数据库（PostgreSQL）

### 连接配置

`configs/config.yaml` 的 `database` 段（优先级同样是环境变量 > 文件 > 默认值）：

| 配置项 | 说明 |
|--------|------|
| `dsn` | 完整连接串，非空时优先于分段字段（云 RDS 场景） |
| `host` / `port` / `user` / `password` / `dbname` | 分段连接参数，默认 `postgres@127.0.0.1:5432/go_example` |
| `sslmode` | 本地 `disable`，生产 `require` |
| `max_open_conns` 等 4 项 | 连接池：最大连接数、空闲数、存活/空闲回收时间 |

### 表结构（AutoMigrate 按模型自动创建）

```sql
CREATE TABLE users (
  id         BIGSERIAL PRIMARY KEY,
  name       VARCHAR(64)  NOT NULL,
  email      VARCHAR(128) NOT NULL,
  age        BIGINT       NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ  NOT NULL
);
CREATE UNIQUE INDEX idx_users_email ON users (email);  -- 数据库层兜底邮箱唯一
```

### SQL 日志

SQL 与业务日志同流输出，且自动携带 `trace_id`，一次请求的 HTTP 日志与 SQL 日志可完整串联：

```text
DEBUG database/gorm_logger.go:93 gorm query {"trace_id": "pg-demo-001", "elapsed_ms": 1.112,
  "rows": 1, "sql": "INSERT INTO \"users\" ... RETURNING \"id\""}
```

- 正常查询 `debug`（`LOG_LEVEL=debug` 可见，生产 info 下自动隐藏）
- 慢查询（>200ms）`warn` —— 可按 `gorm slow sql` 配置告警
- 查询失败 `error`；`record not found` 属正常分支记 `debug`，不污染告警

### 切换 / 扩展存储

仓储是接口（`repository.UserRepository`），换存储只改 main 中一行装配：

```go
// cmd/server/main.go —— 当前
userRepo, err := repository.NewUserRepository(db)      // PostgreSQL（生产默认）
// 测试或无数据库演示
userRepo := repository.NewInMemoryUserRepository()     // 内存实现
```

接入其他数据库（MySQL 等）：实现同一接口 + 新建 `database.Open` 方案，上层零改动。

### 数据库 / Compose 管理命令

```bash
make stack-up   # 构建应用镜像并启动整套（PostgreSQL + 应用）
make db-up      # 仅启动 PostgreSQL 容器
make logs       # 查看 compose 全部服务日志
make db-down    # 停止全部服务（数据卷保留）
make db-reset   # 停止并清空数据卷（危险：数据删除）
```

> 端口冲突时可覆盖：`PG_HOST_PORT=5433 APP_PORT=8081 make stack-up`。
> 若宿主机 5432 已被其他 PostgreSQL 实例占用，可跳过 `db-up`，
> 直接用 `DATABASE_PASSWORD=xxx make run` 连接已有实例。

## 常用命令

```bash
make help      # 查看全部命令
make stack-up  # 构建镜像并启动整套（PostgreSQL + 应用）
make logs      # 查看 compose 服务日志
make build     # 编译到 bin/（注入版本信息）
make run       # 本地启动
make dev       # 热重载启动（Air，需先安装）
make test      # 单元/集成测试
make test-race # 开启竞态检测的测试
make ci        # 本地复现 CI：格式 + vet + 竞态测试 + 构建
make cover     # 覆盖率
make vet       # 静态检查
make docker    # 仅构建应用镜像
make db-up     # 仅启动本地 PostgreSQL
```

## 运行 Docker

推荐用 Compose 一键起整套（应用自动通过服务名 `postgres` 连库，无需关心网络）：

```bash
make stack-up                  # 构建 + 启动（PG 健康后自动拉起应用）
curl localhost:8080/healthz    # 验证
make db-down                   # 停止（数据卷保留）
```

仅构建镜像、手动 `docker run` 也可以（适合已有外部数据库的场景）：

```bash
make docker
docker run -p 8080:8080 \
  -e LOG_ENCODING=json -e APP_ENV=prod \
  -e DATABASE_HOST=host.docker.internal -e DATABASE_PASSWORD=secret \
  go-example:dev
```

> 容器内默认 `127.0.0.1` 指向容器自身，连宿主机数据库时须把 `DATABASE_HOST`
> 改为 `host.docker.internal`（macOS/Windows）或宿主机真实 IP（Linux）；
> 若数据库在另一容器中，建议直接用 Compose（服务名即主机名）。
