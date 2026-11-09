APP        := go-example
BIN_DIR    := bin
CMD        := ./cmd/server

# 版本信息注入（非 git 仓库时自动降级为 dev/unknown）
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u '+%Y-%m-%dT%H:%M:%SZ')
LDFLAGS    := -s -w \
	-X main.version=$(VERSION) \
	-X main.gitCommit=$(GIT_COMMIT) \
	-X main.buildTime=$(BUILD_TIME)

.PHONY: build run test cover vet lint tidy docker clean db-up stack-up db-down db-reset logs help

help: ## 查看所有可用命令
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'

db-up: ## 仅启动本地 PostgreSQL（Docker）
	docker compose up -d postgres

stack-up: ## 构建应用镜像并启动整套（PostgreSQL + 应用）
	VERSION=$(VERSION) GIT_COMMIT=$(GIT_COMMIT) BUILD_TIME=$(BUILD_TIME) \
	docker compose up -d --build

logs: ## 查看 compose 全部服务日志
	docker compose logs -f --tail=100

db-down: ## 停止 compose 全部服务（数据卷保留）
	docker compose down

db-reset: ## 停止并清空数据卷（危险：数据将被删除）
	docker compose down -v

tidy: ## 整理依赖
	go mod tidy

build: ## 编译二进制到 bin/
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/$(APP) $(CMD)

run: ## 本地运行
	go run $(CMD) -c configs/config.yaml

test: ## 运行测试
	go test ./... -count=1

cover: ## 运行测试并输出覆盖率
	go test ./... -count=1 -coverprofile=coverage.out && go tool cover -func=coverage.out

vet: ## 静态检查
	go vet ./...

lint: ## golangci-lint（需本地安装）
	golangci-lint run ./...

docker: ## 构建 Docker 镜像（显式指定根目录的 Dockerfile）
	docker build -f Dockerfile \
		--build-arg VERSION=$(VERSION) \
		--build-arg GIT_COMMIT=$(GIT_COMMIT) \
		--build-arg BUILD_TIME=$(BUILD_TIME) \
		-t $(APP):$(VERSION) .

clean: ## 清理构建产物
	rm -rf $(BIN_DIR) coverage.out
