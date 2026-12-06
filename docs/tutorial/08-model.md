# 第 08 章：领域模型与 GORM 映射

> 本章目标：定义 `User` 领域模型，并用 GORM 标签描述它和 PostgreSQL 表的映射关系。

---

## 8.1 先看痛点

没有模型时，数据在每一层都用不同的形状传递：

- handler 用 `map[string]any`；
- service 用临时 struct；
- repository 用 SQL 字符串。

字段名、类型、约束到处重复，改一个字段要改三处。本章用一个 `model.User` 作为**全链路共享的领域对象**。

---

## 8.2 本章你将得到

```go
type User struct {
	ID        int64
	Name      string
	Email     string
	Age       int
	CreatedAt time.Time
}
```

它同时承担三个角色：

1. 业务层的领域对象；
2. API 响应的数据结构（通过 `json` 标签）；
3. 数据库表的映射（通过 `gorm` 标签，供 AutoMigrate 建表）。

---

## 8.3 新建 `internal/model/user.go`

```go
// Package model 定义领域模型（业务核心数据结构）。
package model

import "time"

// User 用户领域模型，同时是用户相关接口的响应数据结构。
type User struct {
	ID        int64     `json:"id"         gorm:"column:id;primaryKey;autoIncrement"`
	Name      string    `json:"name"       gorm:"column:name;type:varchar(64);not null"`
	Email     string    `json:"email"      gorm:"column:email;type:varchar(128);not null;uniqueIndex"`
	Age       int       `json:"age"        gorm:"column:age;default:0"`
	CreatedAt time.Time `json:"created_at" gorm:"column:created_at;not null"`
}

// TableName 显式指定表名，避免依赖 GORM 的复数化推导。
func (User) TableName() string {
	return "users"
}
```

---

## 8.4 逐项解释

### `ID`

```go
gorm:"column:id;primaryKey;autoIncrement"
```

- `primaryKey`：主键；
- `autoIncrement`：对应 PostgreSQL 的 `BIGSERIAL`；
- 插入时不用赋值，数据库生成，GORM 通过 `RETURNING id` 回填。

### `Email`

```go
gorm:"column:email;type:varchar(128);not null;uniqueIndex"
```

- `not null`：数据库层非空；
- `uniqueIndex`：建唯一索引，数据库层兜底邮箱唯一；
- 业务层还会查重，但并发下仍可能冲突，唯一索引是最后一道防线。

### `Age`

```go
gorm:"column:age;default:0"
```

`int` 的零值就是 0，`default:0` 让建表语句更明确。

### `CreatedAt`

```go
gorm:"column:created_at;not null"
```

GORM 识别 `CreatedAt` 这个字段名，在 `Create` 时自动填充当前时间，无需业务层设置。

### `TableName`

不写的话，GORM 会把 `User` 推导成 `users`（复数）。显式声明有两个好处：

- 避免特殊单词推导错误；
- SQL 日志里表名一目了然。

---

## 8.5 为什么模型不写业务逻辑

你可能会想加一个方法：

```go
func (u *User) IsAdult() bool {
	return u.Age >= 18
}
```

可以，但要克制。模型只描述**数据是什么**，不描述**业务能做什么**。业务规则放 service，原因：

- 同一个模型可能被多个业务复用，规则会打架；
- 模型方法容易依赖全局状态，难测试；
- 分层清晰，service 才是业务规则的唯一入口。

---

## 8.6 关于 `json` 标签

`json` 标签就是对外 API 的字段名：

```go
Name string `json:"name"`
```

改成 `json:"user_name"` 会直接影响前端契约。**模型字段一旦对外发布，改名就是破坏性变更。**

内部字段（如密码哈希）不应该出现在响应里。本项目暂时没有敏感字段；接入认证后，建议用单独的 DTO 而不是直接返回模型。

---

## 8.7 运行验证

本章没有可运行的新接口，验证方式是编译：

```bash
go build ./...
```

应该无报错。此时 `model` 包还没有被任何地方引用，`go build` 仍会编译它。

如果你想确认标签生效，可以等第 14 章 AutoMigrate 后执行：

```sql
\d users
```

会看到 `email` 上有唯一索引。

---

## 8.8 常见坑

### 坑 1：`int` 与 `int64`

主键用 `int64`，对应 PostgreSQL `BIGSERIAL`。用 `int` 在 32 位平台可能溢出，也不符合数据库类型。

### 坑 2：`CreatedAt` 写成 `CreateAt`

GORM 只识别约定的 `CreatedAt` / `UpdatedAt` / `DeletedAt`。拼错就不会自动填充。

### 坑 3：`uniqueIndex` 与 `unique` 混用

- `uniqueIndex`：建唯一索引；
- `unique`：建唯一约束。

两者在 PostgreSQL 上效果类似，但索引名和行为略有差异。本项目统一用 `uniqueIndex`，便于后续按名字管理。

### 坑 4：直接返回模型导致字段泄露

以后加 `PasswordHash` 时，如果直接 `response.OK(c, user)`，会把哈希返回给前端。届时要引入 DTO。

---

## 8.9 练习

1. 给 `User` 增加 `UpdatedAt time.Time`，思考 GORM 会怎么处理。
2. 把 `Age` 改成 `*int`，思考零值和“未提供”的区别。
3. 设计一个 `Order` 模型，包含 `ID`、`UserID`、`Amount`、`CreatedAt`，并写出 GORM 标签。

---

## 8.10 本章验收

- [ ] `go build ./...` 通过；
- [ ] 你能解释每个 gorm 标签的作用；
- [ ] 你知道 `json` 标签是对外契约。

下一章，我们定义仓储接口，并先用内存实现把业务跑通。
