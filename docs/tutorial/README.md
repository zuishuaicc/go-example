# 从 0 搭建企业级 Go Web 服务

> 以 `go-example` 为蓝本，手把手带你从空目录写出一个可上生产的 Go 服务端脚手架。

---

## 这门课是什么

这不是一份“代码导读”，而是一套**可跟做的工程课**。

每一章都遵循同一个节奏：

1. 先提出一个真实痛点；
2. 只引入解决这个痛点所需的最小代码；
3. 立刻运行、验证；
4. 讲清设计取舍和常见坑；
5. 留下一道小练习。

每章结束，项目都处于**可编译、可运行、可验收**的状态。你可以随时停下来，也可以跳章对照。

---

## 适合谁

- 会 Go 基础语法，写过 `net/http` 小 demo；
- 了解 SQL，但没做过完整的企业级服务端；
- 想搞清楚“分层架构、统一响应、链路追踪、优雅退出、容器化”到底怎么落地；
- 准备面试或接手公司项目，需要一套能讲清楚的工程模板。

**不适合**：完全没写过 Go 的同学。建议先完成官方 Tour of Go。

---

## 学完你能得到什么

- 一套分层清晰、可直接复用的 Go Web 脚手架；
- 能解释每个设计决策背后的原因，而不只是“照着写”；
- 掌握配置管理、结构化日志、链路追踪、数据库连接池、优雅退出、单元测试与集成测试、Docker 编排；
- 具备继续扩展新业务模块的能力。

---

## 课程结构

| 部分 | 章节 | 主题 | 难度 | 建议用时 |
|------|------|------|------|----------|
| 导读 | [00](./00-overview.md) | 项目全景与请求生命周期 | ⭐ | 0.5 天 |
| 一、最小骨架 | [01](./01-init.md) | 初始化工程与目录约定 | ⭐ | 0.5 天 |
| | [02](./02-gin.md) | Gin 起步与健康检查 | ⭐ | 0.5 天 |
| | [03](./03-response-errno.md) | 统一响应体与全局错误码 | ⭐⭐ | 1 天 |
| | [04](./04-router.md) | 路由分组与 404/405 兜底 | ⭐ | 0.5 天 |
| 二、配置与可观测 | [05](./05-config.md) | Viper 配置管理 | ⭐⭐ | 1 天 |
| | [06](./06-logger.md) | Zap 结构化日志 | ⭐⭐ | 1 天 |
| | [07](./07-trace-id.md) | trace_id 全链路追踪 | ⭐⭐⭐ | 1 天 |
| 三、业务分层 | [08](./08-model.md) | 领域模型与 GORM 映射 | ⭐ | 0.5 天 |
| | [09](./09-repository.md) | 仓储接口与内存实现 | ⭐⭐ | 1 天 |
| | [10](./10-service.md) | Service 业务逻辑层 | ⭐⭐ | 1 天 |
| | [11](./11-handler.md) | Handler 参数校验与错误翻译 | ⭐⭐⭐ | 1.5 天 |
| | [12](./12-wiring.md) | 依赖装配与启动流程 | ⭐⭐ | 0.5 天 |
| 四、接入数据库 | [13](./13-database.md) | PostgreSQL 连接与连接池 | ⭐⭐ | 1 天 |
| | [14](./14-migrate.md) | AutoMigrate 与唯一索引 | ⭐⭐ | 0.5 天 |
| | [15](./15-postgres-repo.md) | PostgreSQL 仓储实现 | ⭐⭐⭐ | 1.5 天 |
| | [16](./16-sql-log.md) | SQL 日志与慢查询 | ⭐⭐⭐ | 1 天 |
| 五、生产加固 | [17](./17-middleware.md) | 中间件与洋葱模型 | ⭐⭐⭐ | 1.5 天 |
| | [18](./18-graceful-shutdown.md) | 优雅退出与 HTTP 超时 | ⭐⭐⭐ | 1 天 |
| | [19](./19-testing.md) | 单元测试与集成测试 | ⭐⭐ | 1 天 |
| | [20](./20-makefile.md) | Makefile 与版本注入 | ⭐⭐ | 0.5 天 |
| | [21](./21-docker.md) | Docker 多阶段构建与 Compose | ⭐⭐⭐ | 1.5 天 |
| 六、收尾 | [22](./22-extension.md) | 扩展指南与最佳实践 | ⭐⭐ | 0.5 天 |
| 附录 | [appendix](./appendix.md) | 错误码、排错、架构决策记录 | - | 随时查阅 |

> 总计约 20 个学习日，按每天 2~3 小时估算。赶时间可以只做第一、三、五部分。

---

## 环境要求

| 工具 | 版本 | 说明 |
|------|------|------|
| Go | 1.27+ | `go version` 确认 |
| Docker | 24+ | 用于 PostgreSQL 与镜像构建 |
| Docker Compose | v2 | `docker compose version` |
| make | 任意 | macOS/Linux 自带；Windows 建议 WSL2 |
| curl / jq | 任意 | 验证接口，`jq` 可选但强烈建议 |
| Node.js | 22+（推荐 26 LTS） | 仅用于本地预览 VitePress 站点，不参与 Go 项目构建；版本见 `docs/.nvmrc` |
| pnpm | 9+ | 文档站点的依赖管理与构建（推荐用 `corepack enable` 启用） |

---

## 本地预览站点（VitePress）

课件已接入 VitePress，支持侧边栏导航、全文搜索、代码行号、Mermaid 图和暗色模式。
架构图支持滚轮缩放、拖拽平移；点击图或右上角的全屏按钮可放大查看，按 `Esc` 退出全屏。
Node 相关依赖和脚本都收在 `docs/` 目录，不会污染根目录的 Go 工程。

进入 `docs/` 安装依赖：

```bash
cd docs
pnpm install
```

启动开发服务器（热更新）：

```bash
cd docs
pnpm dev
```

浏览器打开 `http://localhost:5173/go-example/`。

> 地址带 `/go-example/` 前缀，是由 VitePress 的 `base` 决定的；想跑在根路径可用 `DOCS_BASE=/ pnpm dev`。

构建并预览静态站点：

```bash
cd docs
pnpm build
pnpm preview
```

构建产物在 `docs/.vitepress/dist/`，预览地址是 `http://localhost:4173/go-example/`。

也可以在项目根目录用 Makefile（内部会自动 `cd docs`）：

```bash
make docs-dev
make docs-build
make docs-preview
```

> `docs/node_modules/`、`docs/.vitepress/dist/`、`docs/.vitepress/cache/` 已加入 `.gitignore`。

---

## 学习方式

### 1. 跟着敲，不要复制粘贴

每章的代码都尽量给全，但请**手敲**。手敲会逼你注意 import、包名、大小写，这些正是新手最容易卡住的地方。

### 2. 每章验收

每章末尾都有「运行验证」小节，给出命令和预期输出。**没跑通不要进入下一章**。

### 3. 每章打一个 git tag

建议每完成一章就打一个 tag，形成自己的检查点：

```bash
git add .
git commit -m "ch01: 初始化工程"
git tag ch01

# 后面每章同理：ch02、ch03……ch22
```

卡住或想回看时：

```bash
git diff ch03..ch04     # 看第 4 章到底改了什么
git checkout ch04       # 切到第 4 章完成态
```

> 如果你使用的是配套仓库，也可以直接对照仓库里对应章节的代码；没有 tag 时，用 `git log` 找到对应提交即可。

### 4. 遇到问题先查附录

[附录 B](./appendix.md#b-常见问题排查) 收录了端口占用、数据库连不上、依赖下载慢、Docker 构建失败等高频问题。

---

## 代码约定

- 模块名：`go-example`（你可以换成自己的，但记得全局替换 import）；
- 入口：`cmd/server/main.go`；
- 业务代码：`internal/` 下按层分包；
- 配置：`configs/config.yaml`；
- 所有命令在项目根目录执行。

最终目录结构：

```text
go-example/
├── cmd/server/main.go
├── configs/config.yaml
├── compose.yaml
├── internal/
│   ├── config/
│   ├── logger/
│   ├── database/
│   ├── errno/
│   ├── response/
│   ├── middleware/
│   ├── model/
│   ├── repository/
│   ├── service/
│   ├── handler/
│   ├── router/
│   └── server/
├── Dockerfile
├── Makefile
└── go.mod
```

---

## 一条建议

不要追求“一次写对”。这套项目的价值，恰恰在于它经历了**从能跑到好用、从本地到生产**的演进。你在每一章遇到的“这样写好像有点别扭”，下一章通常就会给出答案。

现在，从 [第 00 章：项目全景](./00-overview.md) 开始。
