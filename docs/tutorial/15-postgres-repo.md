# 第 15 章：PostgreSQL 仓储实现

> 本章目标：实现 `UserRepository` 的 PostgreSQL 版本，并把 `main` 里的内存实现替换掉。上层代码一行不改。

---

## 15.1 先看痛点

内存实现重启就丢数据，也不能多实例共享。现在要换成 PostgreSQL，但不想动 service / handler / router。

靠的就是第 09 章定义的接口：

```go
type UserRepository interface { ... }
```

本章写第二个实现。

---

## 15.2 本章你将得到

- 数据持久化到 PostgreSQL；
- 重启后数据还在；
- 并发创建同一邮箱时，数据库唯一索引兜底；
- 空表时自动写入演示用户 Alice。

---

## 15.3 新建 `internal/repository/user_postgres.go`

```go
package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"go-example/internal/errno"
	"go-example/internal/model"
)

// pgUniqueViolation 是 PostgreSQL 唯一约束冲突的 SQLSTATE。
const pgUniqueViolation = "23505"

// NewUserRepository 构造 PostgreSQL 版用户仓储，并在空表时写入演示用户。
func NewUserRepository(db *gorm.DB) (UserRepository, error) {
	repo := &postgresUserRepo{db: db}

	var count int64
	if err := db.Model(&model.User{}).Count(&count).Error; err != nil {
		return nil, fmt.Errorf("count users for seed: %w", err)
	}
	if count == 0 {
		if err := repo.Create(context.Background(), &model.User{
			Name:  "Alice",
			Email: "alice@example.com",
			Age:   28,
		}); err != nil {
			return nil, fmt.Errorf("seed demo user: %w", err)
		}
	}
	return repo, nil
}

type postgresUserRepo struct {
	db *gorm.DB
}

func (r *postgresUserRepo) GetByID(ctx context.Context, id int64) (*model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).First(&u, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errno.ErrUserNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *postgresUserRepo) GetByEmail(ctx context.Context, email string) (*model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).Where("email = ?", email).First(&u).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errno.ErrUserNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *postgresUserRepo) List(ctx context.Context, offset, limit int) ([]*model.User, int, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&model.User{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}

	var rows []model.User
	if err := r.db.WithContext(ctx).
		Order("id ASC").
		Offset(offset).
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("list users: %w", err)
	}

	users := make([]*model.User, 0, len(rows))
	for i := range rows {
		users = append(users, &rows[i])
	}
	return users, int(total), nil
}

func (r *postgresUserRepo) Create(ctx context.Context, u *model.User) error {
	if err := r.db.WithContext(ctx).Create(u).Error; err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return errno.ErrUserExists
		}
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}
```

---

## 15.4 逐项解释

### `WithContext(ctx)`

把请求的 context 透传给驱动。客户端断开、网关超时后，SQL 会被取消，不浪费数据库算力。

**每个查询都要带**，否则请求取消后 SQL 还会继续跑。

### `First` 与 `ErrRecordNotFound`

```go
err := r.db.WithContext(ctx).First(&u, "id = ?", id).Error
if errors.Is(err, gorm.ErrRecordNotFound) {
	return nil, errno.ErrUserNotFound
}
```

GORM 查不到记录返回 `ErrRecordNotFound`。仓储层负责把它翻译成业务错误 `ErrUserNotFound`，这样 service 不需要知道 GORM。

### 唯一约束冲突翻译

```go
var pgErr *pgconn.PgError
if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
	return errno.ErrUserExists
}
```

PostgreSQL 唯一约束冲突的 SQLSTATE 是 `23505`。即使 service 的查重通过，并发下仍可能被另一个请求抢先插入；数据库唯一索引是最后一道防线。

这里用 `errors.As` 提取底层驱动错误，而不是匹配错误字符串，避免驱动升级后文案变化导致失效。

### `List` 为什么要两条 SQL

```go
Count(&total)   // 总数
Find(&rows)     // 当前页
```

分页需要总数给前端算页数。两条语句独立执行，`Count` 不受 `Offset/Limit` 影响。

`ORDER BY id ASC` 保证翻页顺序稳定，不会重复或漏数据。

### 为什么用 `&rows[i]` 而不是 `&row`

```go
for i := range rows {
	users = append(users, &rows[i])
}
```

Go 1.22 之前，`for _, row := range rows` 的 `row` 是循环变量，取地址会得到同一个地址。虽然新版本已修复，但 `&rows[i]` 语义更明确，推荐保留。

### 种子数据

```go
if count == 0 {
	repo.Create(...Alice...)
}
```

只在空表时写入，重启不会重复插入。生产环境通常不需要种子数据，可以删掉或改成配置开关。

---

## 15.5 替换 `main` 中的装配

把：

```go
userRepo := repository.NewInMemoryUserRepository()
```

改成：

```go
userRepo, err := repository.NewUserRepository(db)
if err != nil {
	logger.S().Errorw("init repository failed", "error", err)
	os.Exit(1)
}
```

其他代码完全不动。service、handler、router 都不需要知道底层换了。

---

## 15.6 运行验证

确保 PostgreSQL 在运行，然后：

```bash
go run ./cmd/server
```

### 1. 查询种子用户

```bash
curl -s localhost:8080/api/v1/users/1 | jq
```

### 2. 创建用户

```bash
curl -s -X POST localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"Bob","email":"bob@example.com","age":30}' | jq
```

### 3. 重启后数据还在

按 `Ctrl+C`，再 `go run ./cmd/server`，重新查询 Bob，仍然存在。

### 4. 唯一约束兜底

并发创建同一邮箱（可选）：

```bash
for i in $(seq 1 10); do
  curl -s -X POST localhost:8080/api/v1/users \
    -H 'Content-Type: application/json' \
    -d '{"name":"Concurrent","email":"race@example.com"}' &
done
wait
```

只会有 1 个成功，其余返回 409/41002。

### 5. 直接查库确认

```bash
docker exec -it go-example-pg psql -U postgres -d go_example -c \
  "SELECT id, name, email, age FROM users ORDER BY id;"
```

---

## 15.7 常见坑

### 坑 1：忘了 `WithContext`

```go
r.db.First(&u, id) // 请求取消了 SQL 还在跑
```

所有查询都要 `WithContext(ctx)`。

### 坑 2：把 GORM 错误直接上抛

service 不 import GORM，不应该认识 `gorm.ErrRecordNotFound`。仓储层必须翻译成业务错误。

### 坑 3：只靠 service 查重

并发下两个请求可能同时查重通过。数据库唯一索引必须存在，仓储层必须处理 23505。

### 坑 4：种子数据每次启动都插入

没有 `count == 0` 判断，会不断插入 Alice，直到唯一索引报错。

### 坑 5：`List` 忘了 `ORDER BY`

数据库不保证返回顺序，翻页时可能出现重复或遗漏。

---

## 15.8 练习

1. 给仓储增加 `Delete(ctx, id)`，不存在时返回 `ErrUserNotFound`。
2. 给 `List` 增加按姓名模糊查询，注意参数化查询防注入。
3. 思考：如果要支持软删除，模型和查询要怎么改？

---

## 15.9 本章验收

- [ ] 数据持久化到 PostgreSQL；
- [ ] 重启后数据还在；
- [ ] 并发创建同邮箱只有一个成功；
- [ ] service / handler 没有任何改动；
- [ ] 你能解释 23505 兜底的意义。

下一章，我们让 SQL 日志进入统一日志流。
