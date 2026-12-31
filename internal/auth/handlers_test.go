// US1 集成测试（T010）：真实 PostgreSQL + 真实路由/中间件装配，覆盖 spec US1 全场景。
// 运行：APPDOCK_TEST_DSN=postgres://appdock_admin@127.0.0.1:5434/postgres?sslmode=disable go test ./internal/auth -run TestUS1 -v
package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
)

const us1Secret = "0123456789abcdef0123456789abcdef"

type us1Env struct {
	st  *store.Store
	srv *httptest.Server
}

func newUS1Env(t *testing.T) *us1Env {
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
	// 清场：账号/审计及其级联依赖（测试库专用）
	if _, err := st.Pool.Exec(ctx, `TRUNCATE platform.users, platform.audit_logs RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("清场失败: %v", err)
	}
	issuer, err := auth.NewTokenIssuer(us1Secret)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), PostgRESTURL: "http://127.0.0.1:1"}
	router := web.NewRouter(web.Deps{Config: cfg, Issuer: issuer, Users: st, Version: "test"})
	auth.NewHandlers(st, issuer, audit.NewRecorder(st)).Register(router)
	srv := httptest.NewServer(router)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &us1Env{st: st, srv: srv}
}

// bootstrapAdmin 创建初始管理员并完成首登改密，返回可用会话 token。
func (e *us1Env) bootstrapAdmin(t *testing.T) string {
	t.Helper()
	hash, err := auth.HashPassword("initial-admin-pw")
	if err != nil {
		t.Fatal(err)
	}
	created, err := e.st.EnsureInitialAdmin(context.Background(), hash)
	if err != nil || !created {
		t.Fatalf("初始管理员创建失败: created=%v err=%v", created, err)
	}
	status, body := e.do(t, "POST", "/api/login", "", map[string]string{
		"username": "admin", "password": "initial-admin-pw",
	})
	if status != 200 || body["must_change_password"] != true {
		t.Fatalf("管理员首登应强制改密: %d %v", status, body)
	}
	token := body["token"].(string)
	status, body = e.do(t, "POST", "/api/change-password", token, map[string]string{
		"old_password": "initial-admin-pw", "new_password": "admin-final-pw-1",
	})
	if status != 200 {
		t.Fatalf("管理员改密失败: %d %v", status, body)
	}
	return token
}

func (e *us1Env) do(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, e.srv.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := e.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func errCode(t *testing.T, body map[string]any) string {
	t.Helper()
	e, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少统一 error 结构: %v", body)
	}
	return e["code"].(string)
}

// createUser 管理员建号并返回用户 id。
func (e *us1Env) createUser(t *testing.T, adminToken, username, password string) int64 {
	t.Helper()
	status, body := e.do(t, "POST", "/api/users", adminToken, map[string]string{
		"username": username, "role": "member", "initial_password": password,
	})
	if status != 201 {
		t.Fatalf("建号失败: %d %v", status, body)
	}
	return int64(body["id"].(float64))
}

// loginChanged 登录并完成强制改密，返回会话 token。
func (e *us1Env) loginChanged(t *testing.T, username, initialPw, finalPw string) string {
	t.Helper()
	status, body := e.do(t, "POST", "/api/login", "", map[string]string{"username": username, "password": initialPw})
	if status != 200 {
		t.Fatalf("登录失败: %d %v", status, body)
	}
	token := body["token"].(string)
	status, body = e.do(t, "POST", "/api/change-password", token, map[string]string{
		"old_password": initialPw, "new_password": finalPw,
	})
	if status != 200 {
		t.Fatalf("改密失败: %d %v", status, body)
	}
	return token
}

// US1 场景 1：管理员建号 → 新账号可立即登录；含首登强制改密门禁与参数校验。
func TestUS1CreateAndLogin(t *testing.T) {
	e := newUS1Env(t)
	admin := e.bootstrapAdmin(t)

	// 强制改密位已清除，管理接口可用
	status, body := e.do(t, "GET", "/api/me", admin, nil)
	if status != 200 || body["must_change_password"] != false || body["role"] != "admin" {
		t.Fatalf("me 异常: %d %v", status, body)
	}

	e.createUser(t, admin, "alice", "alice-init-pw-1")

	// 重复用户名 409；非法用户名/角色/短密码 400
	status, body = e.do(t, "POST", "/api/users", admin, map[string]string{
		"username": "alice", "role": "member", "initial_password": "alice-init-pw-1",
	})
	if status != 409 || errCode(t, body) != "CONFLICT" {
		t.Fatalf("重名应 409: %d %v", status, body)
	}
	for _, bad := range []map[string]string{
		{"username": "A!", "role": "member", "initial_password": "long-enough-pw"},
		{"username": "bob", "role": "root", "initial_password": "long-enough-pw"},
		{"username": "bob", "role": "member", "initial_password": "short"},
	} {
		status, body = e.do(t, "POST", "/api/users", admin, bad)
		if status != 400 || errCode(t, body) != "VALIDATION_FAILED" {
			t.Fatalf("非法参数应 400: %v → %d %v", bad, status, body)
		}
	}

	// 新用户立即登录（首登强制改密）→ 改密后正常访问
	alice := e.loginChanged(t, "alice", "alice-init-pw-1", "alice-final-pw-1")
	status, body = e.do(t, "GET", "/api/me", alice, nil)
	if status != 200 || body["username"] != "alice" {
		t.Fatalf("alice me 异常: %d %v", status, body)
	}

	// member 触碰 admin 接口 → 403，且落越权审计
	status, body = e.do(t, "POST", "/api/users", alice, map[string]string{
		"username": "eve", "role": "member", "initial_password": "eve-init-pw-123",
	})
	if status != 403 || errCode(t, body) != "FORBIDDEN" {
		t.Fatalf("member 建号应 403: %d %v", status, body)
	}
	recs, total, err := e.st.ListAudit(context.Background(), audit.ActionAdminDenied, nil, 1, 10)
	if err != nil || total != 1 || recs[0].Result != audit.ResultDenied {
		t.Fatalf("越权审计缺失: total=%d err=%v", total, err)
	}

	// 分页列表
	status, body = e.do(t, "GET", "/api/users?page=1", admin, nil)
	if status != 200 || body["total"].(float64) != 2 {
		t.Fatalf("用户列表异常: %d %v", status, body)
	}
}

// US1 场景 1 补充：首登强制改密期间，非豁免接口一律 403 PASSWORD_CHANGE_REQUIRED。
func TestUS1MustChangeGate(t *testing.T) {
	e := newUS1Env(t)
	hash, _ := auth.HashPassword("initial-admin-pw")
	if _, err := e.st.EnsureInitialAdmin(context.Background(), hash); err != nil {
		t.Fatal(err)
	}
	status, body := e.do(t, "POST", "/api/login", "", map[string]string{"username": "admin", "password": "initial-admin-pw"})
	if status != 200 {
		t.Fatalf("登录失败: %d", status)
	}
	token := body["token"].(string)

	status, body = e.do(t, "GET", "/api/users", token, nil)
	if status != 403 || errCode(t, body) != "PASSWORD_CHANGE_REQUIRED" {
		t.Fatalf("改密门禁应 403: %d %v", status, body)
	}
	// 豁免：/api/me 可用
	if status, _ = e.do(t, "GET", "/api/me", token, nil); status != 200 {
		t.Fatalf("me 应豁免: %d", status)
	}
	// 改密参数校验：短新密 400、错旧密 401
	status, _ = e.do(t, "POST", "/api/change-password", token, map[string]string{"old_password": "initial-admin-pw", "new_password": "short"})
	if status != 400 {
		t.Fatalf("短新密应 400: %d", status)
	}
	status, _ = e.do(t, "POST", "/api/change-password", token, map[string]string{"old_password": "wrong-old-pw", "new_password": "long-enough-pw"})
	if status != 401 {
		t.Fatalf("错旧密应 401: %d", status)
	}
}

// US1 场景 2：未登录访问管理 API 一律 401 统一格式。
func TestUS1Unauthenticated(t *testing.T) {
	e := newUS1Env(t)
	for _, path := range []string{"/api/me", "/api/users", "/api/change-password"} {
		method := "GET"
		if path == "/api/change-password" {
			method = "POST"
		}
		status, body := e.do(t, method, path, "", nil)
		if status != 401 || errCode(t, body) != "UNAUTHENTICATED" {
			t.Fatalf("%s 未认证应 401 统一格式: %d %v", path, status, body)
		}
	}
	status, body := e.do(t, "GET", "/api/me", "not-a-jwt", nil)
	if status != 401 || errCode(t, body) != "UNAUTHENTICATED" {
		t.Fatalf("伪造 token 应 401: %d %v", status, body)
	}
}

// US1 场景 3：连续错密触发限速（同用户名与同 IP 双维度），提示明确。
func TestUS1LoginRateLimit(t *testing.T) {
	e := newUS1Env(t)
	e.bootstrapAdmin(t) // 注意：成功登录也消耗令牌，下面用独立用户名观察爆发窗口

	for i := 0; i < 4; i++ { // bootstrap 已消耗 1 次；再错 4 次耗尽桶（burst=5）
		status, _ := e.do(t, "POST", "/api/login", "", map[string]string{"username": "admin", "password": "wrong-password"})
		if status != 401 {
			t.Fatalf("第 %d 次错密应 401: %d", i+1, status)
		}
	}
	status, body := e.do(t, "POST", "/api/login", "", map[string]string{"username": "admin", "password": "wrong-password"})
	if status != 429 || errCode(t, body) != "RATE_LIMITED" {
		t.Fatalf("超限应 429: %d %v", status, body)
	}
	// 换用户名同 IP：IP 桶已空，同样 429
	status, body = e.do(t, "POST", "/api/login", "", map[string]string{"username": "someone-else", "password": "wrong-password"})
	if status != 429 || errCode(t, body) != "RATE_LIMITED" {
		t.Fatalf("同 IP 换名应 429: %d %v", status, body)
	}
}

// US1 场景 4：禁用即时生效（已签 JWT 与再次登录均拒绝）；启用后恢复；重置密码强制改密。
func TestUS1DisableAndReset(t *testing.T) {
	e := newUS1Env(t)
	admin := e.bootstrapAdmin(t)
	bobID := e.createUser(t, admin, "bob", "bob-init-pw-123")
	bob := e.loginChanged(t, "bob", "bob-init-pw-123", "bob-final-pw-123")

	// 禁用 → 已签 token 立即 401；再登录也 401
	status, _ := e.do(t, "POST", fmt.Sprintf("/api/users/%d/disable", bobID), admin, nil)
	if status != 200 {
		t.Fatalf("禁用失败: %d", status)
	}
	if status, _ = e.do(t, "GET", "/api/me", bob, nil); status != 401 {
		t.Fatalf("禁用后已签 token 应 401: %d", status)
	}
	status, body := e.do(t, "POST", "/api/login", "", map[string]string{"username": "bob", "password": "bob-final-pw-123"})
	if status != 401 {
		t.Fatalf("禁用后登录应 401: %d %v", status, body)
	}
	// 护栏：不能禁用自己
	status, _ = e.do(t, "POST", "/api/users/1/disable", admin, nil)
	if status != 400 {
		t.Fatalf("自禁用应 400: %d", status)
	}
	// 启用 → 原 token 恢复
	if status, _ = e.do(t, "POST", fmt.Sprintf("/api/users/%d/enable", bobID), admin, nil); status != 200 {
		t.Fatalf("启用失败: %d", status)
	}
	if status, _ = e.do(t, "GET", "/api/me", bob, nil); status != 200 {
		t.Fatalf("启用后原 token 应恢复: %d", status)
	}

	// 重置密码：旧密失效、新密可登且强制改密
	status, _ = e.do(t, "POST", fmt.Sprintf("/api/users/%d/reset-password", bobID), admin, map[string]string{"new_password": "bob-reset-pw-123"})
	if status != 200 {
		t.Fatalf("重置失败: %d", status)
	}
	status, _ = e.do(t, "POST", "/api/login", "", map[string]string{"username": "bob", "password": "bob-final-pw-123"})
	if status != 401 {
		t.Fatalf("旧密应失效: %d", status)
	}
	status, body = e.do(t, "POST", "/api/login", "", map[string]string{"username": "bob", "password": "bob-reset-pw-123"})
	if status != 200 || body["must_change_password"] != true {
		t.Fatalf("重置后应强制改密: %d %v", status, body)
	}
	// 不存在的用户 404
	status, _ = e.do(t, "POST", "/api/users/99999/enable", admin, nil)
	if status != 404 {
		t.Fatalf("不存在用户应 404: %d", status)
	}
}

// T011 联动：登录成功/失败、建号、改密、禁用/启用全部落审计（FR-011）。
func TestUS1AuditTrail(t *testing.T) {
	e := newUS1Env(t)
	admin := e.bootstrapAdmin(t)
	bobID := e.createUser(t, admin, "bob", "bob-init-pw-123")
	e.loginChanged(t, "bob", "bob-init-pw-123", "bob-final-pw-123")
	e.do(t, "POST", "/api/login", "", map[string]string{"username": "bob", "password": "wrong-password"})
	e.do(t, "POST", fmt.Sprintf("/api/users/%d/disable", bobID), admin, nil)
	e.do(t, "POST", fmt.Sprintf("/api/users/%d/enable", bobID), admin, nil)

	ctx := context.Background()
	logins, total, err := e.st.ListAudit(ctx, audit.ActionLogin, nil, 1, 50)
	if err != nil || total != 3 { // admin 首登×1 + bob 首登×1 + bob 错密×1
		t.Fatalf("登录审计数不符: total=%d err=%v", total, err)
	}
	var ok, denied int
	for _, r := range logins {
		switch r.Result {
		case audit.ResultOK:
			ok++
		case audit.ResultDenied:
			denied++
		}
		if r.CreatedAt.IsZero() || r.ObjectType != "user" {
			t.Fatalf("审计字段不完整: %+v", r)
		}
	}
	if ok != 2 || denied != 1 {
		t.Fatalf("登录审计结果分布不符: ok=%d denied=%d", ok, denied)
	}
	for _, action := range []string{audit.ActionUserCreate, audit.ActionChangePassword, audit.ActionUserDisable, audit.ActionUserEnable} {
		_, total, err := e.st.ListAudit(ctx, action, nil, 1, 10)
		if err != nil || total == 0 {
			t.Fatalf("缺少 %s 审计: total=%d err=%v", action, total, err)
		}
	}
	// actor 过滤：admin 的建号记录
	recs, total, err := e.st.ListAudit(ctx, audit.ActionUserCreate, audit.ActorPtr(1), 1, 10)
	if err != nil || total != 1 || recs[0].ObjectID != "bob" || recs[0].ActorID == nil || *recs[0].ActorID != 1 {
		t.Fatalf("建号审计不符: total=%d recs=%+v err=%v", total, recs, err)
	}
}
