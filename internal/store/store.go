// Package store 提供平台元数据存储层：pgx 连接池 + 内嵌 SQL 迁移（幂等）。
package store

import (
	"context"
	"embed"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store 持有平台管理连接池（角色 appdock_admin，拥有 platform schema 与建模 DDL 权限）。
type Store struct {
	Pool *pgxpool.Pool
}

// Open 建立连接池并探活。dsn 形如 postgres://appdock_admin@127.0.0.1:5433/appdock。
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("连接 PostgreSQL 失败: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("PostgreSQL 探活失败: %w", err)
	}
	return &Store{Pool: pool}, nil
}

// Close 关闭连接池。
func (s *Store) Close() { s.Pool.Close() }

// rolePrelude 幂等保障 authenticator 角色存在。
// 契约约定该角色由 install.sh 创建；此处兜底使迁移在开发/测试环境可独立运行。
// LOGIN：PostgREST 需以其登录；NOINHERIT：权限经 SET ROLE 显式切换，不自动继承。
const rolePrelude = `
DO $$ BEGIN
  CREATE ROLE authenticator LOGIN NOINHERIT;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;`

const migrationsTable = `
CREATE SCHEMA IF NOT EXISTS platform;
CREATE TABLE IF NOT EXISTS platform.schema_migrations (
  version    TEXT PRIMARY KEY,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);`

// Migrate 按文件名顺序应用未执行的迁移，每个迁移独立事务；重复执行幂等。
func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.Pool.Exec(ctx, rolePrelude); err != nil {
		return fmt.Errorf("角色前置失败: %w", err)
	}
	if _, err := s.Pool.Exec(ctx, migrationsTable); err != nil {
		return fmt.Errorf("迁移表初始化失败: %w", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("读取内嵌迁移失败: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		var applied bool
		err := s.Pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM platform.schema_migrations WHERE version = $1)`, name).Scan(&applied)
		if err != nil {
			return fmt.Errorf("查询迁移状态失败: %w", err)
		}
		if applied {
			continue
		}
		sqlBytes, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("读取迁移 %s 失败: %w", name, err)
		}
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("开启迁移事务失败: %w", err)
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("迁移 %s 执行失败: %w", name, err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO platform.schema_migrations (version) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("记录迁移 %s 失败: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("提交迁移 %s 失败: %w", name, err)
		}
	}
	return nil
}
