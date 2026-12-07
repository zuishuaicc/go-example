APP        := go-example
BIN_DIR    := bin
CMD        := ./cmd/server

# 版本信息注入（非 git 仓库时自动降级为 dev/unknown）
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
# BUILD_TIME 取最后一次 git 提交时间（UTC），而不是当前时间：
# 值只随提交变化，同一提交重复构建时保持不变，Dockerfile 里用到它的
# go build 层才能命中缓存。若用 date，每次构建该值都变 → 缓存永久失效
# → 每次多产生约 313MB 构建缓存且永不过期（本机曾累积 14 条重复记录）。
BUILD_TIME ?= $(shell TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u '+%Y-%m-%dT%H:%M:%SZ')
LDFLAGS    := -s -w \
	-X main.version=$(VERSION) \
	-X main.gitCommit=$(GIT_COMMIT) \
	-X main.buildTime=$(BUILD_TIME)

.PHONY: build run dev test test-race ci fmt cover vet lint tidy docker clean db-up stack-up db-down db-reset logs prune help docs-dev docs-build docs-preview

help: ## 查看所有可用命令
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'

db-up: ## 仅启动本地 PostgreSQL（Docker）
	docker compose up -d postgres

stack-up: ## 构建应用镜像并启动整套（PostgreSQL + 应用）
	VERSION=$(VERSION) GIT_COMMIT=$(GIT_COMMIT) BUILD_TIME=$(BUILD_TIME) \
	docker compose up -d --build
	# 方案1：同名镜像重建会把旧镜像顶成空悬（<none>），构建后立即清掉。
	# docker image prune -f 只删"无任何容器引用且无 tag"的镜像，正在使用的一律不碰。
	docker image prune -f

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

dev: ## 本地热重载（air，需先安装）
	@command -v air >/dev/null 2>&1 || { echo "未安装 air，请执行：go install github.com/air-verse/air@latest"; exit 1; }
	air -c .air.toml

docs-dev: ## 启动 VitePress 文档开发服务器
	cd docs && pnpm dev

docs-build: ## 构建 VitePress 静态站点
	cd docs && pnpm build

docs-preview: ## 预览已构建的文档站点
	cd docs && pnpm preview

test: ## 运行测试
	go test ./... -count=1

test-race: ## 运行测试并开启竞态检测（CI 使用）
	go test ./... -count=1 -race

fmt: ## 格式化 Go 代码
	gofmt -w .

ci: ## 本地复现 CI：格式检查 + vet + 竞态测试 + 构建
	@unformatted="$$(gofmt -l . | grep -v '^docs/' || true)"; \
	if [ -n "$$unformatted" ]; then \
		echo "以下文件未格式化，请运行 gofmt -w ."; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go vet ./...
	go test ./... -count=1 -race
	go build ./...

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
	# 方案1：VERSION 未变时重复构建会顶掉同名 tag，旧镜像变空悬，构建后立即清掉
	docker image prune -f

clean: ## 清理构建产物
	rm -rf $(BIN_DIR) tmp coverage.out

prune: ## 清理空悬镜像 + 把构建缓存压到 4GB 以内（超出自动删最久未用的）
	docker image prune -f
	# 按额度清理（比全清优雅）：只在超过 4GB 时回收，且优先删最久未用的记录，
	# 近期构建的缓存得以保留，不会像 docker builder prune -f 那样让下次构建变慢
	docker builder prune --max-used-space 4GB -f
