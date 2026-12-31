// T014 集成测试：建模引擎（真实 PG 17）。覆盖供给幂等、建表/增列、类型白名单、
// DDL 注入拒绝、GRANT 硬隔离（app 角色仅能访问本 schema）、authenticator 成员资格。
// 运行：APPDOCK_TEST_DSN=postgres://appdock_admin@127.0.0.1:5434/postgres?sslmode=disable go test ./internal/modeling -v
package modeling_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/modeling"
	"github.com/logo749/appdock/internal/store"
)

type modelEnv struct {
	st  *store.Store
	eng *modeling.Engine
	ctx context.Context
}

func newModelEnv(t *testing.T) *modelEnv {
	t.Helper()
	dsn := os.Getenv("APPDOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("APPDOCK_TEST_DSN 未设置，跳过集成测试")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试 PG 失败: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if _, err := st.Pool.Exec(ctx, `TRUNCATE platform.users, platform.audit_logs RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("清场失败: %v", err)
	}
	// 清理历史测试遗留的 app_% schema/role（DROP OWNED 先撤销授权与成员资格）
	rows, err := st.Pool.Query(ctx, `SELECT rolname FROM pg_roles WHERE rolname LIKE 'app\_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var roles []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		roles = append(roles, r)
	}
	rows.Close()
	for _, r := range roles {
		ident := `"` + r + `"`
		if _, err := st.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS `+ident+` CASCADE`); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool.Exec(ctx, `DROP OWNED BY `+ident+` CASCADE`); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool.Exec(ctx, `DROP ROLE `+ident); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { st.Close() })
	return &modelEnv{st: st, eng: modeling.NewEngine(st.Pool, audit.NewRecorder(st)), ctx: ctx}
}

// mkApp 建用户+应用并供给 schema/角色。
func (e *modelEnv) mkApp(t *testing.T, slug, username string) store.App {
	t.Helper()
	hash, err := auth.HashPassword("model-test-pw-1")
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.st.CreateUser(e.ctx, username, "member", hash)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.st.CreateApp(e.ctx, slug, "测试应用 "+slug, "", u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.eng.Provision(e.ctx, slug); err != nil {
		t.Fatalf("供给失败: %v", err)
	}
	return a
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var be *apps.Error
	if !errors.As(err, &be) {
		t.Fatalf("期望 *apps.Error，得到 %T: %v", err, err)
	}
	return be.Code
}

// TestProvisionAndIsolation 供给幂等 + GRANT 硬隔离（SC-003 数据库层）。
func TestProvisionAndIsolation(t *testing.T) {
	e := newModelEnv(t)
	a := e.mkApp(t, "alpha-app", "alice")
	b := e.mkApp(t, "beta-app", "bob")

	// 幂等：重复供给不报错
	if err := e.eng.Provision(e.ctx, "alpha-app"); err != nil {
		t.Fatalf("重复供给应幂等: %v", err)
	}

	// schema/role 存在 + authenticator 成员资格（PostgREST SET ROLE 必需）
	var n int
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM pg_namespace WHERE nspname IN ('app_alpha-app','app_beta-app')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("schema 就位不符: n=%d err=%v", n, err)
	}
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid
		 JOIN pg_roles g ON g.oid = m.member WHERE r.rolname = 'app_alpha-app' AND g.rolname = 'authenticator'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("authenticator 应为 app 角色成员: n=%d err=%v", n, err)
	}

	// 两应用各建一张表
	if _, err := e.eng.CreateTable(e.ctx, a, "tasks", []modeling.Column{{Name: "title", Type: "text"}}); err != nil {
		t.Fatalf("alpha 建表失败: %v", err)
	}
	if _, err := e.eng.CreateTable(e.ctx, b, "orders", []modeling.Column{{Name: "amount", Type: "numeric"}}); err != nil {
		t.Fatalf("beta 建表失败: %v", err)
	}

	// 单连接会话内 SET ROLE 验证隔离
	conn, err := e.st.Pool.Acquire(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	exec := func(sql string) error {
		_, err := conn.Exec(e.ctx, sql)
		return err
	}
	if err := exec(`SET ROLE "app_alpha-app"`); err != nil {
		t.Fatalf("SET ROLE alpha 失败: %v", err)
	}
	// 本 schema：可写可读
	if err := exec(`INSERT INTO "app_alpha-app".tasks (title) VALUES ('hello')`); err != nil {
		t.Fatalf("app 角色写本 schema 应成功: %v", err)
	}
	var title string
	if err := conn.QueryRow(e.ctx, `SELECT title FROM "app_alpha-app".tasks LIMIT 1`).Scan(&title); err != nil || title != "hello" {
		t.Fatalf("app 角色读本 schema 应成功: %v %q", err, title)
	}
	// 跨 schema：拒绝（42501 insufficient_privilege）
	err = exec(`SELECT * FROM "app_beta-app".orders`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("跨 schema 访问应 42501 拒绝，得到: %v", err)
	}
	err = exec(`INSERT INTO "app_beta-app".orders (amount) VALUES (1)`)
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("跨 schema 写入应 42501 拒绝，得到: %v", err)
	}
	// platform 元数据：app 角色无权
	err = exec(`SELECT * FROM platform.users`)
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("app 角色访问 platform 应 42501 拒绝，得到: %v", err)
	}
	// 换 beta 角色：反向同样隔离
	if err := exec(`SET ROLE "app_beta-app"`); err != nil {
		t.Fatal(err)
	}
	if err := exec(`INSERT INTO "app_beta-app".orders (amount) VALUES (9.9)`); err != nil {
		t.Fatalf("beta 写本 schema 应成功: %v", err)
	}
	err = exec(`SELECT * FROM "app_alpha-app".tasks`)
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("beta 读 alpha 应 42501 拒绝，得到: %v", err)
	}
	if err := exec(`RESET ROLE`); err != nil {
		t.Fatal(err)
	}
}

// TestCreateTableRules 建表校验：白名单/正则/注入/冲突/自动列/默认值。
func TestCreateTableRules(t *testing.T) {
	e := newModelEnv(t)
	a := e.mkApp(t, "gamma-app", "carol")

	// 非法表名与注入用例（VALIDATION）
	for _, bad := range []string{
		"Tasks", "1tasks", "tasks; DROP TABLE platform.users;--", "tasks--x", "任务",
	} {
		if _, err := e.eng.CreateTable(e.ctx, a, bad, []modeling.Column{{Name: "x", Type: "text"}}); err == nil || codeOf(t, err) != "VALIDATION" {
			t.Fatalf("表名 %q 应 VALIDATION，得到 %v", bad, err)
		}
	}
	// 非法列名/类型/列数
	badCols := [][]modeling.Column{
		{{Name: "x; DROP TABLE platform.users", Type: "text"}},
		{{Name: "x", Type: "varchar"}},
		{{Name: "x", Type: "text"}, {Name: "x", Type: "int"}},
		{},
	}
	for _, cols := range badCols {
		if _, err := e.eng.CreateTable(e.ctx, a, "t_ok", cols); err == nil || codeOf(t, err) != "VALIDATION" {
			t.Fatalf("列定义 %+v 应 VALIDATION，得到 %v", cols, err)
		}
	}
	// 31 列超限
	var tooMany []modeling.Column
	for i := 0; i < 31; i++ {
		tooMany = append(tooMany, modeling.Column{Name: "c" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Type: "text"})
	}
	if _, err := e.eng.CreateTable(e.ctx, a, "t_ok", tooMany); err == nil || codeOf(t, err) != "VALIDATION" {
		t.Fatalf("31 列应 VALIDATION，得到 %v", err)
	}
	// 非法默认值
	badDefault := "1; DROP TABLE platform.users"
	if _, err := e.eng.CreateTable(e.ctx, a, "t_ok", []modeling.Column{{Name: "n", Type: "int", Default: &badDefault}}); err == nil || codeOf(t, err) != "VALIDATION" {
		t.Fatalf("非法数值默认值应 VALIDATION，得到 %v", err)
	}

	// 正常建表：自动补 id/created_at；默认值/unique/nullable 生效
	zero := "0"
	cols, err := e.eng.CreateTable(e.ctx, a, "items", []modeling.Column{
		{Name: "name", Type: "text", Unique: true},
		{Name: "qty", Type: "int", Default: &zero},
		{Name: "note", Type: "text", Nullable: true},
	})
	if err != nil {
		t.Fatalf("正常建表失败: %v", err)
	}
	names := make([]string, 0, len(cols))
	for _, c := range cols {
		names = append(names, c.Name)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "id") || !strings.Contains(joined, "created_at") {
		t.Fatalf("应自动补 id/created_at: %v", names)
	}
	// DB 真实结构核对：identity 主键 + 默认值
	var isIdentity, hasDefault string
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT is_identity, COALESCE(column_default, '') FROM information_schema.columns
		 WHERE table_schema='app_gamma-app' AND table_name='items' AND column_name='id'`).Scan(&isIdentity, &hasDefault); err != nil {
		t.Fatal(err)
	}
	if isIdentity != "YES" {
		t.Fatalf("id 应为 identity: %q", isIdentity)
	}
	// 默认值生效：不写 qty 插入
	if _, err := e.st.Pool.Exec(e.ctx, `INSERT INTO "app_gamma-app".items (name) VALUES ('a')`); err != nil {
		t.Fatal(err)
	}
	var qty int
	if err := e.st.Pool.QueryRow(e.ctx, `SELECT qty FROM "app_gamma-app".items WHERE name='a'`).Scan(&qty); err != nil || qty != 0 {
		t.Fatalf("默认值应生效: %v qty=%d", err, qty)
	}
	// unique 生效
	if _, err := e.st.Pool.Exec(e.ctx, `INSERT INTO "app_gamma-app".items (name) VALUES ('a')`); err == nil {
		t.Fatal("unique 约束应拒绝重复")
	}

	// 重复建表 CONFLICT
	if _, err := e.eng.CreateTable(e.ctx, a, "items", []modeling.Column{{Name: "x", Type: "text"}}); err == nil || codeOf(t, err) != "CONFLICT" {
		t.Fatalf("重复建表应 CONFLICT，得到 %v", err)
	}

	// 显式 id 列时不自动补（契约：除非显式定义同名列）
	cols2, err := e.eng.CreateTable(e.ctx, a, "custom_id", []modeling.Column{{Name: "id", Type: "uuid"}, {Name: "v", Type: "text"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cols2 {
		if c.Name == "id" && c.Type != "uuid" {
			t.Fatalf("显式 id 应保留用户类型: %+v", c)
		}
	}

	// 审计：model.create_table 落库（items/custom_id 两条 ok）
	var n int
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='model.create_table' AND result='ok'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("建表审计计数不符: n=%d err=%v", n, err)
	}
}

// TestAddColumnAndCatalog 增列/列表/结构描述。
func TestAddColumnAndCatalog(t *testing.T) {
	e := newModelEnv(t)
	a := e.mkApp(t, "delta-app", "dave")
	if _, err := e.eng.CreateTable(e.ctx, a, "logs", []modeling.Column{{Name: "msg", Type: "text"}}); err != nil {
		t.Fatal(err)
	}

	// 增列（nullable 默认语义由调用层给 true）
	cols, err := e.eng.AddColumn(e.ctx, a, "logs", modeling.Column{Name: "level", Type: "int", Nullable: true})
	if err != nil {
		t.Fatalf("增列失败: %v", err)
	}
	if len(cols) != 4 { // msg + id + created_at + level
		t.Fatalf("增列后列数不符: %+v", cols)
	}
	// 重复列 CONFLICT
	if _, err := e.eng.AddColumn(e.ctx, a, "logs", modeling.Column{Name: "level", Type: "int", Nullable: true}); err == nil || codeOf(t, err) != "CONFLICT" {
		t.Fatalf("重复列应 CONFLICT，得到 %v", err)
	}
	// 不存在的表 NOT_FOUND
	if _, err := e.eng.AddColumn(e.ctx, a, "nope", modeling.Column{Name: "x", Type: "text", Nullable: true}); err == nil || codeOf(t, err) != "NOT_FOUND" {
		t.Fatalf("不存在表应 NOT_FOUND，得到 %v", err)
	}
	// 注入列名 VALIDATION
	if _, err := e.eng.AddColumn(e.ctx, a, "logs", modeling.Column{Name: "x INT; DROP TABLE platform.users;--", Type: "text"}); err == nil || codeOf(t, err) != "VALIDATION" {
		t.Fatalf("注入列名应 VALIDATION，得到 %v", err)
	}

	// list_tables / describe_table
	tables, err := e.eng.ListTables(e.ctx, a.ID)
	if err != nil || len(tables) != 1 || tables[0].Name != "logs" || tables[0].ColumnsCount != 4 {
		t.Fatalf("ListTables 不符: %v %+v", err, tables)
	}
	desc, err := e.eng.DescribeTable(e.ctx, a.ID, "logs")
	if err != nil || len(desc) != 4 {
		t.Fatalf("DescribeTable 不符: %v %+v", err, desc)
	}
	if _, err := e.eng.DescribeTable(e.ctx, a.ID, "nope"); err == nil || codeOf(t, err) != "NOT_FOUND" {
		t.Fatalf("描述不存在表应 NOT_FOUND，得到 %v", err)
	}

	// 增列后 app 角色可写新列（默认 privileges 对 ALTER 新增列生效）
	conn, err := e.st.Pool.Acquire(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(e.ctx, `SET ROLE "app_delta-app"`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(e.ctx, `INSERT INTO "app_delta-app".logs (msg, level) VALUES ('hi', 3)`); err != nil {
		t.Fatalf("app 角色写新增列应成功: %v", err)
	}
	if _, err := conn.Exec(e.ctx, `RESET ROLE`); err != nil {
		t.Fatal(err)
	}

	// 审计：增列一条 ok
	var n int
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='model.add_column' AND result='ok'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("增列审计计数不符: n=%d err=%v", n, err)
	}
}
