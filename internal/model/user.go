// Package model 定义领域模型（业务核心数据结构）。
//
// 约定：
//   - 模型只描述数据本身，不承载业务逻辑（逻辑归 service）；
//   - json 标签即对外 API 的字段名，改动会直接影响接口契约，需谨慎；
//   - gorm 标签描述与 PostgreSQL 表结构的映射（列名、约束、索引），
//     由 AutoMigrate 据此建表，见 internal/database。
package model

import "time"

// User 用户领域模型，同时是用户相关接口的响应数据结构。
// 字段与 users 表一一对应（列名按 gorm 标签显式指定，避免依赖命名约定）。
type User struct {
	ID        int64     `json:"id"        gorm:"column:id;primaryKey;autoIncrement"`                  // 主键，PostgreSQL BIGSERIAL 自增
	Name      string    `json:"name"      gorm:"column:name;type:varchar(64);not null"`               // 用户名，64 字符上限
	Email     string    `json:"email"     gorm:"column:email;type:varchar(128);not null;uniqueIndex"` // 邮箱：非空 + 唯一索引（数据库层兜底查重）
	Age       int       `json:"age"       gorm:"column:age;default:0"`                                // 年龄，缺省 0
	CreatedAt time.Time `json:"created_at" gorm:"column:created_at;not null"`                         // 创建时间，由 GORM 在写入时自动填充
}

// TableName 显式指定表名。
// 不写则由 GORM 复数化推导（User -> users），显式声明可避免
// 特殊单词推导偏差，也让 SQL 日志与排查时的表名一目了然。
func (User) TableName() string {
	return "users"
}
