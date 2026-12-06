# 附录

> 错误码、排错、架构决策、自测题。建议收藏，随时查阅。

---

## A. 错误码规范

### A.1 分段规则

| 区段 | 含义 | 示例 |
|------|------|------|
| `0` | 成功 | - |
| `400xx` | 参数/校验 | 40001 参数非法 |
| `401xx` | 未认证 | 40101 unauthorized |
| `403xx` | 无权限 | 40301 forbidden |
| `404xx` | 资源不存在 | 40404 路由不存在 |
| `405xx` | 方法不支持 | 40501 method not allowed |
| `409xx` | 资源冲突 | 40901 conflict |
| `429xx` | 限流 | 42901 too many requests |
| `41xxx` | 业务错误（按模块分段） | 41001 用户不存在 |
| `5xxxx` | 服务端错误 | 50000 未知异常 |

### A.2 当前错误码

| Code | HTTP | 常量 | 含义 |
|------|------|------|------|
| 0 | 200/201 | - | 成功 |
| 40001 | 400 | `ErrInvalidParam` | 请求参数非法 |
| 40101 | 401 | `ErrUnauthorized` | 未认证 |
| 40301 | 403 | `ErrForbidden` | 无权限 |
| 40404 | 404 | `ErrNotFound` | 资源/路由不存在 |
| 40501 | 405 | `ErrMethodNotAllowed` | 方法不支持 |
| 40901 | 409 | `ErrConflict` | 通用冲突 |
| 42901 | 429 | `ErrTooManyRequests` | 限流 |
| 50000 | 500 | `ErrInternal` | 未知异常 |
| 50301 | 503 | `ErrServiceUnavailable` | 依赖不可用 |
| 41001 | 404 | `ErrUserNotFound` | 用户不存在 |
| 41002 | 409 | `ErrUserExists` | 邮箱已存在 |

### A.3 新增错误码的步骤

1. 在 `internal/errno/errno.go` 选择正确的段；
2. 定义 `&CodeError{HTTPStatus, Code, Message}`；
3. 在 service 层返回；
4. 在测试中断言 HTTP 状态码和业务 code；
5. 更新本附录和 README。

---

## B. 常见问题排查

### B.1 端口被占用

```text
listen tcp :8080: bind: address already in use
```

```bash
lsof -i :8080
kill -9 <PID>
# 或换端口
HTTP_ADDR=:8081 make run
```

### B.2 数据库连不上

```text
connect database failed ... ping postgres 127.0.0.1/go_example: ...
```

按顺序检查：

1. 容器是否在跑：`docker ps | grep postgres`；
2. 是否就绪：`docker exec go-example-pg pg_isready -U postgres -d go_example`；
3. 端口是否映射：`docker port go-example-pg`；
4. 密码是否正确：`DATABASE_PASSWORD=...`；
5. 容器内连宿主机：`DATABASE_HOST=host.docker.internal`；
6. 数据库是否存在：`psql -l`。

### B.3 Go 依赖下载慢

```bash
go env -w GOPROXY=https://goproxy.cn,direct
go env -w GOSUMDB=sum.golang.google.cn
```

Docker 构建时：

```bash
docker build --build-arg GOPROXY=https://goproxy.cn,direct ...
```

### B.4 `go mod tidy` 报错

- 检查网络/代理；
- 检查 `go.mod` 的 Go 版本是否高于本机；
- 删除 `go.sum` 后重试（谨慎，会重新校验依赖）。

### B.5 Docker 构建失败

| 现象 | 原因 | 处理 |
|------|------|------|
| `go mod download` 超时 | 网络 | 传 `GOPROXY` |
| `COPY go.mod` 找不到 | 构建上下文错 | 在项目根目录构建 |
| 二进制无法运行 | 架构不匹配 | `--platform linux/amd64` |
| 镜像很大 | 没用多阶段 | 检查 Dockerfile |

### B.6 PostgreSQL 18 启动失败

```text
Error: in 18+, these Docker images are configured to store database data in a
format which is compatible with "pg_ctlcluster" ...
```

原因：挂载路径不对。PG18 的 `PGDATA` 是 `/var/lib/postgresql/18/docker`，必须挂父目录：

```yaml
volumes:
  - pgdata:/var/lib/postgresql
```

### B.7 日志时间差 8 小时

容器里没装 `tzdata`，或 `TZ` 没生效：

```dockerfile
RUN apk add --no-cache tzdata
ENV TZ=Asia/Shanghai
```

### B.8 响应里没有 trace_id

检查：

1. `RequestID` 中间件是否注册；
2. 是否在 `c.Next()` 之前注入；
3. `response.traceID` 是否从 context 读取；
4. 是否用了 `c.Set` 而不是 context。

### B.9 SQL 日志没有 trace_id

检查仓储查询是否带 `WithContext(ctx)`：

```go
r.db.WithContext(ctx).First(&u, id) // 正确
r.db.First(&u, id)                  // 错误
```

### B.10 测试失败：`decode response ...`

通常是响应不是合法 JSON。可能原因：

- handler 直接 `c.String`；
- panic 被 Gin 默认 Recovery 处理；
- 中间件顺序错误，响应被写两次。

### B.11 `make: *** missing separator`

Makefile 命令行必须用 **Tab** 缩进，不能用空格。

### B.12 容器里收不到 SIGTERM

- `ENTRYPOINT` 用了 shell 形式；
- 应用不是 PID 1；
- 用了 `sh -c` 包了一层。

改成 exec 形式：

```dockerfile
ENTRYPOINT ["/app/server", "-c", "/app/configs/config.yaml"]
```

### B.13 优雅退出超时

- 某个请求一直不结束；
- `ShutdownTimeout` 太小；
- 后台 goroutine 没退出。

先看日志里的 `shutdown signal received`，再看是否有长请求。

---

## C. 架构决策记录（ADR）

### ADR-001：仓储用接口，不用具体类型

**背景**：需要支持内存实现（测试/演示）和 PostgreSQL 实现。

**决策**：`UserRepository` 定义为接口，service 依赖接口。

**收益**：换存储只改 `main` 一行；测试无需数据库。

**代价**：多一层抽象，简单 CRUD 也要写接口。

### ADR-002：错误码分段，业务错误与系统错误分离

**背景**：前端需要精确处理错误，运维需要聚合统计。

**决策**：`errno.CodeError` 同时携带 HTTP 状态码与业务码；未知错误统一 500。

**收益**：前端可按 code 分支；内部细节不泄露。

**代价**：新增错误码要维护文档。

### ADR-003：trace_id 放 context，不放 gin.Context

**背景**：service/repository 不应该依赖 gin。

**决策**：`logger.WithRequestID` / `logger.WithLogger` 写入标准 `context.Context`。

**收益**：全链路可传递；service 可独立测试。

**代价**：需要约定所有方法第一个参数是 context。

### ADR-004：手工依赖注入，不用 wire/dig

**背景**：依赖数量少，启动流程需要透明。

**决策**：在 `main` 中自底向上手工装配。

**收益**：一眼看清依赖；无代码生成；新手友好。

**代价**：依赖变多时 `main` 会变长，届时可迁移到 wire。

### ADR-005：开发用 AutoMigrate，生产用版本化迁移

**背景**：AutoMigrate 方便，但不适合复杂生产变更。

**决策**：教程用 AutoMigrate 快速起步；生产建议 `golang-migrate` / `goose`。

**收益**：开发快；生产可控、可回滚、可审计。

**代价**：需要维护迁移文件。

### ADR-006：用 `gin.New()`，不用 `gin.Default()`

**背景**：需要自定义结构化日志与统一 500 响应。

**决策**：显式注册自定义中间件。

**收益**：日志格式统一；panic 响应符合契约；无重复日志。

**代价**：需要自己实现 Recovery/Logger。

### ADR-007：BUILD_TIME 取 git 提交时间

**背景**：Docker 构建缓存频繁失效。

**决策**：`BUILD_TIME` 取最后一次提交时间，而非当前时间。

**收益**：同一提交重复构建缓存命中；减少磁盘占用。

**代价**：语义是“代码最后变更时间”，不是“镜像构建时刻”。

### ADR-008：容器非 root 运行

**背景**：容器默认 root，安全风险高。

**决策**：创建 `app` 用户并 `USER app`。

**收益**：降低容器逃逸后的影响。

**代价**：需要处理文件权限（如日志目录）。

---

## D. 自测题

### D.1 基础

1. `cmd/` 和 `internal/` 分别放什么？
2. `gin.New()` 和 `gin.Default()` 的区别？
3. 统一响应体包含哪四个字段？
4. 业务错误码 `41001` 对应什么 HTTP 状态码？
5. 为什么 `Fail` 之后要 `return`？

### D.2 配置与日志

6. 配置的优先级从低到高是什么？
7. `http.addr` 对应的环境变量名是什么？
8. 为什么 `viper.New()` 而不是全局 `viper`？
9. Zap 的 `AddStacktrace` 作用是什么？
10. 为什么日志要用 `Infow("msg", "k", "v")` 而不是字符串拼接？

### D.3 分层

11. service 为什么不能 import gin？
12. 仓储“不存在”为什么返回错误而不是 `(nil, nil)`？
13. 为什么仓储要返回副本？
14. 分页 `size` 为什么要设上限？
15. `CreateUserInput` 为什么不直接用 handler 的请求结构？

### D.4 数据库

16. 四个连接池参数分别防什么问题？
17. `WithContext(ctx)` 的作用是什么？
18. 为什么 service 查重后还需要数据库唯一索引？
19. `23505` 是什么？在哪里处理？
20. AutoMigrate 不会做哪些事？

### D.5 生产加固

21. 中间件顺序为什么不能乱？画出洋葱模型。
22. `record not found` 为什么记 debug 而不是 error？
23. 优雅退出的完整流程是什么？
24. 为什么 `ENTRYPOINT` 要用 exec 形式？
25. PG18 的数据卷为什么要挂 `/var/lib/postgresql`？

### D.6 参考答案（简要）

1. `cmd/` 放可执行入口；`internal/` 放私有业务代码。
2. `Default` 自带 Logger/Recovery；`New` 不带，中间件显式注册。
3. `code`、`message`、`data`、`trace_id`。
4. 404。
5. `Fail` 内部 `Abort` 但不会终止当前函数，后续代码仍可能写响应。
6. 内置默认值 < 配置文件 < 环境变量。
7. `HTTP_ADDR`。
8. 避免测试间和模块间配置污染。
9. error 及以上级别自动附带堆栈。
10. 结构化字段可被日志平台检索，字符串拼接不可。
11. 否则绑死 HTTP，无法复用到 gRPC/定时任务，也难测试。
12. 调用方用 `errors.Is` 就能区分“不存在”和“系统错误”，避免漏判空。
13. 防止调用方修改内部数据；避免并发数据竞争。
14. 防止一次拉全表，保护数据库和网络。
15. 请求结构属于 HTTP 契约，service 入参属于业务契约，分离后互不影响。
16. 最大连接数、空闲连接、连接存活时间、空闲回收时间。
17. 透传超时/取消信号，请求取消后 SQL 自动中止。
18. 并发下两个请求可能同时查重通过，唯一索引是最后防线。
19. PostgreSQL 唯一约束冲突 SQLSTATE；在 PostgreSQL 仓储的 `Create` 中翻译为 `ErrUserExists`。
20. 不删列、不重命名列、不做数据迁移、不处理复杂约束变更。
21. RequestID → CORS → AccessLog → Recovery → Handler；外层负责注入和兜底，内层负责业务。
22. 查重未命中是正常业务分支，记 error 会污染告警。
23. 收信号 → 停止接受新连接 → 等待在途请求 → 超时强制关闭 → 关闭数据库 → Sync 日志。
24. 让应用成为 PID 1，直接接收 SIGTERM，优雅退出才生效。
25. PG18 的 `PGDATA` 是 `/var/lib/postgresql/18/docker`，挂父目录才能被入口脚本识别。

---

## E. 术语表

| 术语 | 含义 |
|------|------|
| composition root | 组合根，唯一负责装配所有依赖的地方（通常是 `main`） |
| DI | 依赖注入，把依赖从外部传入而不是内部 new |
| DTO | 数据传输对象，用于层间/对外传输，避免直接暴露模型 |
| 仓储（Repository） | 屏蔽存储细节的数据访问抽象 |
| 中间件（Middleware） | 在请求前后执行的横切逻辑 |
| 洋葱模型 | 中间件按注册顺序进入、逆序返回的执行模型 |
| 优雅退出 | 停止接收新请求，等待在途请求完成后再退出 |
| 探活（Ping） | 检查依赖是否可用 |
| 慢 SQL | 执行时间超过阈值的查询 |
| 链路 ID（trace_id） | 标识一次请求全链路的唯一 ID |
| 12-factor | 一套云原生应用开发原则，强调配置外置、无状态等 |
| AutoMigrate | GORM 根据模型自动建表/加列/建索引 |
| SQLSTATE | 数据库标准错误码，如 `23505` 表示唯一约束冲突 |

---

## F. 继续完善这个项目的建议

- 增加 `PUT/DELETE /users/:id`；
- 增加分页元信息（总页数、是否有下一页）；
- 增加请求体大小限制；
- 增加限流中间件；
- 增加 `/metrics`；
- 增加 OpenTelemetry；
- 增加 `golangci-lint` 配置；
- 在现有 GitHub Actions CI 基础上增加 Docker 镜像构建与依赖漏洞扫描；
- 增加版本化数据库迁移；
- 增加 DTO，避免模型直接对外。

每完成一项，都补一个测试。工程能力就是在这样一次次小步迭代中长出来的。
