// Package repository 数据访问层（仓储层）。
//
// 职责：屏蔽具体存储细节，向上层只暴露领域对象与接口。
// 同一接口提供两种实现，按场景装配（见 cmd/server/main.go）：
//
//   - user_postgres.go：PostgreSQL + GORM 实现，生产默认（NewUserRepository）；
//   - user.go：内存实现，单元测试与无数据库演示使用（NewInMemoryUserRepository）。
//
// 换存储只需改 main 中的一行装配，service / handler / router 全部无需改动
// （依赖倒置：上层依赖接口，不依赖实现）。
//
// 约定：所有方法第一个参数为 context，用于传递超时 / 取消信号
// （PostgreSQL 实现会透传给 SQL 驱动，查询随请求取消而中止）。
package repository

import (
	"context"
	"sync"
	"time"

	"go-example/internal/errno"
	"go-example/internal/model"
)

// UserRepository 用户仓储接口。
// 以接口而非具体类型暴露，是本框架"可替换存储"的关键设计。
type UserRepository interface {
	// GetByID 按 ID 查询单个用户。
	// 不存在时返回 errno.ErrUserNotFound，而不是 (nil, nil)，
	// 让调用方用 errors.Is 即可区分"不存在"与"系统错误"。
	GetByID(ctx context.Context, id int64) (*model.User, error)

	// GetByEmail 按邮箱查询单个用户，用于创建前的唯一性校验。
	// 不存在时同样返回 errno.ErrUserNotFound。
	GetByEmail(ctx context.Context, email string) (*model.User, error)

	// List 分页查询：offset 为偏移量、limit 为条数；
	// 返回值依次为数据列表、总条数、错误。
	// 总条数用于前端计算页码（total / size 向上取整）。
	List(ctx context.Context, offset, limit int) ([]*model.User, int, error)

	// Create 写入新用户，成功后回填 ID 与 CreatedAt 到入参 u。
	Create(ctx context.Context, u *model.User) error
}

// NewInMemoryUserRepository 构造内存版用户仓储（测试 / 无数据库演示专用），
// 并预置一条演示数据，保证服务启动后 GET /api/v1/users/1 立即可用。
// 生产装配请使用 PostgreSQL 实现 NewUserRepository(db)。
func NewInMemoryUserRepository() UserRepository {
	repo := &memoryUserRepo{users: make(map[int64]*model.User)}
	// 预置数据：Alice 作为首个用户，ID 为 1（seq 从 0 自增而来）
	_ = repo.Create(context.Background(), &model.User{
		Name:  "Alice",
		Email: "alice@example.com",
		Age:   28,
	})
	return repo
}

// memoryUserRepo 内存实现的用户仓储。
// 并发安全与数据一致性的关键约定：
//   - mu 读写锁：读多写少场景读锁不互斥，写入时独占；
//   - 对外一律返回副本（cp := *u）：调用方修改返回值不会污染内部数据；
//   - 生产环境应替换为数据库实现，内存数据随进程重启丢失。
type memoryUserRepo struct {
	mu    sync.RWMutex          // 读写锁，保护 users 与 seq
	seq   int64                 // 自增主键计数器
	users map[int64]*model.User // 主键 -> 用户的存储表
}

// GetByID 按 ID 查询；读锁保护下访问 map，不存在返回 ErrUserNotFound。
// ctx 当前未使用（内存操作瞬时完成），保留参数以维持接口契约。
func (r *memoryUserRepo) GetByID(_ context.Context, id int64) (*model.User, error) {
	r.mu.RLock()         // 读锁：多个查询可并发执行
	defer r.mu.RUnlock() // 函数返回时自动释放，防止异常路径死锁

	u, ok := r.users[id]
	if !ok {
		return nil, errno.ErrUserNotFound // 统一"不存在"语义
	}
	cp := *u // 返回副本，避免调用方意外修改内部数据
	return &cp, nil
}

// GetByEmail 按邮箱遍历查询；内存实现为线性扫描，
// 数据量大时应改用数据库唯一索引查询。
func (r *memoryUserRepo) GetByEmail(_ context.Context, email string) (*model.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, u := range r.users {
		if u.Email == email {
			cp := *u // 同样返回副本
			return &cp, nil
		}
	}
	return nil, errno.ErrUserNotFound
}

// List 分页查询：先按 ID 升序收集全部数据，再做偏移切片。
// offset 越界保护：超过总数时归零，保证切片不越界（返回空列表而非 panic）。
func (r *memoryUserRepo) List(_ context.Context, offset, limit int) ([]*model.User, int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// 第一步：把 map 中的数据收集为切片（每个元素都是副本）
	all := make([]*model.User, 0, len(r.users))
	for _, u := range r.users {
		cp := *u
		all = append(all, &cp)
	}
	// 第二步：按 ID 升序排序，保证分页结果顺序稳定
	sortUsersByID(all)

	// 第三步：边界保护后切片取页。
	// 负数在 service 层已被归一化，但仓储可能被直接调用，这里再兜底一次，
	// 保证任何入参都不会触发 slice bounds panic。
	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total // 偏移量超出总数 -> 返回空页
	}
	if limit < 0 {
		limit = 0
	}
	end := offset + limit
	if end > total {
		end = total // 末尾不足一页 -> 截断到实际长度
	}
	return all[offset:end], total, nil
}

// Create 生成主键与创建时间后写入存储。
// 写锁独占，保证 seq 自增、邮箱查重与 map 写入的原子性
// （并发创建既不会产生重复 ID，也不会写入重复邮箱）。
//
// 邮箱唯一性在锁内检查：service 层的"先查后写"在并发下存在竞态，
// 这里相当于数据库唯一索引的兜底，保证内存实现与 PostgreSQL 行为一致。
func (r *memoryUserRepo) Create(_ context.Context, u *model.User) error {
	r.mu.Lock() // 写锁：独占，读操作全部阻塞
	defer r.mu.Unlock()

	for _, existing := range r.users {
		if existing.Email == u.Email {
			return errno.ErrUserExists
		}
	}

	r.seq++ // 自增主键（等价于数据库 AUTO_INCREMENT）
	u.ID = r.seq
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now() // 创建时间由服务端生成，客户端无法伪造
	}
	cp := *u // 存副本，外部后续修改不影响已存数据
	r.users[u.ID] = &cp
	return nil
}

// sortUsersByID 按 ID 升序对用户切片做原地排序。
// 采用插入排序：示例数据量小、代码直观；
// 生产实现中排序应交给数据库 ORDER BY，避免在应用层做 O(n²) 操作。
func sortUsersByID(users []*model.User) {
	for i := 1; i < len(users); i++ {
		// 将 users[i] 依次与左侧元素比较，找到插入位置后交换
		for j := i; j > 0 && users[j].ID < users[j-1].ID; j-- {
			users[j], users[j-1] = users[j-1], users[j]
		}
	}
}
