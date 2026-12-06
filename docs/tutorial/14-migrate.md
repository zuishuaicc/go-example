# 第 14 章：AutoMigrate 与唯一索引

> 本章目标：用 GORM 的 AutoMigrate 自动建表、建唯一索引，并理解它的边界。

---

## 14.1 先看痛点

表结构怎么建？

- 手写 `CREATE TABLE`，容易和模型字段不一致；
- 忘记建唯一索引，邮箱重复数据就进来了；
- 开发环境每次都要手动执行 SQL，很麻烦。

AutoMigrate 可以根据模型自动建表/加列/建索引，适合开发和早期项目。

---

## 14.2 本章你将得到

启动应用后，数据库里自动出现：

```sql
CREATE TABLE users (
  id         BIGSERIAL PRIMARY KEY,
  name       VARCHAR(64)  NOT NULL,
  email      VARCHAR(128) NOT NULL,
  age        BIGINT       NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ  NOT NULL
);
CREATE UNIQUE INDEX idx_users_email ON users (email);
```

重启不会重复建表，也不会删数据。

---

## 14.3 增加 `Migrate`

在 `internal/database/database.go` 末尾追加：

```go
// Migrate 执行自动迁移（建表/加列/建索引）。
// AutoMigrate 只做增量变更，不会删除已有列或数据。
func Migrate(db *gorm.DB, models ...any) error {
	if err := db.AutoMigrate(models...); err != nil {
		return fmt.Errorf("auto migrate: %w", err)
	}
	return nil
}
```

---

## 14.4 在 `main` 中调用

```go
import "go-example/internal/model"

func main() {
	// ... Open ...

	if err := database.Migrate(db, &model.User{}); err != nil {
		logger.S().Errorw("migrate database failed", "error", err)
		os.Exit(1)
	}

	// ... 其余装配 ...
}
```

顺序很重要：**先连库，再迁移，最后启动 HTTP**。迁移失败就不要启动服务。

---

## 14.5 运行验证

启动应用：

```bash
go run ./cmd/server
```

查看表结构：

```bash
docker exec -it go-example-pg psql -U postgres -d go_example -c '\d users'
```

预期：

```text
                                          Table "public.users"
   Column   |           Type           | Collation | Nullable |              Default
------------+--------------------------+-----------+----------+-----------------------------------
 id         | bigint                   |           | not null | nextval('users_id_seq'::regclass)
 name       | character varying(64)    |           | not null |
 email      | character varying(128)   |           | not null |
 age        | bigint                   |           | not null | 0
 created_at | timestamp with time zone |           | not null |
Indexes:
    "users_pkey" PRIMARY KEY, btree (id)
    "idx_users_email" UNIQUE, btree (email)
```

再重启一次应用，确认不报错、数据还在。

验证唯一索引：

```bash
docker exec -it go-example-pg psql -U postgres -d go_example -c \
  "INSERT INTO users (name, email, created_at) VALUES ('A','a@x.com',now()), ('B','a@x.com',now());"
```

预期第二条插入失败：

```text
ERROR:  duplicate key value violates unique constraint "idx_users_email"
```

删掉测试数据：

```bash
docker exec -it go-example-pg psql -U postgres -d go_example -c \
  "DELETE FROM users WHERE email = 'a@x.com';"
```

---

## 14.6 AutoMigrate 的边界

### 它会做

- 建新表；
- 加新列；
- 建索引；
- 修改部分列类型（依赖数据库和 GORM 版本）。

### 它不会做

- 删除列（安全考虑）；
- 重命名列（会当成“删旧列 + 加新列”）；
- 数据迁移（如把 `name` 拆成 `first_name` / `last_name`）；
- 复杂的约束变更。

### 生产建议

- 开发/测试环境：AutoMigrate 很方便；
- 生产环境：使用版本化迁移工具（如 `golang-migrate`、`goose`、`atlas`），每次变更一个 SQL 文件，可回滚、可审计；
- 即使使用 AutoMigrate，也要在发布前 review 它生成的 SQL。

**AutoMigrate 是加速开发的工具，不是生产迁移方案的替代品。**

---

## 14.7 常见坑

### 坑 1：模型没传进去

```go
database.Migrate(db) // 什么都没建
```

必须传 `&model.User{}`。

### 坑 2：改字段类型后以为会自动迁移

某些类型变更 AutoMigrate 不会处理，或者会失败。生产必须手写迁移。

### 坑 3：唯一索引建失败

如果表里已有重复邮箱，建唯一索引会失败。先清理数据，再迁移。

### 坑 4：表名不一致

模型没写 `TableName()`，GORM 推导成 `users`；如果手写 SQL 用了 `user`，就会对不上。显式表名更稳。

---

## 14.8 练习

1. 给 `User` 增加 `UpdatedAt`，重启后观察表结构变化。
2. 把 `Email` 的 `uniqueIndex` 改成 `index`，观察索引变化（记得先删旧索引）。
3. 思考：如果要在生产环境给 `users` 加一列并回填默认值，迁移脚本应该怎么写？

---

## 14.9 本章验收

- [ ] 启动后自动建出 `users` 表；
- [ ] `email` 上有唯一索引；
- [ ] 重启幂等，数据不丢；
- [ ] 你能说出 AutoMigrate 的三个边界。

下一章，我们把内存仓储换成 PostgreSQL 实现。
