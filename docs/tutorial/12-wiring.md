# 第 12 章：依赖装配与启动流程

> 本章目标：把 `main.go` 整理成一份清晰的“装配清单”，理解依赖注入顺序和 composition root 的职责。

---

## 12.1 先看痛点

现在 `main.go` 已经能跑，但东西一多就容易乱：

- 配置、日志、仓储、service、handler、router 混在一起；
- 新增一个模块，不知道应该在哪一步插入；
- 想换存储实现，找不到该改哪一行。

本章不引入新功能，只做一件事：**把启动流程写成可读的步骤**。

---

## 12.2 什么是 composition root

`main` 是整个程序的 **composition root（组合根）**：

- 它是唯一知道“所有具体实现如何拼在一起”的地方；
- 其他包只依赖接口，不关心谁实现了它；
- 换实现（内存 → PostgreSQL）只改 `main` 一行。

这就是为什么 service 持有 `UserRepository` 接口，而不是 `*postgresUserRepo`。

---

## 12.3 完整的 `main.go`

```go
// Command server 是 go-example 服务的可执行入口。
package main

import (
	"flag"
	"fmt"
	"os"

	"go-example/internal/config"
	"go-example/internal/handler"
	"go-example/internal/logger"
	"go-example/internal/repository"
	"go-example/internal/router"
	"go-example/internal/service"
)

// main 只负责把 run 的错误转成退出码。
func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "application exited with error: %v\n", err)
		os.Exit(1)
	}
}

// run 完成“配置 -> 日志 -> 装配 -> 启动”，返回 error 而不是直接 os.Exit。
func run() error {
	// ---- 第 1 步：解析命令行参数 ----
	var cfgPath string
	flag.StringVar(&cfgPath, "c", "configs/config.yaml", "配置文件路径")
	flag.Parse()

	// ---- 第 2 步：加载配置（失败即返回） ----
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// ---- 第 3 步：初始化日志 ----
	if err := logger.Init(cfg.Log); err != nil {
		return fmt.Errorf("init logger: %w", err)
	}
	defer func() { _ = logger.Sync() }()

	// ---- 第 4 步：依赖装配（自底向上） ----
	// 4.1 数据访问层：当前用内存实现，第 15 章换成 PostgreSQL
	userRepo := repository.NewInMemoryUserRepository()

	// 4.2 业务层：持有仓储接口
	userSvc := service.NewUserService(userRepo)

	// 4.3 接口层：只依赖 service
	userHandler := handler.NewUserHandler(userSvc)

	// 4.4 健康探针
	healthHandler := handler.NewHealthHandler(cfg.App, handler.BuildInfo{
		Version: "dev",
	})

	// ---- 第 5 步：装配路由 ----
	engine := router.New(cfg, healthHandler, userHandler)

	// ---- 第 6 步：启动 ----
	logger.S().Infow("application starting",
		"app", cfg.App.Name,
		"env", cfg.App.Env,
		"addr", cfg.HTTP.Addr,
	)

	if err := engine.Run(cfg.HTTP.Addr); err != nil {
		return fmt.Errorf("run server: %w", err)
	}
	logger.S().Info("application exited")
	return nil
}
```

### 为什么用 `run() error` 而不是在 `main` 里 `os.Exit`

`os.Exit` 会**立即终止进程，跳过所有 `defer`**。下面这种写法看起来没问题，实际有隐患：

```go
func main() {
	initLogger()
	defer logger.Sync() // 永远不会执行

	db := openDB()
	defer db.Close()    // 永远不会执行

	if err := serve(); err != nil {
		os.Exit(1) // 直接退出，defer 全部跳过
	}
}
```

日志缓冲区可能没刷盘、数据库连接池没关闭、临时文件没清理。改成 `run() error` 后，`main` 只在 `run` 返回后调用一次 `os.Exit`，`run` 内部的 `defer` 一定会执行。

这也是第 18 章优雅退出能生效的前提：`srv.Run` 返回后，`defer database.Close` 才有机会运行。

---

## 12.4 依赖图

```mermaid
flowchart BT
    Config[config.Load] --> Logger[logger.Init]
    Logger --> Repo[repository.NewInMemoryUserRepository]
    Repo --> Svc[service.NewUserService]
    Svc --> Handler[handler.NewUserHandler]
    Config --> Health[handler.NewHealthHandler]
    Handler --> Router[router.New]
    Health --> Router
    Router --> Run[engine.Run]
```

箭头方向就是“谁被谁依赖”。装配顺序必须自底向上：

1. 配置（没有依赖）；
2. 日志（依赖配置）；
3. 仓储（依赖模型、错误码）；
4. service（依赖仓储）；
5. handler（依赖 service）；
6. router（依赖 handler、配置）；
7. 启动（依赖 router）。

---

## 12.5 为什么不用 DI 框架

Go 生态有 `wire`、`dig` 等依赖注入工具。本项目选择手工装配，原因：

- 依赖数量少，手写更直观；
- 启动流程一眼可见，排查问题方便；
- 没有代码生成，构建更简单；
- 新手能清楚看到“谁依赖谁”。

当项目膨胀到几十个依赖时，再考虑 `wire` 也不迟。**不要为了架构而架构。**

---

## 12.6 运行验证

```bash
go run ./cmd/server
```

预期启动日志：

```json
{"level":"INFO","msg":"application starting","app":"go-example","env":"dev","addr":":8080"}
```

再跑一遍第 11 章的 CRUD 命令，确认功能没变。

### 验证“换实现只改一行”

把：

```go
userRepo := repository.NewInMemoryUserRepository()
```

改成（先别真的改，第 15 章会做）：

```go
userRepo, err := repository.NewUserRepository(db)
```

其他代码完全不动。这就是接口的价值。

---

## 12.7 常见坑

### 坑 1：先建 handler 再建 service

会编译不过。依赖必须自底向上。

### 坑 2：在 handler 里直接 new repository

```go
repo := repository.NewInMemoryUserRepository() // 错
```

这会绕过 service，破坏分层，也无法在测试中替换。所有装配只在 `main` 做。

### 坑 3：把配置传给每一层

config 只在 `main`、`router`、`logger`、`database`、`server` 等基础设施层使用。service 和 repository 不应该依赖 `config`，否则换配置要改业务代码。

### 坑 4：`main` 里写业务逻辑

`main` 只做装配和生命周期管理。任何 `if user.Email == ...` 都应该在 service。

---

## 12.8 练习

1. 新增一个 `OrderService` 和 `OrderHandler`，按同样的顺序装配进去。
2. 画一张包含 order 模块的依赖图。
3. 思考：如果要在启动时预热缓存，应该放在哪一步？失败了要不要阻止启动？

---

## 12.9 本章验收

- [ ] `main.go` 的每一步都有清晰注释；
- [ ] 你能画出依赖图；
- [ ] 你知道换存储只需要改哪一行；
- [ ] 你能解释为什么不用 DI 框架。

到这里，业务链路已经完整。下一章开始接 PostgreSQL。
