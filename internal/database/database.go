// Package database 负责 PostgreSQL 连接的建立、连接池管理、表结构迁移与关闭。
//
// 设计要点：
//   - 连接参数来自 config.DatabaseConfig，支持分段字段与完整 DSN 两种方式；
//   - 连接池四项参数显式设置，防止连接泄漏与瞬时洪峰打满数据库；
//   - 启动即 Ping 探活，连接不上"快速失败"，不带病启动；
//   - SQL 日志通过 zap 适配器进入统一日志流（自动携带 trace_id），
//     慢 SQL 自动升级为 warn 级别，便于接入告警。
package database

import (
	"context"
	"fmt"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"go-example/internal/config"
)

// pingTimeout 建立连接后的探活超时：快速判定数据库是否可用
const pingTimeout = 5 * time.Second

// Open 连接 PostgreSQL 并配置连接池，返回可用的 *gorm.DB。
//
// 流程：拼装 DSN -> gorm.Open -> 设置连接池 -> Ping 探活。
// 任一步失败都会返回错误，调用方应终止启动（快速失败）。
func Open(cfg config.DatabaseConfig) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(cfg.BuildDSN()), &gorm.Config{
		// SQL 日志走 zap：与业务日志同流，可按 trace_id 串联一次请求的全部日志
		Logger: newZapLogger(),
		// 关闭默认事务包装：本应用的单条语句无需隐式事务，省一次 BEGIN/COMMIT；
		// 需要事务的业务请显式 db.Transaction(func(tx *gorm.DB) error {...})
		SkipDefaultTransaction: true,
		// 启动时自动 Ping（gorm 内置），失败则 gorm.Open 直接报错
	})
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}

	// 取出标准库连接池句柄，配置池化参数
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql.DB: %w", err)
	}
	// 最大连接数：硬上限，防止应用侧并发把 PostgreSQL max_connections 打满
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	// 空闲连接：复用已有连接，降低握手/认证开销（应小于 max_open_conns）
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	// 连接存活上限：定期回收，规避中间设备（LB/防火墙）静默断连导致的"假死连接"
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	// 空闲回收上限：及时释放无用连接
	sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	// 显式探活：带上超时，5 秒内连不上即报错（错误信息含主机/库名，便于排查）
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		// 探活失败时必须主动关闭连接池，否则已建立的连接会泄漏到进程退出
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping postgres %s/%s: %w", cfg.Host, cfg.DBName, err)
	}
	return db, nil
}

// Ping 对已有连接池做一次带 ctx 的探活，供 /readyz 就绪检查复用。
// db 为 nil 或连接已关闭时返回错误，调用方据此返回 503。
func Ping(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("database is nil")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("get sql.DB: %w", err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}
	return nil
}

// Migrate 执行自动迁移（建表/加列/建索引）。
//
// AutoMigrate 只做增量变更，不会删除已有列或数据，生产使用安全；
// 字段结构变更（改类型/删列）仍需人工编写迁移脚本管理。
// models 传入需要迁移的模型指针，如 &model.User{}。
func Migrate(db *gorm.DB, models ...any) error {
	if err := db.AutoMigrate(models...); err != nil {
		return fmt.Errorf("auto migrate: %w", err)
	}
	return nil
}

// Close 关闭数据库连接池。
// 必须在优雅退出的最后阶段调用（server.Run 返回之后），
// 保证在途请求仍能使用连接；db 为 nil 时安全跳过。
func Close(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
