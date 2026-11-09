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

// pgUniqueViolation 是 PostgreSQL 的唯一约束冲突错误码（SQLSTATE 23505）。
// 用于把"违反 users_email_key"这类驱动层错误翻译成业务错误码 41002。
const pgUniqueViolation = "23505"

// NewUserRepository 构造 PostgreSQL 版用户仓储（默认实现，由 main 装配）。
//
// 构造时执行一次种子检查：表为空则写入演示用户 Alice，
// 保证服务启动后 GET /api/v1/users/1 立即可用。
// 返回错误表示数据库不可用或种子写入失败，调用方应终止启动。
func NewUserRepository(db *gorm.DB) (UserRepository, error) {
	repo := &postgresUserRepo{db: db}

	// 种子数据仅在空表时写入（幂等：重启不会重复插入）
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

// postgresUserRepo 基于 GORM 的 PostgreSQL 仓储实现。
// 与内存实现共享 UserRepository 接口，上层 service/handler 完全无感。
type postgresUserRepo struct {
	db *gorm.DB // 持有 *gorm.DB（内含连接池），gorm 并发安全，可全局复用
}

// GetByID 按主键查询用户。
// WithContext(ctx) 透传请求的超时/取消信号：客户端断开或网关超时后，
// 数据库查询会随之取消，不浪费连接与数据库算力。
func (r *postgresUserRepo) GetByID(ctx context.Context, id int64) (*model.User, error) {
	var u model.User
	// First 按主键/条件取第一条，无结果时返回 gorm.ErrRecordNotFound
	err := r.db.WithContext(ctx).First(&u, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errno.ErrUserNotFound // 翻译为业务错误码 41001
		}
		return nil, err // 连接/查询等系统错误，原样上抛
	}
	return &u, nil
}

// GetByEmail 按邮箱查询用户，命中 email 列的唯一索引，走索引不全表扫描。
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

// List 分页查询：先 COUNT 取总数，再按 id 升序取当前页。
// 两条语句各自独立执行（不共享链式状态），COUNT 不受 Offset/Limit 影响。
func (r *postgresUserRepo) List(ctx context.Context, offset, limit int) ([]*model.User, int, error) {
	// 第一步：统计总条数（供前端计算页数）
	var total int64
	if err := r.db.WithContext(ctx).Model(&model.User{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}

	// 第二步：取当前页；ORDER BY id 保证分页顺序稳定（翻页不重不漏）
	var rows []model.User
	if err := r.db.WithContext(ctx).
		Order("id ASC").
		Offset(offset).
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("list users: %w", err)
	}

	// 切片元素转指针，保持与接口签名一致
	users := make([]*model.User, 0, len(rows))
	for i := range rows {
		users = append(users, &rows[i]) // 取元素地址（不可用 &rows[j] 循环变量的旧写法）
	}
	return users, int(total), nil
}

// Create 插入新用户。
//   - CreatedAt 由 GORM 按模型约定在写入前自动填充，无需业务层设置；
//   - 并发下即使 service 的查重通过，另一请求也可能抢先插入，
//     此处捕获唯一约束冲突（23505）翻译为 41002，保证数据库层兜底。
func (r *postgresUserRepo) Create(ctx context.Context, u *model.User) error {
	if err := r.db.WithContext(ctx).Create(u).Error; err != nil {
		// 提取底层 pgx 驱动错误，识别唯一约束冲突
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return errno.ErrUserExists
		}
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}
