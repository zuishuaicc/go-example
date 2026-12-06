# 第 02 章：Gin 起步与健康检查

> 本章目标：引入 Gin，跑通第一个 HTTP 接口 `/healthz`，并理解 `gin.New()` 与 `gin.Default()` 的区别。

---

## 2.1 本章你将得到

一个监听 `:8080` 的 HTTP 服务：

```bash
curl -s localhost:8080/healthz
# {"status":"up"}
```

---

## 2.2 引入 Gin

在项目根目录执行：

```bash
go get github.com/gin-gonic/gin@v1.12.0
go mod tidy
```

`go.mod` 的 `require` 中会出现 Gin。`go.sum` 记录依赖校验和，两者都要提交到 git。

> 国内网络如果下载慢，可以设置代理：
>
> ```bash
> go env -w GOPROXY=https://goproxy.cn,direct
> ```

---

## 2.3 写第一个接口

把 `cmd/server/main.go` 改成：

```go
// Command server 是 go-example 服务的可执行入口。
package main

import (
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
)

func main() {
	// gin.New() 创建一个不带默认中间件的引擎
	engine := gin.New()

	// 注册健康检查路由
	engine.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "up",
		})
	})

	// 启动 HTTP 服务，监听 :8080
	if err := engine.Run(":8080"); err != nil {
		fmt.Fprintf(os.Stderr, "server exited: %v\n", err)
		os.Exit(1)
	}
}
```

几个新面孔：

| 名字 | 作用 |
|------|------|
| `gin.New()` | 创建引擎，不自动挂 Logger/Recovery |
| `engine.GET(path, handler)` | 注册 GET 路由 |
| `gin.Context` | 一次请求的上下文，读写请求/响应都靠它 |
| `gin.H` | `map[string]any` 的别名，用来快速拼 JSON |
| `engine.Run(addr)` | 内部创建 `http.Server` 并 `ListenAndServe` |

---

## 2.4 运行并验证

启动：

```bash
go run ./cmd/server
```

看到 Gin 的启动日志后，另开一个终端：

```bash
curl -i localhost:8080/healthz
```

预期：

```text
HTTP/1.1 200 OK
Content-Type: application/json; charset=utf-8
...

{"status":"up"}
```

按 `Ctrl+C` 停止服务。

---

## 2.5 为什么用 `gin.New()` 而不是 `gin.Default()`

`gin.Default()` 等价于：

```go
engine := gin.New()
engine.Use(gin.Logger(), gin.Recovery())
```

它自带两个中间件，看起来很方便，但本项目后面会**自己实现**访问日志和 panic 恢复，原因有三：

1. 默认 `gin.Logger()` 是文本格式，无法接入结构化日志平台；
2. 默认 `gin.Recovery()` 只返回 500 空响应，不符合统一响应体；
3. 两套 Logger 同时存在会重复打日志。

所以从第一天起就用 `gin.New()`，把中间件控制权握在自己手里。

---

## 2.6 常见坑

### 坑 1：端口被占用

```text
listen tcp :8080: bind: address already in use
```

查占用进程：

```bash
lsof -i :8080
```

或者临时换端口：`engine.Run(":8081")`。

### 坑 2：`gin.H` 的 key 顺序

`gin.H` 是 map，JSON 序列化后 key 顺序不保证。需要稳定顺序时用 struct，而不是 map。

### 坑 3：生产模式

`gin.New()` 默认是 debug 模式，会打印路由表。生产环境要调 `gin.SetMode(gin.ReleaseMode)`，这个我们会在第 05 章接配置时处理。

### 坑 4：`engine.Run` 的错误被忽略

`engine.Run` 返回 error，端口占用时会返回。不要写 `_ = engine.Run(...)`，否则启动失败你都不知道原因。

---

## 2.7 练习

1. 增加 `GET /readyz`，返回 `{"ready":true}`。
2. 给 `/healthz` 加上 `app` 和 `version` 字段（先写死）。
3. 把监听地址抽成一个常量，思考：如果要从环境变量读取，应该怎么改？（第 05 章会给答案）

---

## 2.8 本章验收

- [ ] `curl localhost:8080/healthz` 返回 200 与 JSON；
- [ ] 你能说出 `gin.New()` 和 `gin.Default()` 的差别；
- [ ] 你能解释 `gin.Context` 在请求中的作用。

下一章，我们把散落在 handler 里的 JSON 结构统一起来。
