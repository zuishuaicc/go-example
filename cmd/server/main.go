// Command server 是 go-example 企业级 Go Web 服务脚手架的可执行入口。
//
// 启动流程（任一步失败立即终止进程并向 stderr 输出原因）：
//
//  1. 解析命令行参数，拿到配置文件路径（-c，默认 configs/config.yaml）；
//  2. 加载配置：环境变量 > 配置文件 > 内置默认值；
//  3. 初始化全局结构化日志（Zap）；
//  4. 连接 PostgreSQL：建立连接池 -> 探活 -> 自动迁移建表；
//  5. 依赖装配：repository -> service -> handler（自底向上单向依赖，便于单元测试与替换实现）；
//  6. 组装全局中间件与路由，得到 gin 引擎；
//  7. 启动 HTTP 服务并阻塞，收到 SIGINT/SIGTERM 后执行优雅退出
//     （先停服排空请求，再关闭数据库连接）。
//
// 进程退出前会依次关闭数据库连接池、执行 logger.Sync()，
// 确保缓冲区中的日志全部落盘。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"go-example/internal/config"
	"go-example/internal/database"
	"go-example/internal/handler"
	"go-example/internal/logger"
	"go-example/internal/model"
	"go-example/internal/repository"
	"go-example/internal/router"
	"go-example/internal/server"
	"go-example/internal/service"
)

// 以下三个变量为构建期占位值，由 -ldflags 注入真实值
// （见 Makefile 的 LDFLAGS 与 Dockerfile 的 ARG/ENV）：
//
//	go build -ldflags "-X main.version=v1.0.0 -X main.gitCommit=abc123 -X main.buildTime=2026-11-06T00:00:00Z"
//
// 未注入时保留默认值，保证本地 go run 可直接运行；注入后的值会出现在
// /healthz 响应与启动日志中，用于版本溯源。
// 注意：buildTime 注入的是最后一次 git 提交时间（Makefile 特意如此取值，
// 使同提交重复构建的注入值稳定，保住 Docker 构建缓存），语义上是
// "代码最后变更时间"而非"镜像构建时刻"。
var (
	version   = "dev"
	gitCommit = "unknown"
	buildTime = "unknown"
)

// main 进程入口：完成"配置 -> 日志 -> 装配 -> 启动"的引导过程。
func main() {
	// ---- 第 1 步：解析命令行参数 ----
	var cfgPath string
	flag.StringVar(&cfgPath, "c", "configs/config.yaml", "配置文件路径，留空则使用内置默认值")
	flag.Parse()

	// ---- 第 2 步：加载并校验配置（失败即退出，不带无效配置启动服务） ----
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config failed: %v\n", err)
		os.Exit(1)
	}

	// ---- 第 3 步：初始化全局日志；Sync 放在 defer 中保证退出时刷盘 ----
	if err := logger.Init(cfg.Log); err != nil {
		fmt.Fprintf(os.Stderr, "init logger failed: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = logger.Sync() }()

	// ---- 第 4 步：依赖装配（手工装配，依赖关系一目了然，规模大时可换 wire/dig） ----
	// 数据库连接：建立连接池 + 启动探活，失败即终止（不带病启动）
	db, err := database.Open(cfg.Database)
	if err != nil {
		logger.S().Errorw("connect database failed", "error", err)
		os.Exit(1)
	}
	// 连接池在优雅退出的最后阶段关闭，保证在途请求仍能使用连接
	defer func() {
		if err := database.Close(db); err != nil {
			logger.S().Errorw("close database failed", "error", err)
		}
	}()

	// 自动迁移：按模型增量建表/建索引（不会删数据，见 database.Migrate 注释）
	if err := database.Migrate(db, &model.User{}); err != nil {
		logger.S().Errorw("migrate database failed", "error", err)
		os.Exit(1)
	}

	// 数据访问层：PostgreSQL 实现；仅跑测试时可换 NewInMemoryUserRepository()
	userRepo, err := repository.NewUserRepository(db)
	if err != nil {
		logger.S().Errorw("init repository failed", "error", err)
		os.Exit(1)
	}
	// 业务逻辑层：持有仓储接口，不关心底层存储是内存还是数据库
	userSvc := service.NewUserService(userRepo)
	// 接口层：负责参数校验与响应组装，只依赖 service
	userHandler := handler.NewUserHandler(userSvc)
	// 健康探针处理器：携带应用信息与构建期版本号
	healthHandler := handler.NewHealthHandler(cfg.App, handler.BuildInfo{
		Version:   version,
		GitCommit: gitCommit,
		BuildTime: buildTime,
	})

	// ---- 第 5 步：装配中间件与路由 ----
	engine := router.New(cfg, healthHandler, userHandler)

	// ---- 第 6 步：启动 HTTP 服务（内部监听 SIGINT/SIGTERM 并优雅退出） ----
	srv := server.New(cfg.HTTP, engine)
	logger.S().Infow("application starting",
		"app", cfg.App.Name,
		"env", cfg.App.Env,
		"version", version,
		"commit", gitCommit,
	)

	// Run 会阻塞直到收到退出信号或监听失败
	if err := srv.Run(context.Background()); err != nil {
		logger.S().Errorw("application exited with error", "error", err)
		os.Exit(1)
	}
	logger.S().Info("application exited")
}
