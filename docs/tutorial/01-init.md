# 第 01 章：初始化工程与目录约定

> 本章目标：从空目录开始，建立一个能编译、能运行的 Go 工程骨架，并理解为什么要这样分目录。

---

## 1.1 本章你将得到

```text
go-example/
├── cmd/
│   └── server/
│       └── main.go
├── internal/
└── go.mod
```

验收命令：

```bash
go run ./cmd/server
# 输出：go-example starting...
```

---

## 1.2 创建项目并初始化模块

新建一个空目录（名字可以自取，教程统一用 `go-example`）：

```bash
mkdir go-example
cd go-example
go mod init go-example
```

`go mod init` 会生成 `go.mod`：

```go
module go-example

go 1.27
```

### 关于模块名

`module go-example` 决定了项目内 import 的前缀。后面你会看到：

```go
import "go-example/internal/config"
```

如果你把模块名改成 `github.com/yourname/go-example`，那么所有 import 都要跟着改。**建议先跟教程保持一致，最后再统一替换。**

---

## 1.3 建立目录骨架

```bash
mkdir -p cmd/server
mkdir -p internal/{config,logger,database,errno,response,middleware,model,repository,service,handler,router,server}
mkdir -p configs
```

先不用管每个目录具体放什么，下一章开始会逐个填充。

### 为什么是 `cmd/` 和 `internal/`

| 目录 | 作用 |
|------|------|
| `cmd/` | 可执行程序入口。一个项目可能有多个二进制（server、worker、cli），每个一个子目录 |
| `internal/` | Go 的“私有包”机制：`internal` 下的包只能被本项目引用，外部模块无法 import |

`internal` 是 Go 官方支持的访问控制。把业务代码放进去，可以避免被其他项目误依赖，也方便未来重构。

---

## 1.4 写第一个入口

创建 `cmd/server/main.go`：

```go
// Command server 是 go-example 服务的可执行入口。
package main

import "fmt"

func main() {
	fmt.Println("go-example starting...")
}
```

只有 6 行，但已经是一个合法的 Go 程序。

---

## 1.5 运行

在项目根目录执行：

```bash
go run ./cmd/server
```

预期输出：

```text
go-example starting...
```

也可以先编译再运行：

```bash
go build -o bin/server ./cmd/server
./bin/server
```

两条命令输出一致。

---

## 1.6 这一步为什么值得单独一章

很多教程会直接甩出一个完整项目，新手第一反应是“文件太多了，不知道从哪看”。我们刻意先建立一个**最小可运行单元**，再逐层加东西。这样做有三个好处：

1. 每一步都能运行，出错时容易定位是刚加的哪部分；
2. 你能亲眼看到目录是如何“长出来”的，而不是面对一个成品猜结构；
3. 后面每加一个包，都能回答“它为什么必须存在”。

---

## 1.7 常见坑

### 坑 1：在错误的目录执行 `go run`

`go run ./cmd/server` 必须在**项目根目录**（有 `go.mod` 的那一层）执行。在 `cmd/server` 里执行会找不到模块。

### 坑 2：模块名和 import 路径不一致

如果你把 `module` 改成 `github.com/xxx/go-example`，但代码里还写 `go-example/internal/...`，编译会报：

```text
no required module provides package go-example/internal/...
```

改模块名时，记得全局替换 import 前缀。

### 坑 3：Go 版本

`go.mod` 里的 `go 1.27` 表示最低 Go 版本。如果你的本机版本更低，会提示升级。用 `go version` 确认。

---

## 1.8 练习

1. 把输出改成 `go-example starting at <当前时间>`，提示：`time.Now().Format(time.RFC3339)`。
2. 新增一个 `cmd/worker/main.go`，输出 `worker starting...`，并分别运行两个入口。
3. 思考：如果把 `internal` 改成 `pkg`，外部项目能不能 import？为什么？

---

## 1.9 本章验收

- [ ] `go run ./cmd/server` 能输出启动文案；
- [ ] 目录结构与 1.1 一致；
- [ ] 你能解释 `cmd/` 和 `internal/` 的区别。

下一章，我们引入 Gin，让这个程序真正能响应 HTTP 请求。
