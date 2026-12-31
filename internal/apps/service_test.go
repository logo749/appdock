// T013 集成测试：应用注册 Service + REST（真实 PG + 真实路由）。
// 运行：APPDOCK_TEST_DSN=postgres://appdock_admin@127.0.0.1:5434/postgres?sslmode=disable go test ./internal/apps -run TestApp -v
package apps_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
)

const appTestSecret = "0123456789abcdef0123456789abcdef"

type appEnv struct {
	st     *store.Store
	svc    *apps.Service
	issuer *auth.TokenIssuer
	srv    *httptest.Server
	alice  int64 // 普通用户
	bob    int64 // 普通用户（他人）
	admin  int64 // 管理员
}

func newAppEnv(t *testing.T) *appEnv {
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
	hash, err := auth.HashPassword("test-user-pw-1")
	if err != nil {
		t.Fatal(err)
	}
	mkUser := func(name, role string) int64 {
		u, err := st.CreateUser(ctx, name, role, hash)
		if err != nil {
			t.Fatalf("建号 %s 失败: %v", name, err)
		}
		// 免除首登改密，便于直接签发会话（must_change 门禁在 US1 已覆盖）
		if err := st.UpdatePassword(ctx, u.ID, hash, false); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	e := &appEnv{
		st:    st,
		svc:   apps.NewService(st, audit.NewRecorder(st)),
		alice: mkUser("alice", "member"),
		bob:   mkUser("bob", "member"),
		admin: mkUser("rootadmin", "admin"),
	}
	e.issuer, err = auth.NewTokenIssuer(appTestSecret)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), PostgRESTURL: "http://127.0.0.1:1"}
	router := web.NewRouter(web.Deps{Config: cfg, Issuer: e.issuer, Users: st, Version: "test"})
	apps.RegisterREST(router, e.svc)
	auth.NewAuditHandlers(st, audit.NewRecorder(st)).Register(router)
	e.srv = httptest.NewServer(router)
	t.Cleanup(func() { e.srv.Close(); st.Close() })
	return e
}

func (e *appEnv) token(t *testing.T, uid int64) string {
	t.Helper()
	tok, err := e.issuer.IssuePortal(uid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (e *appEnv) do(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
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

func errCode(t *testing.T, err error) string {
	t.Helper()
	var be *apps.Error
	if !errors.As(err, &be) {
		t.Fatalf("期望 *apps.Error，得到 %T: %v", err, err)
	}
	return be.Code
}

// TestAppServiceRules Service 级：校验、冲突、归属门禁、可见性。
func TestAppServiceRules(t *testing.T) {
	e := newAppEnv(t)
	ctx := context.Background()

	// 参数校验（VALIDATION）
	for _, c := range []struct{ slug, name, desc string }{
		{"Bad_Slug", "名称", ""},                       // 非法 slug
		{"a", "名称", ""},                              // slug 过短
		{"ok-slug", "", ""},                          // 空展示名
		{"ok-slug", "名称", string(make([]rune, 201))}, // 描述超长
	} {
		if _, err := e.svc.Create(ctx, e.alice, c.slug, c.name, c.desc); err == nil || errCode(t, err) != "VALIDATION" {
			t.Fatalf("用例 %+v 应返回 VALIDATION，得到 %v", c, err)
		}
	}

	// 正常创建 + slug 冲突
	a, err := e.svc.Create(ctx, e.alice, "todo-app", "待办清单", "团队待办")
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if a.Status != "draft" || a.OwnerID != e.alice {
		t.Fatalf("初始状态/归属不符: %+v", a)
	}
	if _, err := e.svc.Create(ctx, e.bob, "todo-app", "另一个", ""); err == nil || errCode(t, err) != "CONFLICT" {
		t.Fatalf("重复 slug 应 CONFLICT，得到 %v", err)
	}

	// draft 可见性：本人可见、他人 NOT_FOUND、admin 可见
	if _, err := e.svc.Get(ctx, e.alice, "todo-app"); err != nil {
		t.Fatalf("创建者应可见 draft: %v", err)
	}
	if _, err := e.svc.Get(ctx, e.bob, "todo-app"); err == nil || errCode(t, err) != "NOT_FOUND" {
		t.Fatalf("他人看 draft 应 NOT_FOUND，得到 %v", err)
	}
	if _, err := e.svc.Get(ctx, e.admin, "todo-app"); err != nil {
		t.Fatalf("admin 应可见 draft: %v", err)
	}
	if _, err := e.svc.Get(ctx, e.alice, "no-such-app"); err == nil || errCode(t, err) != "NOT_FOUND" {
		t.Fatalf("不存在应用应 NOT_FOUND，得到 %v", err)
	}

	// 管理门禁：本人/admin 放行，他人 FORBIDDEN_APP
	if _, err := e.svc.RequireManage(ctx, e.alice, "todo-app"); err != nil {
		t.Fatalf("创建者应可管理: %v", err)
	}
	if _, err := e.svc.RequireManage(ctx, e.admin, "todo-app"); err != nil {
		t.Fatalf("admin 应可管理: %v", err)
	}
	if _, err := e.svc.RequireManage(ctx, e.bob, "todo-app"); err == nil || errCode(t, err) != "FORBIDDEN_APP" {
		t.Fatalf("他人管理应 FORBIDDEN_APP，得到 %v", err)
	}

	// 列表可见性：bob 只见自己（空），alice 见自己 draft，admin 全量
	if list, err := e.svc.ListVisible(ctx, e.bob); err != nil || len(list) != 0 {
		t.Fatalf("bob 不应见他人 draft: %v %+v", err, list)
	}
	if list, err := e.svc.ListVisible(ctx, e.alice); err != nil || len(list) != 1 {
		t.Fatalf("alice 应见自己 draft: %v %+v", err, list)
	}
	if list, err := e.svc.ListVisible(ctx, e.admin); err != nil || len(list) != 1 {
		t.Fatalf("admin 应见全量: %v %+v", err, list)
	}

	// published 全员可见（直接改状态模拟后续发布链路）
	if _, err := e.st.Pool.Exec(ctx, `UPDATE platform.apps SET status='published' WHERE slug='todo-app'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Get(ctx, e.bob, "todo-app"); err != nil {
		t.Fatalf("published 应全员可见: %v", err)
	}

	// list_my_apps：仅本人 + tables_count
	if _, err := e.svc.Create(ctx, e.bob, "bob-app", "Bob 应用", ""); err != nil {
		t.Fatal(err)
	}
	mine, err := e.svc.ListMine(ctx, e.alice)
	if err != nil || len(mine) != 1 || mine[0].Slug != "todo-app" || mine[0].TablesCount != 0 {
		t.Fatalf("ListMine 不符: %v %+v", err, mine)
	}

	// 审计：app.create 两条 ok + not_owner 拒绝一条
	var creates, denied int
	if err := e.st.Pool.QueryRow(ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='app.create' AND result='ok'`).Scan(&creates); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Pool.QueryRow(ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='auth.admin_denied' AND result='denied' AND object_id='todo-app'`).Scan(&denied); err != nil {
		t.Fatal(err)
	}
	if creates != 2 || denied != 1 {
		t.Fatalf("审计计数不符: creates=%d denied=%d", creates, denied)
	}
}

// TestAppREST REST 级：POST/GET /api/apps 与 MCP 同规则，错误格式统一。
func TestAppREST(t *testing.T) {
	e := newAppEnv(t)
	aliceTok := e.token(t, e.alice)
	bobTok := e.token(t, e.bob)

	// 未认证 401
	if status, body := e.do(t, "GET", "/api/apps", "", nil); status != 401 {
		t.Fatalf("未认证应 401: %d %v", status, body)
	}

	// 创建 201，出参含 rest_base/profile
	status, body := e.do(t, "POST", "/api/apps", aliceTok, map[string]string{
		"slug": "expense-app", "display_name": "报销助手", "description": "差旅报销",
	})
	if status != 201 || body["slug"] != "expense-app" || body["status"] != "draft" ||
		body["rest_base"] != "/rest" || body["profile"] != "app_expense-app" || body["owner_name"] != "alice" {
		t.Fatalf("创建出参不符: %d %v", status, body)
	}

	// 重复 409 CONFLICT
	status, body = e.do(t, "POST", "/api/apps", bobTok, map[string]string{
		"slug": "expense-app", "display_name": "重复",
	})
	if status != 409 {
		t.Fatalf("重复应 409: %d %v", status, body)
	}
	if errObj, _ := body["error"].(map[string]any); errObj == nil || errObj["code"] != "CONFLICT" {
		t.Fatalf("错误格式不符: %v", body)
	}

	// 非法 slug 400 VALIDATION
	status, body = e.do(t, "POST", "/api/apps", aliceTok, map[string]string{
		"slug": "X", "display_name": "非法",
	})
	if status != 400 {
		t.Fatalf("非法 slug 应 400: %d %v", status, body)
	}

	// 列表：alice 见自己（含负责人名，US4 元信息）；bob 空
	status, body = e.do(t, "GET", "/api/apps", aliceTok, nil)
	appsList, _ := body["apps"].([]any)
	if status != 200 || len(appsList) != 1 {
		t.Fatalf("alice 列表不符: %d %v", status, body)
	}
	if first, _ := appsList[0].(map[string]any); first["owner_name"] != "alice" {
		t.Fatalf("列表负责人名不符: %v", appsList[0])
	}
	status, body = e.do(t, "GET", "/api/apps", bobTok, nil)
	appsList, _ = body["apps"].([]any)
	if status != 200 || len(appsList) != 0 {
		t.Fatalf("bob 列表应为空: %d %v", status, body)
	}

	// 详情：本人 200，他人 draft 404
	if status, _ := e.do(t, "GET", "/api/apps/expense-app", aliceTok, nil); status != 200 {
		t.Fatalf("本人详情应 200: %d", status)
	}
	if status, _ := e.do(t, "GET", "/api/apps/expense-app", bobTok, nil); status != 404 {
		t.Fatalf("他人 draft 详情应 404: %d", status)
	}
}
