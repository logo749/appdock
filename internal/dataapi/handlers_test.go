// T003/T005 集成测试：数据管理网页 API（真实 PG + 真实 PostgREST + 真实路由）。
// 运行：APPDOCK_TEST_DSN=postgres://appdock_admin@127.0.0.1:5434/postgres?sslmode=disable go test ./internal/dataapi -v
package dataapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/dataapi"
	"github.com/logo749/appdock/internal/datax"
	"github.com/logo749/appdock/internal/modeling"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/testutil"
	"github.com/logo749/appdock/internal/web"
)

const dataTestSecret = "0123456789abcdef0123456789abcdef"

type dataEnv struct {
	st     *store.Store
	svc    *apps.Service
	eng    *modeling.Engine
	issuer *auth.TokenIssuer
	srv    *httptest.Server
	base   string
	ctx    context.Context
	alice  int64 // data-app 负责人
	bob    int64 // 他人（b-app 负责人）
	admin  int64
}

func newDataEnv(t *testing.T) *dataEnv {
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
		t.Fatal(err)
	}
	if _, err := st.Pool.Exec(ctx, `TRUNCATE platform.users, platform.audit_logs RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	// 清理历史测试遗留的 app_% schema/role（与 mcpserver b11 夹具一致）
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
		for _, stmt := range []string{
			`DROP SCHEMA IF EXISTS ` + ident + ` CASCADE`,
			`DROP OWNED BY ` + ident + ` CASCADE`,
			`DROP ROLE ` + ident,
		} {
			if _, err := st.Pool.Exec(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
	}
	hash, err := auth.HashPassword("data-test-pw-1")
	if err != nil {
		t.Fatal(err)
	}
	mkUser := func(name, role string) int64 {
		u, err := st.CreateUser(ctx, name, role, hash)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.UpdatePassword(ctx, u.ID, hash, false); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	issuer, err := auth.NewTokenIssuer(dataTestSecret)
	if err != nil {
		t.Fatal(err)
	}
	rec := audit.NewRecorder(st)
	svc := apps.NewService(st, rec)
	eng := modeling.NewEngine(st.Pool, rec)
	svc.SetProvisioner(eng.Provision)
	base := testutil.StartPostgREST(t, dsn, dataTestSecret)
	cfg := &config.Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), PostgRESTURL: base}
	router := web.NewRouter(web.Deps{Config: cfg, Issuer: issuer, Users: st, Version: "test"})
	dataapi.RegisterREST(router, dataapi.NewService(svc, eng, issuer, rec, base))
	srv := httptest.NewServer(router)
	t.Cleanup(func() { srv.Close(); st.Close() })
	e := &dataEnv{st: st, svc: svc, eng: eng, issuer: issuer, srv: srv, base: base, ctx: ctx,
		alice: mkUser("alice", "member"), bob: mkUser("bob", "member"), admin: mkUser("rootadmin", "admin")}

	// alice 建 data-app + items 表 + 3 行；bob 建 b-app（无表）
	app, err := svc.Create(ctx, e.alice, "data-app", "数据演示", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateTable(ctx, app, "items", []modeling.Column{
		{Name: "name", Type: "text", Nullable: false},
		{Name: "qty", Type: "int"},
	}); err != nil {
		t.Fatal(err)
	}
	status, body, _, err := datax.Call(ctx, &http.Client{Timeout: 15 * time.Second}, base, issuer, e.alice, "data-app",
		http.MethodPost, "items", nil, []map[string]any{
			{"name": "apple", "qty": 3}, {"name": "pear", "qty": 5}, {"name": "banana", "qty": 7},
		})
	if err != nil || status != http.StatusCreated {
		t.Fatalf("预置数据失败: %d %s %v", status, body, err)
	}
	if _, err := svc.Create(ctx, e.bob, "b-app", "他人应用", ""); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *dataEnv) token(t *testing.T, uid int64) string {
	t.Helper()
	tok, err := e.issuer.IssuePortal(uid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (e *dataEnv) do(t *testing.T, method, path, token string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func items(t *testing.T, out map[string]any) []any {
	t.Helper()
	v, ok := out["items"].([]any)
	if !ok {
		t.Fatalf("出参缺 items: %+v", out)
	}
	return v
}

func TestDataAPIBrowse(t *testing.T) {
	e := newDataEnv(t)
	alice := e.token(t, e.alice)
	bob := e.token(t, e.bob)
	admin := e.token(t, e.admin)

	// 未认证 401
	if code, _ := e.do(t, "GET", "/api/data/apps", ""); code != 401 {
		t.Fatalf("未认证应 401，得到 %d", code)
	}

	// apps 清单：owner 本人 / admin 全量
	code, out := e.do(t, "GET", "/api/data/apps", alice)
	if code != 200 || len(items(t, out)) != 1 || items(t, out)[0].(map[string]any)["slug"] != "data-app" {
		t.Fatalf("alice apps 不符: %d %+v", code, out)
	}
	if code, out := e.do(t, "GET", "/api/data/apps", admin); code != 200 || len(items(t, out)) != 2 {
		t.Fatalf("admin apps 应全量 2: %d %+v", code, out)
	}

	// tables：计数 3；bob 403；admin 200；不存在应用 404
	code, out = e.do(t, "GET", "/api/data/data-app/tables", alice)
	if code != 200 {
		t.Fatalf("tables 应 200: %d %+v", code, out)
	}
	it := items(t, out)
	if len(it) != 1 || it[0].(map[string]any)["table"] != "items" || it[0].(map[string]any)["rows"].(float64) != 3 {
		t.Fatalf("tables 计数不符: %+v", out)
	}
	if code, _ := e.do(t, "GET", "/api/data/data-app/tables", bob); code != 403 {
		t.Fatalf("bob 应 403，得到 %d", code)
	}
	if code, _ := e.do(t, "GET", "/api/data/data-app/tables", admin); code != 200 {
		t.Fatalf("admin 应 200，得到 %d", code)
	}
	if code, _ := e.do(t, "GET", "/api/data/no-such/tables", alice); code != 404 {
		t.Fatalf("不存在应用应 404，得到 %d", code)
	}

	// schema：含自动 id/created_at；未知表 404
	code, out = e.do(t, "GET", "/api/data/data-app/tables/items/schema", alice)
	if code != 200 {
		t.Fatalf("schema 应 200: %d %+v", code, out)
	}
	cols := out["columns"].([]any)
	names := map[string]bool{}
	for _, c := range cols {
		names[c.(map[string]any)["name"].(string)] = true
	}
	if !names["id"] || !names["name"] || !names["qty"] || !names["created_at"] {
		t.Fatalf("schema 列不符: %+v", out)
	}
	if code, _ := e.do(t, "GET", "/api/data/data-app/tables/nope/schema", alice); code != 404 {
		t.Fatalf("未知表应 404，得到 %d", code)
	}

	// records：默认 id.desc + total
	code, out = e.do(t, "GET", "/api/data/data-app/tables/items/records", alice)
	if code != 200 || out["total"].(float64) != 3 {
		t.Fatalf("records 应 200 total=3: %d %+v", code, out)
	}
	rows := out["rows"].([]any)
	if rows[0].(map[string]any)["id"].(float64) != 3 {
		t.Fatalf("默认应 id.desc: %+v", rows)
	}

	// 分页：limit=20&offset=2 → 1 行 id=1（共 3 行）
	code, out = e.do(t, "GET", "/api/data/data-app/tables/items/records?limit=20&offset=2", alice)
	if code != 200 || len(out["rows"].([]any)) != 1 || out["rows"].([]any)[0].(map[string]any)["id"].(float64) != 1 {
		t.Fatalf("分页不符: %d %+v", code, out)
	}

	// like 包含匹配：name 含 an → banana
	code, out = e.do(t, "GET", "/api/data/data-app/tables/items/records?filter_col=name&filter_op=like&filter_value=an", alice)
	if code != 200 || out["total"].(float64) != 1 || out["rows"].([]any)[0].(map[string]any)["name"] != "banana" {
		t.Fatalf("like 过滤不符: %d %+v", code, out)
	}

	// eq 精确：qty=5 → pear
	code, out = e.do(t, "GET", "/api/data/data-app/tables/items/records?filter_col=qty&filter_op=eq&filter_value=5", alice)
	if code != 200 || out["total"].(float64) != 1 || out["rows"].([]any)[0].(map[string]any)["name"] != "pear" {
		t.Fatalf("eq 过滤不符: %d %+v", code, out)
	}

	// 参数校验矩阵
	bad := []string{
		"limit=10",
		"offset=-1",
		"filter_col=name",
		"filter_col=qty&filter_op=like&filter_value=5",
		"filter_col=qty&filter_op=eq&filter_value=abc",
		"filter_col=nope&filter_op=eq&filter_value=1",
		"filter_col=name&filter_op=gt&filter_value=a",
	}
	for _, qs := range bad {
		if code, _ := e.do(t, "GET", "/api/data/data-app/tables/items/records?"+qs, alice); code != 400 {
			t.Fatalf("参数 %q 应 400，得到 %d", qs, code)
		}
	}

	// bob 浏览他人应用 records → 403
	if code, _ := e.do(t, "GET", "/api/data/data-app/tables/items/records", bob); code != 403 {
		t.Fatalf("bob records 应 403，得到 %d", code)
	}
}

func TestDataAPIDelete(t *testing.T) {
	e := newDataEnv(t)
	alice := e.token(t, e.alice)
	bob := e.token(t, e.bob)

	// bob 删除他人应用 → 403，且留 denied 审计
	if code, _ := e.do(t, "DELETE", "/api/data/data-app/tables/items/records/1", bob); code != 403 {
		t.Fatalf("bob 删除应 403，得到 %d", code)
	}
	// 非法 id → 400
	if code, _ := e.do(t, "DELETE", "/api/data/data-app/tables/items/records/abc", alice); code != 400 {
		t.Fatalf("非法 id 应 400，得到 %d", code)
	}
	// alice 删除 id=1 → affected 1
	code, out := e.do(t, "DELETE", "/api/data/data-app/tables/items/records/1", alice)
	if code != 200 || out["affected"].(float64) != 1 {
		t.Fatalf("删除应 affected=1: %d %+v", code, out)
	}
	// 重复删除 → 404 记录不存在
	code, out = e.do(t, "DELETE", "/api/data/data-app/tables/items/records/1", alice)
	if code != 404 {
		t.Fatalf("重复删除应 404，得到 %d", code)
	}
	if e, ok := out["error"].(map[string]any); !ok || e["message"] != "记录不存在" {
		t.Fatalf("404 文案不符: %+v", out)
	}
	// 表计数随之减为 2
	_, out = e.do(t, "GET", "/api/data/data-app/tables", alice)
	if items(t, out)[0].(map[string]any)["rows"].(float64) != 2 {
		t.Fatalf("删除后计数应为 2: %+v", out)
	}
	// 审计：ok 1 条、error(not_found) 1 条、denied 1 条
	var okN, errN, deniedN int
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='data.delete' AND result='ok'`).Scan(&okN); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='data.delete' AND result='error' AND detail->>'reason'='not_found'`).Scan(&errN); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='data.delete' AND result='denied'`).Scan(&deniedN); err != nil {
		t.Fatal(err)
	}
	if okN != 1 || errN != 1 || deniedN != 1 {
		t.Fatalf("审计计数不符: ok=%d error=%d denied=%d", okN, errN, deniedN)
	}
	// 审计 detail 含 app/table/id
	var detail string
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT detail::text FROM platform.audit_logs WHERE action='data.delete' AND result='ok'`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"app": "data-app"`, `"table": "items"`, `"id": 1`} {
		if !strings.Contains(detail, want) {
			t.Fatalf("审计 detail 缺 %s: %s", want, detail)
		}
	}
}
