# 第 10 章：Service 业务逻辑层

> 本章目标：把业务规则从 handler 和 repository 中抽出来，建立不依赖 HTTP、可独立测试的 service 层。

---

## 10.1 先看痛点

如果把业务规则写在 handler：

```go
func (h *UserHandler) Create(c *gin.Context) {
	// 解析参数
	// 查邮箱是否存在
	// 判断分页大小
	// 拼响应
}
```

会导致：

- 想写单元测试，必须构造 `gin.Context`；
- 换一个入口（gRPC、定时任务）就要复制一遍规则；
- 规则散落，改一处漏一处。

本章把规则收拢到 service。

---

## 10.2 本章你将得到

```go
type UserService struct {
	repo repository.UserRepository
}

func (s *UserService) GetUser(ctx context.Context, id int64) (*model.User, error)
func (s *UserService) ListUsers(ctx context.Context, page, size int) ([]*model.User, int, error)
func (s *UserService) CreateUser(ctx context.Context, in CreateUserInput) (*model.User, error)
```

它只依赖仓储接口，不 import gin，不写响应。

---

## 10.3 新建 `internal/service/user.go`

```go
// Package service 业务逻辑层（领域服务）。
package service

import (
	"context"
	"errors"

	"go-example/internal/errno"
	"go-example/internal/model"
	"go-example/internal/repository"
)

// maxPageSize 单页最大条数，防止一次拉取全表。
const maxPageSize = 100

// UserService 用户业务逻辑，持有仓储接口。
type UserService struct {
	repo repository.UserRepository
}

func NewUserService(repo repository.UserRepository) *UserService {
	return &UserService{repo: repo}
}

// GetUser 查询单个用户。
func (s *UserService) GetUser(ctx context.Context, id int64) (*model.User, error) {
	return s.repo.GetByID(ctx, id)
}

// NormalizePagination 把外部传入的分页参数归一化到合法区间。
// 导出它，是为了让 handler 能把“实际生效的值”回显给前端。
func NormalizePagination(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > maxPageSize {
		size = maxPageSize
	}
	return page, size
}

// ListUsers 分页查询用户列表，对越界参数做归一化。
func (s *UserService) ListUsers(ctx context.Context, page, size int) ([]*model.User, int, error) {
	page, size = NormalizePagination(page, size)

	users, total, err := s.repo.List(ctx, (page-1)*size, size)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// CreateUserInput 创建用户的业务入参。
type CreateUserInput struct {
	Name  string
	Email string
	Age   int
}

// CreateUser 创建用户，业务规则：邮箱全局唯一。
func (s *UserService) CreateUser(ctx context.Context, in CreateUserInput) (*model.User, error) {
	existing, err := s.repo.GetByEmail(ctx, in.Email)
	if err != nil && !errors.Is(err, errno.ErrUserNotFound) {
		return nil, err
	}
	if existing != nil {
		return nil, errno.ErrUserExists
	}

	u := &model.User{Name: in.Name, Email: in.Email, Age: in.Age}
	if err := s.repo.Create(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
}
```

---

## 10.4 逐项解释

### 为什么 `CreateUserInput` 不直接用 handler 的请求结构

handler 的请求结构带 `binding` 标签，属于 HTTP 契约：

```go
type createUserReq struct {
	Name string `json:"name" binding:"required,min=2,max=64"`
}
```

service 的入参属于业务契约，不应该知道 JSON 和 validator。分开之后：

- 换 gRPC 入口时，service 不用改；
- service 的单元测试不用构造 JSON；
- 两层可以独立演进。

### 分页归一化的意义

```go
page, size = NormalizePagination(page, size)
```

这是防御性编程：

- 调用方传 `page=0`，按第 1 页处理；
- 传 `size=100000`，压到 100，保护数据库和网络；
- 任何输入都不会导致报错或全表扫描。

把归一化抽成导出函数，是因为 handler 需要回显**实际生效的** `page`/`size`。如果 handler 回显原始入参，前端会看到 `page=0&size=1000` 却只拿到第 1 页 100 条，分页组件会算错总页数。第 11 章会用到这个函数。

### 为什么 `GetUser` 直接透传

查询类操作没有业务规则，service 不需要额外处理。透传可以让代码保持简洁；如果以后要加缓存、权限校验，再在这里扩展。

### 邮箱查重的错误处理

```go
existing, err := s.repo.GetByEmail(ctx, in.Email)
if err != nil && !errors.Is(err, errno.ErrUserNotFound) {
	return nil, err
}
```

- `ErrUserNotFound`：正常分支，继续创建；
- 其他错误（连接失败、SQL 错误）：直接上抛，由上层返回 500；
- `existing != nil`：邮箱已存在，返回 `ErrUserExists`。

注意：即使这里查重通过，并发下仍可能被另一个请求抢先插入。所以数据库层还要有唯一索引兜底（第 15 章）。

---

## 10.5 运行验证

先编译：

```bash
go build ./...
```

此时 service 还没被调用。可以先写一个最小测试 `internal/service/user_test.go`：

```go
package service

import (
	"context"
	"errors"
	"testing"

	"go-example/internal/errno"
	"go-example/internal/repository"
)

func TestCreateUserConflict(t *testing.T) {
	svc := NewUserService(repository.NewInMemoryUserRepository())
	_, err := svc.CreateUser(context.Background(), CreateUserInput{
		Name:  "Alice2",
		Email: "alice@example.com",
	})
	if !errors.Is(err, errno.ErrUserExists) {
		t.Fatalf("err = %v, want ErrUserExists", err)
	}
}
```

```bash
go test ./internal/service -v
```

仓库里的 `internal/service/user_test.go` 还包含 `NormalizePagination` 的表驱动用例（`page=0`、`size=1000` 等边界），可以对照阅读。

---

## 10.6 常见坑

### 坑 1：service 里 import gin

一旦 import gin，service 就绑死 HTTP，无法复用到 gRPC / 定时任务。**service 只接收 context 和业务入参，返回领域对象和 error。**

### 坑 2：service 里写 `c.JSON`

同上。响应是 handler 的职责。

### 坑 3：把 `errno.ErrUserNotFound` 当成系统错误

它既是业务错误，也是仓储的“未命中”信号。用 `errors.Is` 判断，不要用 `==`（错误可能被包装）。

### 坑 4：分页参数不限制上限

`size=1000000` 会一次拉全表，打爆内存和数据库。上限是必须的。

---

## 10.7 练习

1. 给 `CreateUser` 增加规则：年龄必须小于 150，否则返回一个新的 `ErrUserInvalidAge`。
2. 给 `ListUsers` 增加按姓名过滤的参数，思考接口和仓储怎么改。
3. 思考：如果创建用户需要同时写 `users` 和 `user_profiles` 两张表，事务应该放在哪一层？

---

## 10.8 本章验收

- [ ] `go build ./...` 通过；
- [ ] service 不 import gin；
- [ ] 你能解释分页归一化的三个分支；
- [ ] 你能解释邮箱查重与数据库唯一索引的关系。

下一章，我们把 service 接到 HTTP 上。
