# 第 21 章：Docker 多阶段构建与 Compose

> 本章目标：把应用打包成非 root、小体积镜像，并用 Compose 一键启动 PostgreSQL + 应用。

---

## 21.1 先看痛点

本地能跑，不代表能部署：

- 服务器上没装 Go；
- 直接 `go run` 不方便管理；
- 数据库和应用要分别启动、配网络；
- 容器默认 root 运行，有安全风险；
- 镜像里带了源码和编译工具，体积巨大。

本章用多阶段构建和 Compose 解决。

---

## 21.2 本章你将得到

```bash
make stack-up
# 构建镜像 + 启动 PostgreSQL + 启动应用

curl localhost:8080/healthz
# {"code":0,...}

make db-down
# 停止，数据卷保留
```

---

## 21.3 新建 `Dockerfile`

```dockerfile
# ---------- 构建阶段 ----------
FROM golang:1.27-alpine AS builder

WORKDIR /src

# Go 模块代理：国内默认走 goproxy.cn
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

# 先拷贝依赖清单，充分利用镜像层缓存
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# 版本信息由 Makefile 传入
ARG VERSION=dev
ARG GIT_COMMIT=unknown
ARG BUILD_TIME=unknown

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.gitCommit=${GIT_COMMIT} -X main.buildTime=${BUILD_TIME}" \
    -o /out/server ./cmd/server

# ---------- 运行阶段 ----------
FROM alpine:3.21

# 非 root 用户 + 时区数据 + CA 证书
RUN addgroup -S app && adduser -S -G app app \
    && apk add --no-cache ca-certificates tzdata

WORKDIR /app
COPY --from=builder /out/server /app/server
COPY configs /app/configs

USER app
EXPOSE 8080

ENV TZ=Asia/Shanghai
ENTRYPOINT ["/app/server", "-c", "/app/configs/config.yaml"]
```

---

## 21.4 逐项解释

### 多阶段构建

- **builder 阶段**：`golang:1.27-alpine` 包含编译器和源码，体积大；
- **运行阶段**：`alpine:3.21` 只拷贝编译好的二进制和配置，体积小；
- 最终镜像不包含 Go 工具链和源码，攻击面更小。

### 为什么先 COPY `go.mod go.sum`

Docker 层缓存按指令内容判断。依赖清单没变时，`go mod download` 这层直接命中缓存，不用重新下载。

### `CGO_ENABLED=0`

生成静态二进制，不依赖 glibc，能在 alpine（musl）里直接运行。

### 非 root 运行

```dockerfile
RUN addgroup -S app && adduser -S -G app app
USER app
```

容器默认 root，一旦应用被攻破，攻击者拥有容器内最高权限。非 root 是最低成本的加固。

### 为什么装 `ca-certificates` 和 `tzdata`

- `ca-certificates`：应用外呼 HTTPS 时需要；
- `tzdata`：`TZ=Asia/Shanghai` 才能正确生效。

### `ENTRYPOINT` 用 exec 形式

```dockerfile
ENTRYPOINT ["/app/server", "-c", "/app/configs/config.yaml"]
```

exec 形式让进程成为 PID 1，能直接收到 `SIGTERM`，优雅退出才能生效。shell 形式（`ENTRYPOINT /app/server ...`）会多一层 shell，信号可能传不到。

---

## 21.5 新建 `compose.yaml`

```yaml
services:
  postgres:
    image: postgres:18-alpine
    container_name: go-example-postgres
    restart: unless-stopped
    environment:
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD: postgres
      POSTGRES_DB: go_example
      TZ: Asia/Shanghai
    ports:
      - "${PG_HOST_PORT:-5432}:5432"
    volumes:
      # PG18+ 必须挂到父目录：PGDATA 是 /var/lib/postgresql/18/docker
      - pgdata:/var/lib/postgresql
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres -d go_example"]
      interval: 5s
      timeout: 3s
      retries: 10

  app:
    build:
      context: .
      dockerfile: Dockerfile
      args:
        VERSION: ${VERSION:-dev}
        GIT_COMMIT: ${GIT_COMMIT:-unknown}
        BUILD_TIME: ${BUILD_TIME:-unknown}
    container_name: go-example-app
    restart: unless-stopped
    environment:
      APP_ENV: prod
      LOG_ENCODING: json
      DATABASE_HOST: postgres
      DATABASE_PASSWORD: postgres
    ports:
      - "${APP_PORT:-8080}:8080"
    depends_on:
      postgres:
        condition: service_healthy
    healthcheck:
      test: ["CMD-SHELL", "wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1"]
      interval: 10s
      timeout: 3s
      retries: 5
      start_period: 5s

volumes:
  pgdata:
```

---

## 21.6 逐项解释

### 服务名即主机名

Compose 自建网络，应用里配置：

```yaml
DATABASE_HOST: postgres
```

就能连到数据库容器，不需要知道 IP，也不经过宿主机端口。

### `depends_on` + `condition: service_healthy`

只写 `depends_on` 只能保证启动顺序，不能保证数据库就绪。加上健康检查条件，应用会在 PG 真正可用后才启动。

应用自身还有 `database.Open` 的 Ping 探活兜底，双保险。

### PG18 的挂载路径

PostgreSQL 18 镜像的 `PGDATA` 是 `/var/lib/postgresql/18/docker`。如果挂 `/var/lib/postgresql/data`，入口脚本会认为这是一个未使用的挂载点并拒绝启动。

所以挂父目录：

```yaml
- pgdata:/var/lib/postgresql
```

### 健康检查

- 数据库：`pg_isready`；
- 应用：`wget /healthz`（alpine 自带 busybox wget）。

健康检查让 `docker compose ps` 能显示 `healthy`，也供 `depends_on` 使用。

### 端口覆盖

```bash
PG_HOST_PORT=5433 APP_PORT=8081 docker compose up -d
```

宿主机端口冲突时不用改文件。

---

## 21.7 新建 `.dockerignore`

```text
bin/
.git/
.idea/
.vscode/
coverage.out
*.log
README.md
Dockerfile
.dockerignore
compose.yaml
```

减少构建上下文，加快构建，也避免把本地产物打进镜像。

---

## 21.8 运行验证

### 1. 一键启动

```bash
make stack-up
```

它等价于：

```bash
VERSION=... GIT_COMMIT=... BUILD_TIME=... docker compose up -d --build
```

### 2. 查看状态

```bash
docker compose ps
```

两个服务都应是 `healthy`。

### 3. 验证接口

```bash
curl -s localhost:8080/healthz | jq
curl -s localhost:8080/api/v1/users/1 | jq
```

### 4. 查看日志

```bash
make logs
```

应看到 JSON 格式日志，且带 `trace_id`。

### 5. 停止

```bash
make db-down
```

数据卷保留，下次启动数据还在。

### 6. 清空数据（危险）

```bash
make db-reset
```

会删除 `pgdata` 卷，所有数据丢失。

### 7. 仅构建镜像

```bash
make docker
docker images | grep go-example
```

观察镜像体积，应该只有几十 MB（不含 Go 工具链）。

---

## 21.9 常见坑

### 坑 1：容器内连 `127.0.0.1`

容器里的 `127.0.0.1` 是容器自己。连宿主机数据库要改 `DATABASE_HOST=host.docker.internal`（macOS/Windows）或宿主机 IP（Linux）。用 Compose 时直接写服务名 `postgres`。

### 坑 2：PG18 挂载路径错误

挂 `/var/lib/postgresql/data` 会启动失败。用 `/var/lib/postgresql`。

### 坑 3：`ENTRYPOINT` 用 shell 形式

信号传不到应用，优雅退出失效。用 exec 数组形式。

### 坑 4：镜像里没有时区数据

`TZ=Asia/Shanghai` 不生效，日志时间差 8 小时。安装 `tzdata`。

### 坑 5：构建缓存失效

`BUILD_TIME` 用当前时间会导致每次构建都重新编译。用 git 提交时间（第 20 章）。

### 坑 6：`depends_on` 不等于就绪

只保证启动顺序。必须配合 `healthcheck` + `condition: service_healthy`。

---

## 21.10 练习

1. 把应用镜像改成 `scratch` 基础镜像，思考需要哪些额外文件。
2. 给 compose 增加 `adminer` 或 `pgadmin` 服务，方便查看数据库。
3. 思考：生产环境为什么建议用 K8s 而不是 Compose？

---

## 21.11 本章验收

- [ ] `make stack-up` 一键启动；
- [ ] 两个服务都是 healthy；
- [ ] 接口可访问，日志是 JSON；
- [ ] 容器以非 root 运行；
- [ ] `make db-down` 后数据保留。

下一章，我们总结如何在这个脚手架上继续扩展。
