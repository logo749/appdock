// Package modeling 提供应用数据建模引擎（FR-006，plan D3/D4）：
// 每应用独立 schema + NOLOGIN 角色（GRANT 硬隔离），create_table/add_column 类型白名单，
// app_tables 元数据镜像，DDL 后 NOTIFY PostgREST 刷新。M1 不支持改列/删列/删表。
package modeling

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
)

// Engine 建模引擎：以平台管理连接执行 DDL。
type Engine struct {
	pool  *pgxpool.Pool
	audit *audit.Recorder
}

// NewEngine 装配引擎（audit 可为 nil）。
func NewEngine(pool *pgxpool.Pool, rec *audit.Recorder) *Engine {
	return &Engine{pool: pool, audit: rec}
}

func errf(code, message string) *apps.Error { return &apps.Error{Code: code, Message: message} }

// Provision 幂等供给应用 schema + 角色 + 默认权限（契约 platform-schema.sql 供给模板）。
// 补充契约未列项：GRANT app_<slug> TO authenticator（PostgREST SET ROLE 必需，B3 注记⑤）。
// slug 已由 apps.Service 正则校验（仅小写字母/数字/连字符），内插 DDL 安全；标识符仍统一 %I/QuoteIdentifier。
func (e *Engine) Provision(ctx context.Context, slug string) error {
	name := "app_" + slug
	ident := pgx.Identifier{name}.Sanitize()
	stmts := []string{
		// 角色幂等创建（NOLOGIN，仅供 SET ROLE）
		fmt.Sprintf(`DO $do$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN
				EXECUTE format('CREATE ROLE %%I NOLOGIN', '%s');
			END IF;
		END $do$`, name, name),
		`CREATE SCHEMA IF NOT EXISTS ` + ident + ` AUTHORIZATION CURRENT_USER`,
		`GRANT USAGE ON SCHEMA ` + ident + ` TO ` + ident,
		// 新表自动授权（当前管理角色建表时生效）
		`ALTER DEFAULT PRIVILEGES IN SCHEMA ` + ident +
			` GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO ` + ident,
		// 既有表补授权（幂等）
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA ` + ident + ` TO ` + ident,
		// PostgREST authenticator 需可 SET ROLE 到应用角色
		`GRANT ` + ident + ` TO authenticator`,
	}
	for _, s := range stmts {
		if _, err := e.pool.Exec(ctx, s); err != nil {
			return fmt.Errorf("供给 %s 失败: %w", name, err)
		}
	}
	return e.notify(ctx)
}

// notify 刷新 PostgREST schema 缓存与动态配置（plan D4）。
func (e *Engine) notify(ctx context.Context) error {
	if _, err := e.pool.Exec(ctx, `NOTIFY pgrst, 'reload config'`); err != nil {
		return err
	}
	_, err := e.pool.Exec(ctx, `NOTIFY pgrst, 'reload schema'`)
	return err
}
