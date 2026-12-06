// Package service 业务逻辑层（领域服务）。
//
// 职责边界：
//   - 承载业务规则（邮箱唯一、分页归一化、状态流转等）；
//   - 编排一个或多个仓储，必要时管理数据库事务；
//   - 不感知 HTTP：不 import gin、不写响应，返回值只有领域对象与错误，
//     因此可以脱离 Web 环境被单元测试直接调用。
//
// 错误约定：业务错误直接返回 internal/errno 中的错误单例，
// 由 handler 通过 response.FailWithError 统一转为响应。
package service

import (
	"context"
	"errors"

	"go-example/internal/errno"
	"go-example/internal/model"
	"go-example/internal/repository"
)

// maxPageSize 单页最大条数，防止调用方传入超大 limit 一次拉取全表，
// 保护数据库与网络带宽（防御性编程）。
const maxPageSize = 100

// UserService 用户业务逻辑，持有仓储接口（依赖倒置，可替换为任意存储实现）。
type UserService struct {
	repo repository.UserRepository // 数据访问依赖，构造时注入
}

// NewUserService 构造 UserService。
// 采用手工依赖注入：依赖关系在 main 中显式装配，便于阅读与测试时传入 mock。
func NewUserService(repo repository.UserRepository) *UserService {
	return &UserService{repo: repo}
}

// GetUser 查询单个用户。
//
// 参数 id 为用户 ID（已由 handler 校验为正整数）。
// 返回值：用户对象；错误为 errno.ErrUserNotFound 或仓储层系统错误。
func (s *UserService) GetUser(ctx context.Context, id int64) (*model.User, error) {
	// 直接透传仓储结果：查询类操作不含业务规则
	return s.repo.GetByID(ctx, id)
}

// ListUsers 分页查询用户列表。
//
// 参数：
//   - page：页码，从 1 开始；
//   - size：每页条数。
//
// 内部对越界参数做归一化（防御非法输入，保证任何入参都不会报错）：
//   - page < 1  -> 取第 1 页；
//   - size < 1  -> 取默认 20 条；
//   - size > 100 -> 压到上限 100 条。
//
// 返回值：当前页数据、总条数（供前端分页组件使用）、错误。
func (s *UserService) ListUsers(ctx context.Context, page, size int) ([]*model.User, int, error) {
	page, size = NormalizePagination(page, size)
	// 页码转偏移量：第 1 页 -> 0，第 2 页 -> size ...
	users, total, err := s.repo.List(ctx, (page-1)*size, size)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// NormalizePagination 把外部传入的分页参数归一化到合法区间。
//
// 规则：
//   - page < 1   -> 1；
//   - size < 1   -> 20（默认）；
//   - size > 100 -> 100（上限）。
//
// 导出该函数是为了让 handler 能把"实际生效的值"回显给前端，
// 避免响应里的 page/size 与真正查询用的参数不一致。
func NormalizePagination(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20 // 默认每页条数
	}
	if size > maxPageSize {
		size = maxPageSize // 超限压到上限
	}
	return page, size
}

// CreateUserInput 创建用户的入参。
// 与请求体（handler 的 createUserReq）分离：
// service 的入参属于业务契约，不随 API 形态变化而变化。
type CreateUserInput struct {
	Name  string // 用户名
	Email string // 邮箱（唯一）
	Age   int    // 年龄
}

// CreateUser 创建用户，业务规则：邮箱全局唯一。
//
// 流程：
//  1. 按邮箱查重；"不存在"是正常分支继续执行，其他错误（如存储故障）直接上抛；
//  2. 已存在则返回 errno.ErrUserExists（409）；
//  3. 写入成功后返回回填了 ID / CreatedAt 的用户对象。
func (s *UserService) CreateUser(ctx context.Context, in CreateUserInput) (*model.User, error) {
	existing, err := s.repo.GetByEmail(ctx, in.Email)
	if err != nil && !errors.Is(err, errno.ErrUserNotFound) {
		// 真正的系统错误（查询失败）：原样上抛，由上层记日志并返回 500
		return nil, err
	}
	if existing != nil {
		// 查重命中：返回业务冲突错误
		return nil, errno.ErrUserExists
	}

	// 构建领域对象并落库；Create 会回填 ID 与 CreatedAt
	u := &model.User{Name: in.Name, Email: in.Email, Age: in.Age}
	if err := s.repo.Create(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
}
