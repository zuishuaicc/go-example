# ---------- 构建阶段 ----------
FROM golang:1.27-alpine AS builder

WORKDIR /src

# Go 模块代理：国内网络默认走 goproxy.cn，保证容器内 go mod download 可达；
# 海外构建传 --build-arg GOPROXY=https://proxy.golang.org,direct 即可切换
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

# 先拷贝依赖清单，充分利用镜像层缓存（依赖不变则此层不重建）
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# 版本信息：BUILD_TIME 由 Makefile 传入 git 提交时间（而非当前时间），
# 保证同一提交重复构建时此 ARG 值不变 → 本层缓存可命中，不产生重复缓存
ARG VERSION=dev
ARG GIT_COMMIT=unknown
ARG BUILD_TIME=unknown

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.gitCommit=${GIT_COMMIT} -X main.buildTime=${BUILD_TIME}" \
    -o /out/server ./cmd/server

# ---------- 运行阶段 ----------
FROM alpine:3.21

# 非 root 用户运行 + 时区数据 + CA 证书（HTTPS 外呼需要）
RUN addgroup -S app && adduser -S -G app app \
    && apk add --no-cache ca-certificates tzdata

WORKDIR /app
COPY --from=builder /out/server /app/server
COPY configs /app/configs

USER app
EXPOSE 8080

ENV TZ=Asia/Shanghai
ENTRYPOINT ["/app/server", "-c", "/app/configs/config.yaml"]
