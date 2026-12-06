# 第 00 章：项目全景与请求生命周期

> 本章不写代码。先建立地图，后面每装一个零件，你都知道它装在哪。

---

## 0.1 这个项目解决什么问题

一个能跑的 Go Web demo，通常长这样：

```go
http.HandleFunc("/users", func(w http.ResponseWriter, r *http.Request) {
    // 解析参数、查数据库、拼 JSON、处理错误……全挤在一起
})
```

它能用，但一旦团队变大、需求变多，就会遇到：

- 每个接口的响应格式都不一样，前端要写多套解析；
- 出错时不知道是哪个请求、哪条 SQL 出的问题；
- 数据库连接没限制，流量一上来就打满 `max_connections`；
- 发布时直接 `kill`，正在处理的请求全部失败；
- 密码、端口写死在代码里，换个环境就要改代码重编译。

`go-example` 就是把这些“企业级”问题一次性解决掉的脚手架。它只实现了一个 `User` 领域，但把**工程规范**完整演示了一遍。

---

## 0.2 分层架构

```mermaid
flowchart TB
    Client[客户端] --> MW

    subgraph HTTP["HTTP 层"]
        MW[中间件<br/>RequestID / CORS / AccessLog / Recovery]
        MW --> Router[router<br/>路由注册]
        Router --> Handler[handler<br/>参数校验 / 响应组装]
    end

    Handler --> Service[service<br/>业务规则 / 事务编排]
    Service --> Repo[repository<br/>数据访问接口]
    Repo --> Mem[内存实现]
    Repo --> PG[PostgreSQL 实现]

    Config[config<br/>配置] -.-> HTTP
    Config -.-> PG
    Logger[logger<br/>日志] -.-> MW
    Logger -.-> Handler
    Logger -.-> Service
    Logger -.-> PG
    Errno[errno<br/>错误码] -.-> Handler
    Response[response<br/>统一响应] -.-> Handler
```

记住三条依赖方向：

1. **上层依赖下层，下层不认识上层**：handler → service → repository；
2. **层与层之间尽量依赖接口**：service 持有 `UserRepository` 接口，不关心是内存还是 PostgreSQL；
3. **横切能力通过 context 和全局包注入**：日志、链路 ID、错误码，不污染业务签名。

---

## 0.3 一次请求的完整生命周期

以 `POST /api/v1/users` 为例：

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant RID as RequestID
    participant CORS as CORS
    participant LOG as AccessLog
    participant REC as Recovery
    participant H as UserHandler
    participant S as UserService
    participant R as UserRepository
    participant DB as PostgreSQL

    C->>RID: POST /api/v1/users
    RID->>RID: 读取或生成 X-Request-Id
    RID->>RID: 写入 context + 请求级 logger
    RID->>CORS: 放行
    CORS->>LOG: 放行
    LOG->>REC: 记录开始时间
    REC->>H: 放行
    H->>H: ShouldBindJSON + validator 校验
    H->>S: CreateUser(ctx, input)
    S->>R: GetByEmail(ctx, email)
    R->>DB: SELECT ... WHERE email = ?
    DB-->>R: 0 行
    R-->>S: ErrUserNotFound
    S->>R: Create(ctx, user)
    R->>DB: INSERT ... RETURNING id
    DB-->>R: id=1
    R-->>S: nil
    S-->>H: *model.User
    H-->>REC: response.Created(201)
    REC-->>LOG: 返回
    LOG->>LOG: 记录 http access（含 trace_id）
    LOG-->>CORS: 返回
    CORS-->>C: 201 + JSON + X-Request-Id
```

注意几个关键点：

- `trace_id` 在最外层生成，之后所有日志、SQL 都自动携带；
- 参数校验在 handler，业务规则在 service，SQL 在 repository，职责不串；
- 任何一层返回 `*errno.CodeError`，最终都由 `response.FailWithError` 统一转成 JSON；
- 访问日志在 `c.Next()` 之后记录，所以能拿到最终状态码。

---

## 0.4 技术选型

| 关注点 | 选型 | 为什么 |
|--------|------|--------|
| Web 框架 | Gin | 生态成熟、中间件模型简单、性能足够 |
| 配置 | Viper | 默认值 + 文件 + 环境变量三层覆盖，支持 12-factor |
| 日志 | Zap | 结构化、高性能、支持 caller 与堆栈 |
| ORM | GORM | 上手快、AutoMigrate 方便、可插拔 logger |
| 数据库 | PostgreSQL | 类型严谨、唯一索引/事务可靠、云厂商支持好 |
| 参数校验 | validator（Gin 内置） | 标签式声明，字段级错误易提取 |
| 容器 | Docker + Compose | 本地一键起 PG + 应用，环境一致 |

> 选型没有绝对优劣。教程的重点不是“必须用这些”，而是**知道每个工具解决了什么问题，以及怎么把它们拼起来**。

---

## 0.5 目录职责速查

| 目录 | 职责 | 不该做什么 |
|------|------|-----------|
| `cmd/server` | 入口、依赖装配、生命周期 | 不写业务逻辑 |
| `internal/config` | 加载、默认值、校验 | 不读业务数据 |
| `internal/logger` | 日志初始化、context 日志 | 不写业务日志文案 |
| `internal/database` | 连接、连接池、迁移、SQL 日志 | 不写业务查询 |
| `internal/errno` | 错误码定义 | 不依赖任何业务包 |
| `internal/response` | 统一响应体与写出 | 不写业务判断 |
| `internal/middleware` | 横切 HTTP 能力 | 不碰数据库 |
| `internal/model` | 领域数据结构 | 不写业务规则 |
| `internal/repository` | 数据访问接口与实现 | 不写业务规则 |
| `internal/service` | 业务规则、事务编排 | 不 import gin、不写响应 |
| `internal/handler` | 参数解析、校验、响应 | 不直接访问数据库 |
| `internal/router` | 中间件与路由装配 | 不写业务逻辑 |
| `internal/server` | HTTP Server 生命周期 | 不关心路由细节 |

---

## 0.6 学习路线

```mermaid
flowchart LR
    A[01 工程初始化] --> B[02 Gin 起步]
    B --> C[03 统一响应]
    C --> D[04 路由兜底]
    D --> E[05 配置]
    E --> F[06 日志]
    F --> G[07 链路追踪]
    G --> H[08 模型]
    H --> I[09 仓储]
    I --> J[10 Service]
    J --> K[11 Handler]
    K --> L[12 装配]
    L --> M[13 数据库连接]
    M --> N[14 迁移]
    N --> O[15 PG 仓储]
    O --> P[16 SQL 日志]
    P --> Q[17 中间件]
    Q --> R[18 优雅退出]
    R --> S[19 测试]
    S --> T[20 Makefile]
    T --> U[21 Docker]
    U --> V[22 扩展]
```

建议按顺序走。第 9 章先用内存仓储把业务跑通，第 13 章再换 PostgreSQL——这是本教程刻意设计的“低门槛路径”。

---

## 0.7 本章验收

不需要写代码，只需确认：

- [ ] 你能画出 handler → service → repository 的依赖方向；
- [ ] 你能说出 `trace_id` 是在哪一层生成的；
- [ ] 你知道 `response` 和 `errno` 分别负责什么；
- [ ] 你已安装 Go、Docker、make、curl。

下一章，我们从空目录开始。
