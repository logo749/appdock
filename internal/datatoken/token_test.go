// T016 集成测试：数据 token 换发门禁 + 真实 PostgREST 鉴权（SC-003）。
// 运行：APPDOCK_TEST_DSN=... go test ./internal/datatoken -run TestIsolation -v
package datatoken_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/datatoken"
	"github.com/logo749/appdock/internal/modeling"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/testutil"
	"github.com/logo749/appdock/internal/web"
)

const dtSecret = "0123456789abcdef0123456789abcdef"

type dtEnv struct {
	st     *store.Store
	svc    *apps.Service
	eng    *modeling.Engine
	issuer *auth.TokenIssuer
	srv    *httptest.Server
	ctx    context.Context
	alice  int64
	bob    int64
	admin  int64
}

func newDTEnv(t *testing.T) *dtEnv {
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
	hash, err := auth.HashPassword("dt-test-pw-1")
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
	issuer, err := auth.NewTokenIssuer(dtSecret)
	if err != nil {
		t.Fatal(err)
	}
	rec := audit.NewRecorder(st)
	svc := apps.NewService(st, rec)
	eng := modeling.NewEngine(st.Pool, rec)
	svc.SetProvisioner(eng.Provision)
	cfg := &config.Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), PostgRESTURL: "http://127.0.0.1:1"}
	router := web.NewRouter(web.Deps{Config: cfg, Issuer: issuer, Users: st, Version: "test"})
	apps.RegisterREST(router, svc)
	datatoken.RegisterREST(router, svc, issuer)
	srv := httptest.NewServer(router)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &dtEnv{st: st, svc: svc, eng: eng, issuer: issuer, srv: srv, ctx: ctx,
		alice: mkUser("alice", "member"), bob: mkUser("bob", "member"), admin: mkUser("rootadmin", "admin")}
}

func (e *dtEnv) portal(t *testing.T, uid int64) string {
	t.Helper()
	tok, err := e.issuer.IssuePortal(uid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// exchange 调 POST /api/apps/{slug}/token。
func (e *dtEnv) exchange(t *testing.T, slug, portalTok string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/apps/"+slug+"/token", nil)
	if portalTok != "" {
		req.Header.Set("Authorization", "Bearer "+portalTok)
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

// TestIsolationDataToken 换发门禁（B11 修订：published 全员；draft 仅 owner/admin）+
// 数据 token 经真实 PostgREST 的签名/过期/跨应用校验。
func TestIsolationDataToken(t *testing.T) {
	e := newDTEnv(t)
	dsn := os.Getenv("APPDOCK_TEST_DSN")
	base := testutil.StartPostgREST(t, dsn, dtSecret)

	// alice 注册 draft 应用并建表（供给 schema/角色）
	app, err := e.svc.Create(e.ctx, e.alice, "todo-app", "待办", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.eng.CreateTable(e.ctx, app, "tasks", []modeling.Column{
		{Name: "title", Type: "text", Nullable: false},
	}); err != nil {
		t.Fatal(err)
	}

	// 未认证 401
	if status, _ := e.exchange(t, "todo-app", ""); status != 401 {
		t.Fatalf("未认证应 401，得到 %d", status)
	}
	// draft：owner 200，他人 404，admin 200
	status, body := e.exchange(t, "todo-app", e.portal(t, e.alice))
	if status != 200 {
		t.Fatalf("owner 换发 draft 应 200: %d %v", status, body)
	}
	dataTok, _ := body["token"].(string)
	if exp, _ := body["expires_in"].(float64); exp != 3600 || dataTok == "" {
		t.Fatalf("出参不符: %v", body)
	}
	claims, err := e.issuer.Parse(dataTok)
	if err != nil || claims.Role != "app_todo-app" || claims.AppID != "todo-app" {
		t.Fatalf("数据 token claims 不符: %v %+v", err, claims)
	}
	if status, _ := e.exchange(t, "todo-app", e.portal(t, e.bob)); status != 404 {
		t.Fatalf("他人换发 draft 应 404，得到 %d", status)
	}
	if status, _ := e.exchange(t, "todo-app", e.portal(t, e.admin)); status != 200 {
		t.Fatalf("admin 换发 draft 应 200，得到 %d", status)
	}
	if status, _ := e.exchange(t, "no-such-app", e.portal(t, e.alice)); status != 404 {
		t.Fatalf("不存在应用应 404，得到 %d", status)
	}

	// 数据 token 经真实 PostgREST：本应用 200（draft 也可达，B11 修订）
	get := func(tok, profile string) int {
		req, _ := http.NewRequest(http.MethodGet, base+"/tasks", nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		req.Header.Set("Accept-Profile", profile)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	// PostgREST schema 缓存经 NOTIFY 异步重载：轮询等待新表可见（≤10s）
	deadline := time.Now().Add(10 * time.Second)
	for {
		s := get(dataTok, "app_todo-app")
		if s == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("本应用数据 token 应 200，得到 %d", s)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// 过期 token 401（手工签发同密钥过期 JWT）
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.Claims{
		Role:  "app_todo-app",
		AppID: "todo-app",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(e.alice, 10),
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)),
		},
	}).SignedString([]byte(dtSecret))
	if err != nil {
		t.Fatal(err)
	}
	if s := get(expired, "app_todo-app"); s != 401 {
		t.Fatalf("过期 token 应 401，得到 %d", s)
	}
	// 篡改签名 401
	if s := get(dataTok+"x", "app_todo-app"); s != 401 {
		t.Fatalf("篡改 token 应 401，得到 %d", s)
	}

	// published 后全员可换发
	if _, err := e.st.Pool.Exec(e.ctx, `UPDATE platform.apps SET status='published' WHERE slug='todo-app'`); err != nil {
		t.Fatal(err)
	}
	status, body = e.exchange(t, "todo-app", e.portal(t, e.bob))
	if status != 200 {
		t.Fatalf("published 全员换发应 200: %d %v", status, body)
	}
	bobTok, _ := body["token"].(string)
	if s := get(bobTok, "app_todo-app"); s != 200 {
		t.Fatalf("published 数据 token 应 200，得到 %d", s)
	}
}
