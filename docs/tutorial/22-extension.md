# 第 22 章：扩展指南与最佳实践

> 本章目标：把前面的零件组装成一套可复用的方法论，知道新增模块、换存储、上生产时该改哪里。

---

## 22.1 新增一个业务模块：以 Order 为例

假设要加订单模块，按固定顺序做：

### 第 1 步：定义模型

`internal/model/order.go`：

```go
package model

import "time"

type Order struct {
	ID        int64     `json:"id"         gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64     `json:"user_id"    gorm:"column:user_id;not null;index"`
	Amount    int64     `json:"amount"     gorm:"column:amount;not null"`
	Status    string    `json:"status"     gorm:"column:status;type:varchar(32);not null;default:'pending'"`
	CreatedAt time.Time `json:"created_at" gorm:"column:created_at;not null"`
}

func (Order) TableName() string {
	return "orders"
}
```

### 第 2 步：定义仓储接口

`internal/repository/order.go`：

```go
type OrderRepository interface {
	GetByID(ctx context.Context, id int64) (*model.Order, error)
	ListByUser(ctx context.Context, userID int64, offset, limit int) ([]*model.Order, int, error)
	Create(ctx context.Context, o *model.Order) error
}
```

先写内存实现，跑通业务；再接 PostgreSQL。

### 第 3 步：定义错误码

`internal/errno/errno.go`：

```go
var (
	ErrOrderNotFound = &CodeError{HTTPStatus: 404, Code: 41101, Message: "order not found"}
	ErrOrderClosed   = &CodeError{HTTPStatus: 409, Code: 41102, Message: "order already closed"}
)
```

订单模块占 `411xx`，与用户模块 `410xx` 不冲突。

### 第 4 步：写 service

`internal/service/order.go`：

```go
type OrderService struct {
	repo repository.OrderRepository
}

func (s *OrderService) CreateOrder(ctx context.Context, in CreateOrderInput) (*model.Order, error) {
	// 业务规则：金额必须大于 0
	// 业务规则：用户必须存在（可注入 UserRepository）
	// 落库
}
```

service 不 import gin，不写响应。

### 第 5 步：写 handler

`internal/handler/order.go`：

- 解析参数；
- `binding` 校验；
- 调 service；
- `response.OK/Created/FailWithError`。

### 第 6 步：注册路由

`internal/router/router.go`：

```go
orders := v1.Group("/orders")
{
	orders.GET("", order.List)
	orders.GET("/:id", order.Get)
	orders.POST("", order.Create)
}
```

### 第 7 步：装配

`cmd/server/main.go`：

```go
orderRepo := repository.NewInMemoryOrderRepository()
orderSvc := service.NewOrderService(orderRepo, userRepo)
orderHandler := handler.NewOrderHandler(orderSvc)
engine := router.New(cfg, healthHandler, userHandler, orderHandler)
```

### 第 8 步：迁移

```go
database.Migrate(db, &model.User{}, &model.Order{})
```

### 第 9 步：测试

在 `router_test.go` 的 `newTestEngine` 中装配订单模块，补成功/失败用例。

---

## 22.2 换存储：只改装配

如果要把用户仓储从 PostgreSQL 换成 MySQL：

1. 实现 `repository.UserRepository` 接口；
2. 在 `database` 包增加 `OpenMySQL`；
3. 在 `main` 改一行：

```go
userRepo, err := repository.NewMySQLUserRepository(db)
```

service、handler、router 全都不用改。

这就是依赖倒置的价值。

---

## 22.3 接入认证

推荐顺序：

1. 新增 `internal/auth` 包，负责 token 签发/校验；
2. 新增 `middleware/auth.go`，解析 `Authorization`，把用户信息写入 context；
3. service 从 context 取当前用户；
4. 错误码用 `401xx` / `403xx`。

注意：

- 不要在 handler 里手写 token 解析；
- 不要用可预测的 token；
- 密码用 `bcrypt` / `argon2` 哈希，绝不存明文；
- 敏感接口加权限校验，不要只靠前端隐藏按钮。

---

## 22.4 可观测性

当前已有：

- 结构化日志（Zap）；
- trace_id；
- 访问日志；
- 慢 SQL 日志；
- 健康探针：`/healthz` 存活、`/readyz` 就绪（含数据库 Ping）。

可以继续加：

| 能力 | 方案 |
|------|------|
| 指标 | Prometheus + `/metrics` |
| 链路追踪 | OpenTelemetry，trace_id 作为 span 关联 |
| 日志聚合 | Loki / ELK / CloudLogging |
| 告警 | 按 `level=ERROR`、`gorm slow sql`、5xx 比例配置 |

本项目已经实现真实探活，而不是只返回一个静态的 `true`。

`HealthHandler` 持有一个可选的检查函数：

```go
type ReadinessChecker func(ctx context.Context) error

func (h *HealthHandler) Readyz(c *gin.Context) {
	if h.ready == nil {
		response.OK(c, gin.H{"ready": true, "checks": gin.H{"storage": "ok"}})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	if err := h.ready(ctx); err != nil {
		logger.FromContext(c.Request.Context()).Warnw("readiness check failed", "error", err)
		response.FailWithData(c, errno.ErrServiceUnavailable, gin.H{
			"ready":  false,
			"checks": gin.H{"storage": "down"},
		})
		return
	}
	response.OK(c, gin.H{"ready": true, "checks": gin.H{"storage": "ok"}})
}
```

`main` 里注入数据库探活：

```go
healthHandler := handler.NewHealthHandler(cfg.App, handler.BuildInfo{
	Version:   version,
	GitCommit: gitCommit,
	BuildTime: buildTime,
}, func(ctx context.Context) error {
	return database.Ping(ctx, db)
})
```

设计要点：

- 用函数而不是直接持有 `*gorm.DB`，避免 handler 层依赖具体数据库驱动；
- 探活带 2 秒超时，防止探针自己把 K8s 的 readinessProbe 拖超时；
- 失败返回 **503 / 50301**，K8s 会摘掉流量但不会重启进程；
- `/healthz` 仍然只判断进程存活，不检查数据库（依赖故障不应触发重启）。

---

## 22.5 上 K8s 的检查清单

- [ ] 镜像非 root，`ENTRYPOINT` 用 exec 形式；
- [ ] 配置通过环境变量/ConfigMap/Secret 注入；
- [ ] 密码放 Secret，不进镜像；
- [ ] `livenessProbe` 指向 `/healthz`；
- [ ] `readinessProbe` 指向 `/readyz`；
- [ ] `terminationGracePeriodSeconds` > `http.shutdown_timeout`；
- [ ] 设置资源 `requests/limits`；
- [ ] 多副本时数据库连接池总量不超过数据库上限；
- [ ] 日志输出到 stdout，由采集器收集；
- [ ] 配置 `PodDisruptionBudget`，滚动发布不中断。

---

## 22.6 安全清单

- [ ] 密码/密钥只走环境变量或 Secret；
- [ ] 不在日志里打印密码、token、身份证等敏感信息；
- [ ] SQL 全部参数化（GORM 的 `?` 占位符）；
- [ ] 生产关闭 Gin debug 模式；
- [ ] 配置 CORS 白名单，不用 `*`；
- [ ] 配置可信代理，防止伪造 `X-Forwarded-For`；
- [ ] 设置 HTTP 超时，防 Slowloris；
- [ ] 限制请求体大小（`http.MaxBytesReader`）；
- [ ] 容器非 root；
- [ ] 依赖定期升级，跑 `govulncheck`。

---

## 22.7 性能清单

- [ ] 数据库连接池按压测调参；
- [ ] 列表接口限制 `size` 上限；
- [ ] 高频查询加索引，用 `EXPLAIN ANALYZE` 验证；
- [ ] 避免 N+1 查询；
- [ ] 慢 SQL 阈值配置化并告警；
- [ ] 大响应考虑分页/流式；
- [ ] 必要时加 Redis 缓存，但先确认瓶颈在数据库。

---

## 22.8 代码规范清单

- [ ] 分层依赖单向：handler → service → repository；
- [ ] service 不 import gin；
- [ ] handler 不直接访问数据库；
- [ ] 所有错误走 `errno` + `response`；
- [ ] 所有查询带 `context`；
- [ ] 所有外部输入都校验；
- [ ] 日志用结构化字段，不拼字符串；
- [ ] 新增错误码按模块分段；
- [ ] 新增接口补集成测试；
- [ ] `go vet`、`golangci-lint` 通过。

---

## 22.9 最后的架构图

```mermaid
flowchart TB
    Client[Client] --> LB[LB / K8s Ingress]
    LB --> App[Go Service]

    subgraph App
        MW[Middleware<br/>RequestID / CORS / AccessLog / Recovery]
        MW --> Router
        Router --> Handler
        Handler --> Service
        Service --> Repo[Repository Interface]
        Repo --> PG[(PostgreSQL)]
    end

    App --> Logs[日志平台]
    App --> Metrics[Prometheus]
    App --> Traces[Trace 平台]
```

---

## 22.10 结课验收

如果你能独立完成下面这些，说明这套脚手架已经真正掌握：

- [ ] 从空目录搭出可运行服务；
- [ ] 新增一个完整业务模块（模型/仓储/service/handler/路由/测试）；
- [ ] 把内存仓储换成 PostgreSQL；
- [ ] 解释 trace_id 如何贯穿 HTTP 与 SQL；
- [ ] 解释中间件顺序为什么不能乱；
- [ ] 解释优雅退出的完整流程；
- [ ] 用 Docker Compose 一键启动；
- [ ] 说出至少 5 个生产环境必须做的加固项。

---

## 22.11 继续学习的方向

- **Go 并发**：context、goroutine 泄漏、`errgroup`；
- **数据库**：事务隔离级别、索引原理、`EXPLAIN`；
- **分布式**：幂等、重试、熔断、限流；
- **可观测性**：OpenTelemetry、Prometheus、Grafana；
- **云原生**：K8s、Helm、GitOps；
- **安全**：OAuth2/OIDC、JWT、密钥管理。

最重要的是：**每学一个，都回到这个项目里落地一次。** 只看不写，很快会忘。

祝你在工程化的路上越走越稳。
