package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"go-example/internal/errno"
	"go-example/internal/model"
)

// TestMemoryRepoSeed 验证构造时预置的演示数据可查。
func TestMemoryRepoSeed(t *testing.T) {
	repo := NewInMemoryUserRepository()
	u, err := repo.GetByID(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetByID(1): %v", err)
	}
	if u.Email != "alice@example.com" {
		t.Fatalf("seed email = %q", u.Email)
	}

	if _, err := repo.GetByID(context.Background(), 999); !errors.Is(err, errno.ErrUserNotFound) {
		t.Fatalf("GetByID(999) error = %v, want ErrUserNotFound", err)
	}
}

// TestMemoryRepoCreateConcurrentEmail 验证并发创建同一邮箱时只有一个成功。
// service 层的"先查后写"存在竞态，仓储必须在锁内兜底保证唯一性。
func TestMemoryRepoCreateConcurrentEmail(t *testing.T) {
	repo := NewInMemoryUserRepository()
	const workers = 50

	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- repo.Create(context.Background(), &model.User{
				Name:  "Dup",
				Email: "dup@example.com",
				Age:   20,
			})
		}()
	}
	wg.Wait()
	close(results)

	success := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, errno.ErrUserExists):
			// 预期内的冲突
		default:
			t.Fatalf("unexpected create error: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful creates = %d, want exactly 1", success)
	}
}

// TestMemoryRepoCreateUniqueIDs 验证并发创建不同邮箱时 ID 不重复。
func TestMemoryRepoCreateUniqueIDs(t *testing.T) {
	repo := NewInMemoryUserRepository()
	const workers = 100

	var wg sync.WaitGroup
	ids := make(chan int64, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			u := &model.User{
				Name:  "User",
				Email: fmt.Sprintf("user%d@example.com", i),
				Age:   20,
			}
			if err := repo.Create(context.Background(), u); err != nil {
				t.Errorf("create: %v", err)
				return
			}
			ids <- u.ID
		}(i)
	}
	wg.Wait()
	close(ids)

	seen := make(map[int64]struct{}, workers)
	for id := range ids {
		if id <= 0 {
			t.Fatalf("non-positive id %d", id)
		}
		if _, ok := seen[id]; ok {
			t.Fatalf("duplicate id %d", id)
		}
		seen[id] = struct{}{}
	}
}

// TestMemoryRepoListBounds 验证分页边界：offset 超出总数返回空页而不是 panic。
func TestMemoryRepoListBounds(t *testing.T) {
	repo := NewInMemoryUserRepository()
	ctx := context.Background()

	users, total, err := repo.List(ctx, 0, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 || len(users) != 1 {
		t.Fatalf("total=%d len=%d, want 1/1", total, len(users))
	}

	users, total, err = repo.List(ctx, 100, 10)
	if err != nil {
		t.Fatalf("List offset beyond total: %v", err)
	}
	if total != 1 || len(users) != 0 {
		t.Fatalf("total=%d len=%d, want 1/0", total, len(users))
	}

	// 直接调用仓储时可能传入负数：应被兜底为空页，而不是 panic
	users, total, err = repo.List(ctx, -1, -1)
	if err != nil {
		t.Fatalf("List negative offset/limit: %v", err)
	}
	if total != 1 || len(users) != 0 {
		t.Fatalf("negative params: total=%d len=%d, want 1/0", total, len(users))
	}
}
