# 第 20 章：Makefile 与版本注入

> 本章目标：把构建、测试、运行、Docker 等命令固化到 Makefile，并在编译时注入版本信息。

---

## 20.1 先看痛点

现在每次都要记：

```bash
go build -trimpath -ldflags "..." -o bin/go-example ./cmd/server
```

- 命令太长，容易敲错；
- 版本号、commit、构建时间没有注入，线上不知道跑的是哪个版本；
- 团队成员命令不统一。

本章用 Makefile 解决。

---

## 20.2 本章你将得到

```bash
make help      # 查看全部命令
make build     # 编译到 bin/
make test      # 跑测试
make run       # 本地启动
make dev       # 热重载（需安装 air）
make docker    # 构建镜像
```

编译后的 `/healthz` 会显示真实版本：

```json
{"version":"v1.0.0","git_commit":"2e372bc","build_time":"2026-11-06T00:00:00Z"}
```

---

## 20.3 先给 `main` 加版本变量

`cmd/server/main.go`：

```go
// 构建期占位值，由 -ldflags 注入。
var (
	version   = "dev"
	gitCommit = "unknown"
	buildTime = "unknown"
)
```

传给健康检查：

```go
healthHandler := handler.NewHealthHandler(cfg.App, handler.BuildInfo{
	Version:   version,
	GitCommit: gitCommit,
	BuildTime: buildTime,
})
```

启动日志也带上：

```go
logger.S().Infow("application starting",
	"app", cfg.App.Name,
	"env", cfg.App.Env,
	"version", version,
	"commit", gitCommit,
)
```

---

## 20.4 新建 `Makefile`

```make
APP        := go-example
BIN_DIR    := bin
CMD        := ./cmd/server

# 版本信息注入（非 git 仓库时自动降级）
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
# BUILD_TIME 取最后一次 git 提交时间（UTC），而不是当前时间：
# 同一提交重复构建时值不变，Docker 构建缓存才能命中。
BUILD_TIME ?= $(shell TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u '+%Y-%m-%dT%H:%M:%SZ')
LDFLAGS    := -s -w \
	-X main.version=$(VERSION) \
	-X main.gitCommit=$(GIT_COMMIT) \
	-X main.buildTime=$(BUILD_TIME)

.PHONY: build run dev test cover vet lint tidy docker clean db-up stack-up db-down db-reset logs prune help

help: ## 查看所有可用命令
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'

db-up: ## 仅启动本地 PostgreSQL（Docker）
	docker compose up -d postgres

stack-up: ## 构建应用镜像并启动整套（PostgreSQL + 应用）
	VERSION=$(VERSION) GIT_COMMIT=$(GIT_COMMIT) BUILD_TIME=$(BUILD_TIME) \
	docker compose up -d --build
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

test: ## 运行测试
	go test ./... -count=1

cover: ## 运行测试并输出覆盖率
	go test ./... -count=1 -coverprofile=coverage.out && go tool cover -func=coverage.out

vet: ## 静态检查
	go vet ./...

lint: ## golangci-lint（需本地安装）
	golangci-lint run ./...

docker: ## 构建 Docker 镜像
	docker build -f Dockerfile \
		--build-arg VERSION=$(VERSION) \
		--build-arg GIT_COMMIT=$(GIT_COMMIT) \
		--build-arg BUILD_TIME=$(BUILD_TIME) \
		-t $(APP):$(VERSION) .
	docker image prune -f

clean: ## 清理构建产物
	rm -rf $(BIN_DIR) tmp coverage.out

prune: ## 清理空悬镜像 + 构建缓存压到 4GB 以内
	docker image prune -f
	docker builder prune --max-used-space 4GB -f
```

> `db-up`、`stack-up` 依赖第 21 章的 `compose.yaml`。本章可以先只验证 `build/test/run`。

---

## 20.5 逐项解释

### `LDFLAGS`

```make
-ldflags "-s -w -X main.version=$(VERSION) ..."
```

- `-s -w`：去掉符号表和调试信息，二进制更小；
- `-X main.version=...`：把字符串值注入 `main` 包的变量；
- 变量必须是 `var`，不能是 `const`。

### `BUILD_TIME` 为什么取 git 提交时间

如果取 `date`，每次构建值都变：

- 二进制内容变；
- Docker 的 `go build` 层缓存永远失效；
- 每次多产生几百 MB 构建缓存。

取最后一次提交时间，同一提交重复构建值稳定，缓存能命中。语义上它是“代码最后变更时间”，不是“镜像构建时刻”。

### `-trimpath`

去掉构建机器的绝对路径，保证不同机器构建出的二进制一致，也避免泄露本地目录结构。

### `CGO_ENABLED=0`

生成静态二进制，方便在 `alpine` 等精简镜像中运行。

### `make help`

利用 `##` 注释自动生成帮助：

```bash
make help
#   build      编译二进制到 bin/
#   run        本地运行
#   dev        本地热重载（air，需先安装）
#   test       运行测试
#   ...
```

---

## 20.6 运行验证

### 1. 查看帮助

```bash
make help
```

### 2. 编译

```bash
make build
ls -lh bin/go-example
```

### 3. 运行编译产物

```bash
./bin/go-example -c configs/config.yaml
```

### 4. 验证版本注入

```bash
curl -s localhost:8080/healthz | jq '.data | {version, git_commit, build_time}'
```

预期：

```json
{
  "version": "2e372bc",
  "git_commit": "2e372bc",
  "build_time": "2026-11-06T00:00:00Z"
}
```

（`VERSION` 来自 `git describe`，没有 tag 时就是 commit 短哈希。）

### 5. 测试与静态检查

```bash
make test       # 普通测试
make test-race  # 开启竞态检测
make vet        # go vet
```

### 6. 一条命令复现 CI

```bash
make ci
```

它依次执行：`gofmt` 检查 → `go vet` → `go test -race` → `go build`。提交前跑一遍，基本不会在 CI 上翻车。

仓库还提供了 `.github/workflows/ci.yml`，在 GitHub 上自动执行同样的 Go 检查。它**只负责 Go 校验**，只包含一个 job：

| job | 内容 |
|-----|------|
| `go` | `gofmt` 检查、`go vet`、`go build`、`go test -race` |

PR 和推送到 `main/master` 都会触发；同一分支的新推送会取消旧任务，节省 CI 额度。

### 7. 本地热重载（可选）

改一行代码就要 `Ctrl+C` 再 `make run`，调试时很打断节奏。可以用 [Air](https://github.com/air-verse/air) 监听文件变化，自动重新编译并重启。

安装：

```bash
go install github.com/air-verse/air@latest
```

`go install` 会把 `air` 放到 `$(go env GOPATH)/bin`。如果提示 `air: command not found`，把它加入 `PATH`：

```bash
export PATH="$(go env GOPATH)/bin:$PATH"
```

仓库根目录的 `.air.toml` 已经配好，核心配置：

```toml
root = "."
tmp_dir = "tmp"

[build]
cmd = "go build -o ./tmp/main ./cmd/server"
entrypoint = ["./tmp/main", "-c", "configs/config.yaml"]
include_ext = ["go", "yaml", "yml"]
exclude_dir = [".git", ".github", "bin", "tmp", "docs", "node_modules"]
send_interrupt = true
kill_delay = 1500
```

启动（服务依赖 PostgreSQL，先确保数据库在跑）：

```bash
make db-up   # 已有可用 PostgreSQL 时可跳过
make dev
```

保存 Go 代码后，终端会显示重新编译并重启；保存 `configs/*.yaml` 也会触发。`tmp/` 已加入 `.gitignore`，Air 退出时会自动清理。

几个细节：

- `entrypoint` 第一项是可执行文件，后面跟启动参数，和 `make run` 行为一致；
- `docs/`、`node_modules/` 被排除，不会因为文档或前端依赖变化而重启；
- `send_interrupt = true`：Air 先发 `SIGINT`，服务走第 18 章的优雅退出，再启动新进程；
- Air 只用于本地开发，CI 和 Docker 仍然使用 `go build` 或编译好的二进制。

---

## 20.7 常见坑

### 坑 1：变量不是 `main` 包

`-X` 只能注入 `main` 包的变量。如果你的变量在 `internal/version`，路径要写 `go-example/internal/version.Version`。

### 坑 2：变量被编译器优化掉

未使用的变量可能被优化。确保它被引用（如传给 `BuildInfo`）。

### 坑 3：`BUILD_TIME` 用了当前时间

会破坏 Docker 缓存。用 git 提交时间。

### 坑 4：Makefile 用空格缩进

Makefile 的命令行必须用 **Tab** 缩进，空格会报 `missing separator`。

### 坑 5：`make run` 的工作目录

`make run` 默认在项目根目录执行，`-c configs/config.yaml` 才能找到配置。在子目录执行 make 可能失败。

---

## 20.8 练习

1. 阅读 `make ci` 的实现，思考为什么格式检查要用 `gofmt -l` 而不是直接 `gofmt -w`。
2. 给 CI 增加一个步骤：构建 Docker 镜像但不推送，验证 Dockerfile 可编译。
3. 思考：为什么 `VERSION` 用 `?=` 而不是 `=`？怎样在命令行覆盖？
4. 把 `.air.toml` 的 `delay` 改成 `0`，连续保存几次，观察重启频率的变化。

---

## 20.9 本章验收

- [ ] `make help` 能列出命令；
- [ ] `make build` 生成 `bin/go-example`；
- [ ] `/healthz` 显示注入的版本；
- [ ] `make test`、`make test-race`、`make vet`、`make ci` 通过；
- [ ] （可选）`make dev` 能热重载，保存 Go 文件后服务自动重启；
- [ ] 你能解释 `BUILD_TIME` 的缓存设计。

下一章，我们把应用装进 Docker。
