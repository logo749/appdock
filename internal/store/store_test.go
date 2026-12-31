package store

import (
	"context"
	"os"
	"testing"
	"time"
)

// testStore 连接 APPDOCK_TEST_DSN 指向的开发机 PG；未设置时跳过（Checkpoint 必须实跑）。
func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("APPDOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("APPDOCK_TEST_DSN 未设置，跳过存储层集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试库失败: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestMigrateIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("二次迁移应幂等: %v", err)
	}
	var n int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM platform.schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("迁移记录数应为 2（0001+0002），实际 %d", n)
	}
}

func TestSchemaObjects(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	tables := []string{"users", "api_keys", "apps", "app_versions", "app_tables", "upload_sessions", "audit_logs"}
	for _, tbl := range tables {
		var exists bool
		err := s.Pool.QueryRow(ctx, `SELECT to_regclass('platform.`+tbl+`') IS NOT NULL`).Scan(&exists)
		if err != nil || !exists {
			t.Fatalf("表 platform.%s 缺失 (err=%v)", tbl, err)
		}
	}

	for _, idx := range []string{"idx_audit_created", "idx_versions_app"} {
		var exists bool
		err := s.Pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname='platform' AND indexname=$1)`, idx).Scan(&exists)
		if err != nil || !exists {
			t.Fatalf("索引 %s 缺失 (err=%v)", idx, err)
		}
	}

	var fnExists bool
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
		               WHERE n.nspname='platform' AND p.proname='postgrest_pre_config')`).Scan(&fnExists)
	if err != nil || !fnExists {
		t.Fatalf("函数 platform.postgrest_pre_config 缺失 (err=%v)", err)
	}

	var schemaExists bool
	err = s.Pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name='platform_empty')`).Scan(&schemaExists)
	if err != nil || !schemaExists {
		t.Fatalf("占位 schema platform_empty 缺失 (err=%v)", err)
	}

	var roleExists bool
	err = s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='authenticator')`).Scan(&roleExists)
	if err != nil || !roleExists {
		t.Fatalf("角色 authenticator 缺失 (err=%v)", err)
	}
}

// TestPreConfig 验证 D4（B11/T016 修订）：pre_config 暴露全部已注册应用（draft 也可达，
// 授权由数据 token 门禁与 GRANT 保证），空集回退占位 schema。
func TestPreConfig(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 清空应用（事务内，回滚后恢复），保证空集断言确定；先清子表满足外键
	if _, err := tx.Exec(ctx, `DELETE FROM platform.upload_sessions`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM platform.app_tables`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM platform.app_versions`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM platform.apps`); err != nil {
		t.Fatal(err)
	}

	showSchemas := func() string {
		if _, err := tx.Exec(ctx, `SELECT platform.postgrest_pre_config()`); err != nil {
			t.Fatalf("pre_config 调用失败: %v", err)
		}
		var v string
		if err := tx.QueryRow(ctx, `SHOW pgrst.db_schemas`).Scan(&v); err != nil {
			t.Fatalf("读取 db_schemas 失败: %v", err)
		}
		return v
	}

	if got := showSchemas(); got != "platform_empty" {
		t.Fatalf("空集应回退 platform_empty，实际 %q", got)
	}

	var userID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO platform.users (username, password_hash, role)
		VALUES ('preconfig-user', 'x', 'member') RETURNING id`).Scan(&userID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO platform.apps (slug, display_name, owner_id, status)
		VALUES ('preconfig-demo', '演示', $1, 'published')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO platform.apps (slug, display_name, owner_id, status)
		VALUES ('preconfig-draft', '草稿', $1, 'draft')`, userID); err != nil {
		t.Fatal(err)
	}

	if got := showSchemas(); got != "app_preconfig-demo,app_preconfig-draft" {
		t.Fatalf("应暴露全部应用（含 draft，B11 修订），实际 %q", got)
	}
}
