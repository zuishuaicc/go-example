# 第 09 章：仓储接口与内存实现

> 本章目标：定义 `UserRepository` 接口，并先用内存实现把业务跑通，暂不依赖数据库。

---

## 9.1 为什么要先做内存实现

如果一开始就接 PostgreSQL，你会同时面对：

- 数据库没装好；
- 连接串写错；
- 表还没建；
- 业务逻辑还没验证。

任何一个环节出问题，都很难判断是 SQL 错了还是业务错了。

本章先用内存实现，把 service / handler / 路由整条链路跑通。等业务稳定了，第 15 章再换成 PostgreSQL，**上层代码一行不用改**。

这就是“面向接口编程”的价值。

---

## 9.2 本章你将得到

```go
type UserRepository interface {
	GetByID(ctx context.Context, id int64) (*model.User, error)
	GetByEmail(ctx context.Context, email string) (*model.User, error)
	List(ctx context.Context, offset, limit int) ([]*model.User, int, error)
	Create(ctx context.Context, u *model.User) error
}
```

以及一个可直接使用的内存实现。

---

## 9.3 新建 `internal/repository/user.go`

```go
// Package repository 数据访问层（仓储层）。
package repository

import (
	"context"
	"sync"
	"time"

	"go-example/internal/errno"
	"go-example/internal/model"
)

// UserRepository 用户仓储接口。
type UserRepository interface {
	// GetByID 按 ID 查询单个用户；不存在返回 errno.ErrUserNotFound。
	GetByID(ctx context.Context, id int64) (*model.User, error)

	// GetByEmail 按邮箱查询单个用户，用于创建前查重。
	GetByEmail(ctx context.Context, email string) (*model.User, error)

	// List 分页查询：offset 偏移量、limit 条数，返回列表、总数、错误。
	List(ctx context.Context, offset, limit int) ([]*model.User, int, error)

	// Create 写入新用户，成功后回填 ID 与 CreatedAt。
	Create(ctx context.Context, u *model.User) error
}

// NewInMemoryUserRepository 构造内存版仓储，并预置演示用户 Alice。
func NewInMemoryUserRepository() UserRepository {
	repo := &memoryUserRepo{users: make(map[int64]*model.User)}
	_ = repo.Create(context.Background(), &model.User{
		Name:  "Alice",
		Email: "alice@example.com",
		Age:   28,
	})
	return repo
}

type memoryUserRepo struct {
	mu    sync.RWMutex
	seq   int64
	users map[int64]*model.User
}

func (r *memoryUserRepo) GetByID(_ context.Context, id int64) (*model.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	u, ok := r.users[id]
	if !ok {
		return nil, errno.ErrUserNotFound
	}
	cp := *u
	return &cp, nil
}

func (r *memoryUserRepo) GetByEmail(_ context.Context, email string) (*model.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, u := range r.users {
		if u.Email == email {
			cp := *u
			return &cp, nil
		}
	}
	return nil, errno.ErrUserNotFound
}

func (r *memoryUserRepo) List(_ context.Context, offset, limit int) ([]*model.User, int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	all := make([]*model.User, 0, len(r.users))
	for _, u := range r.users {
		cp := *u
		all = append(all, &cp)
	}
	sortUsersByID(all)

	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	if limit < 0 {
		limit = 0
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

func (r *memoryUserRepo) Create(_ context.Context, u *model.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	// 邮箱唯一性在锁内检查，等价于数据库唯一索引
	for _, existing := range r.users {
		if existing.Email == u.Email {
			return errno.ErrUserExists
		}
	}

	r.seq++
	u.ID = r.seq
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now()
	}
	cp := *u
	r.users[u.ID] = &cp
	return nil
}

// sortUsersByID 按 ID 升序排序。
func sortUsersByID(users []*model.User) {
	for i := 1; i < len(users); i++ {
		for j := i; j > 0 && users[j].ID < users[j-1].ID; j-- {
			users[j], users[j-1] = users[j-1], users[j]
		}
	}
}
```

---

## 9.4 逐项解释

### 为什么接口方法第一个参数是 `context.Context`

- 可以传递超时和取消信号；
- PostgreSQL 实现会把它透传给驱动，客户端断开后 SQL 自动取消；
- 即使内存实现用不到，也保留参数，保证接口契约一致。

### 为什么“不存在”返回 `ErrUserNotFound` 而不是 `(nil, nil)`

如果返回 `(nil, nil)`，调用方必须判空：

```go
u, err := repo.GetByID(ctx, id)
if err != nil { ... }
if u == nil { ... }
```

如果统一返回错误，调用方只需：

```go
u, err := repo.GetByID(ctx, id)
if errors.Is(err, errno.ErrUserNotFound) { ... }
```

语义更清晰，也不容易漏判。

### 为什么返回副本

```go
cp := *u
return &cp, nil
```

如果直接返回内部指针，调用方修改返回值会污染仓储数据，而且并发下会出现数据竞争。返回副本牺牲一点内存，换来安全。

### 为什么用 `sync.RWMutex`

- 读多写少：多个 `Get` 可以并发；
- 写操作独占：`Create` 时不允许读，保证 `seq` 自增、邮箱查重和 map 写入的原子性。

### 为什么 `Create` 里还要查一遍邮箱

service 层的“先 `GetByEmail` 再 `Create`”在并发下存在竞态：两个请求可能同时查到“不存在”，然后都去写入。数据库靠唯一索引兜底，内存实现也必须做同样的事——**在写锁内查重**，否则并发测试会写出两条相同邮箱的数据。

```go
for _, existing := range r.users {
	if existing.Email == u.Email {
		return errno.ErrUserExists
	}
}
```

这也是第 19 章 `-race` 测试要覆盖的场景。

### 分页边界保护

```go
if offset < 0 {
	offset = 0
}
if offset > total {
	offset = total
}
if limit < 0 {
	limit = 0
}
end := offset + limit
if end > total {
	end = total
}
```

不加保护会 `slice bounds out of range`。service 层虽然已经归一化，但仓储可能被直接调用，所以这里再兜底一次：任何负数或越界输入都返回空列表，而不是 panic。

### 为什么排序用插入排序

示例数据量小，插入排序代码直观。生产实现会把排序交给数据库 `ORDER BY`，不在应用层做 O(n²)。

---

## 9.5 运行验证

本章还没有地方调用仓储，先确认编译：

```bash
go build ./...
```

应该通过。

如果你想立刻验证行为，可以临时写一个测试文件 `internal/repository/user_test.go`：

```go
package repository

import (
	"context"
	"testing"
)

func TestMemoryRepo(t *testing.T) {
	repo := NewInMemoryUserRepository()
	u, err := repo.GetByID(context.Background(), 1)
	if err != nil || u.Name != "Alice" {
		t.Fatalf("got %+v, err %v", u, err)
	}
}
```

```bash
go test ./internal/repository -v
```

这个最小用例可以保留。仓库里的 `internal/repository/user_test.go` 就是从它扩展来的，额外覆盖并发邮箱唯一性、并发 ID 不重复、分页越界与负数兜底。测试分层的完整说明见第 19 章。

---

## 9.6 常见坑

### 坑 1：`Create` 里忘了返回副本

```go
r.users[u.ID] = u // 错：外部修改 u 会污染存储
```

必须存 `cp`。

### 坑 2：`GetByID` 返回内部指针

同上，必须返回副本。

### 坑 3：`List` 没有处理 `offset` 越界

会 panic。边界保护是必须的。

### 坑 4：接口定义在实现包里

本项目的接口和内存实现放在同一个 `repository` 包，这是可以的。规模更大时，可以把接口放到 `service` 或独立的 `domain` 包，避免 service 依赖 repository 包。当前规模没必要。

---

## 9.7 练习

1. 给仓储增加 `Delete(ctx, id) error`，并在内存实现里处理“不存在”。
2. 把 `List` 改成支持按姓名过滤，思考接口该怎么改。
3. 思考：如果以后要换 Redis 实现，接口需要改吗？为什么？

---

## 9.8 本章验收

- [ ] `go build ./...` 通过；
- [ ] 你能解释为什么“不存在”返回错误；
- [ ] 你能说出返回副本的两个原因；
- [ ] 你能解释分页边界保护。

下一章，我们在仓储之上写业务规则。
