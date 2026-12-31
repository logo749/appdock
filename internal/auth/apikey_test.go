// T017 集成测试：API Key 生命周期（签发/轮换/吊销/禁用即时）+ 接入包 zip + 真实 MCP HTTP 鉴权。
// 运行：APPDOCK_TEST_DSN=... go test ./internal/auth -run 'TestAPIKey|TestSkillpack' -v
package auth_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	appdock "github.com/logo749/appdock"
	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/mcpserver"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const keyTestSecret = "0123456789abcdef0123456789abcdef"

type keyEnv struct {
	st     *store.Store
	issuer *auth.TokenIssuer
	srv    *httptest.Server
	ctx    context.Context
	alice  int64
	bob    int64
	admin  int64
}

func newKeyEnv(t *testing.T) *keyEnv {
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
	hash, err := auth.HashPassword("key-test-pw-1")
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
	issuer, err := auth.NewTokenIssuer(keyTestSecret)
	if err != nil {
		t.Fatal(err)
	}
	rec := audit.NewRecorder(st)
	mcpSrv := mcpserver.New(auth.KeyAuth{Keys: st}, "test")
	appSvc := apps.NewService(st, rec)
	mcpSrv.RegisterAppTools(appSvc)
	cfg := &config.Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), PostgRESTURL: "http://127.0.0.1:1"}
	router := web.NewRouter(web.Deps{Config: cfg, Issuer: issuer, Users: st, MCP: mcpSrv.Handler(), Version: "test"})
	auth.NewHandlers(st, issuer, rec).Register(router)
	auth.NewKeyHandlers(st, st, rec, appdock.SkillFS, appdock.TemplateFS).Register(router)
	apps.RegisterREST(router, appSvc)
	srv := httptest.NewServer(router)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &keyEnv{st: st, issuer: issuer, srv: srv, ctx: ctx,
		alice: mkUser("alice", "member"), bob: mkUser("bob", "member"), admin: mkUser("rootadmin", "admin")}
}

func (e *keyEnv) portal(t *testing.T, uid int64) string {
	t.Helper()
	tok, err := e.issuer.IssuePortal(uid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (e *keyEnv) do(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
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

type keyTransport struct{ key string }

func (k keyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if k.key != "" {
		r.Header.Set("Authorization", "Bearer "+k.key)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// mcpConnect 以 key 走真实 HTTP 握手（失败即鉴权拒绝）。
func (e *keyEnv) mcpConnect(t *testing.T, key string) (*mcp.ClientSession, error) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "key-test", Version: "0"}, nil)
	cs, err := client.Connect(e.ctx, &mcp.StreamableClientTransport{
		Endpoint:             e.srv.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: keyTransport{key: key}},
		DisableStandaloneSSE: true,
	}, nil)
	if cs != nil {
		t.Cleanup(func() { cs.Close() })
	}
	return cs, err
}

// TestAPIKey 生成格式、签发/轮换/吊销/禁用即时生效、归属门禁、MCP 身份映射。
func TestAPIKey(t *testing.T) {
	e := newKeyEnv(t)
	aliceTok := e.portal(t, e.alice)
	bobTok := e.portal(t, e.bob)
	adminTok := e.portal(t, e.admin)

	// 生成格式与唯一性
	p1, h1, err := auth.GenerateAPIKey()
	if err != nil || !strings.HasPrefix(p1, "adk_") || len(p1) != 4+64 || h1 != auth.HashAPIKey(p1) {
		t.Fatalf("key 生成不符: %s %v", p1, err)
	}
	p2, _, _ := auth.GenerateAPIKey()
	if p1 == p2 {
		t.Fatal("两次生成不应相同")
	}

	// 未认证 401
	if status, _ := e.do(t, "GET", "/api/keys", "", nil); status != 401 {
		t.Fatalf("未认证应 401，得到 %d", status)
	}
	// 非法 name 400
	if status, _ := e.do(t, "POST", "/api/keys", aliceTok, map[string]any{"name": ""}); status != 400 {
		t.Fatalf("空 name 应 400，得到 %d", status)
	}

	// 签发 → 明文仅此次；列表无明文
	status, body := e.do(t, "POST", "/api/keys", aliceTok, map[string]any{"name": "opencode"})
	key1, _ := body["key"].(string)
	if status != 201 || !strings.HasPrefix(key1, "adk_") {
		t.Fatalf("签发不符: %d %v", status, body)
	}
	status, body = e.do(t, "GET", "/api/keys", aliceTok, nil)
	keys, _ := body["keys"].([]any)
	if status != 200 || len(keys) != 1 {
		t.Fatalf("列表不符: %d %v", status, body)
	}
	if kb, _ := json.Marshal(keys); strings.Contains(string(kb), key1) {
		t.Fatal("列表不应含明文 key")
	}

	// key → MCP 真实 HTTP 握手 + create_app 身份映射
	cs, err := e.mcpConnect(t, key1)
	if err != nil {
		t.Fatalf("有效 key 握手失败: %v", err)
	}
	res, err := cs.CallTool(e.ctx, &mcp.CallToolParams{Name: "create_app", Arguments: map[string]any{
		"slug": "key-app", "display_name": "凭据应用",
	}})
	if err != nil || res.IsError {
		t.Fatalf("key 身份 create_app 失败: %v %+v", err, res)
	}
	var appRow int64
	if err := e.st.Pool.QueryRow(e.ctx, `SELECT owner_id FROM platform.apps WHERE slug='key-app'`).Scan(&appRow); err != nil || appRow != e.alice {
		t.Fatalf("key 应映射 alice: owner=%d err=%v", appRow, err)
	}

	// 轮换：再签发 → 旧 key 即时失效（一人一 key）
	status, body = e.do(t, "POST", "/api/keys", aliceTok, map[string]any{"name": "opencode-2"})
	key2, _ := body["key"].(string)
	id2 := int64(body["id"].(float64))
	if status != 201 || key2 == key1 {
		t.Fatalf("轮换签发不符: %d %v", status, body)
	}
	if _, err := e.mcpConnect(t, key1); err == nil {
		t.Fatal("轮换后旧 key 应被拒")
	}
	if _, err := e.mcpConnect(t, key2); err != nil {
		t.Fatalf("新 key 应可用: %v", err)
	}
	status, body = e.do(t, "GET", "/api/keys", aliceTok, nil)
	keys, _ = body["keys"].([]any)
	active := 0
	for _, k := range keys {
		if k.(map[string]any)["revoked_at"] == nil {
			active++
		}
	}
	if len(keys) != 2 || active != 1 {
		t.Fatalf("应 2 条历史 1 条有效: %v", keys)
	}

	// 吊销归属：bob 吊销 alice 的 key → 403；本人 → 200；吊销后 MCP 拒绝
	if status, _ := e.do(t, "DELETE", "/api/keys/"+itoa(id2), bobTok, nil); status != 403 {
		t.Fatalf("他人吊销应 403，得到 %d", status)
	}
	if status, _ := e.do(t, "DELETE", "/api/keys/"+itoa(id2), aliceTok, nil); status != 200 {
		t.Fatalf("本人吊销应 200，得到 %d", status)
	}
	if _, err := e.mcpConnect(t, key2); err == nil {
		t.Fatal("吊销后 key 应被拒")
	}
	// admin 可吊销他人 key（先给 bob 签发）
	status, body = e.do(t, "POST", "/api/keys", bobTok, map[string]any{"name": "bob-key"})
	bobKeyID := int64(body["id"].(float64))
	if status != 201 {
		t.Fatalf("bob 签发失败: %d", status)
	}
	if status, _ := e.do(t, "DELETE", "/api/keys/"+itoa(bobKeyID), adminTok, nil); status != 200 {
		t.Fatalf("admin 吊销他人应 200，得到 %d", status)
	}
	// 不存在的 key 404
	if status, _ := e.do(t, "DELETE", "/api/keys/999999", aliceTok, nil); status != 404 {
		t.Fatalf("不存在 key 应 404，得到 %d", status)
	}

	// 禁用即时：alice 再签发 → admin 禁用 alice → key 被拒
	status, body = e.do(t, "POST", "/api/keys", aliceTok, map[string]any{"name": "opencode-3"})
	key3, _ := body["key"].(string)
	if status != 201 {
		t.Fatalf("再签发失败: %d", status)
	}
	if _, err := e.mcpConnect(t, key3); err != nil {
		t.Fatalf("禁用前应可用: %v", err)
	}
	if status, _ := e.do(t, "POST", "/api/users/"+itoa(e.alice)+"/disable", adminTok, nil); status != 200 {
		t.Fatalf("禁用失败: %d", status)
	}
	if _, err := e.mcpConnect(t, key3); err == nil {
		t.Fatal("禁用用户 key 应即时被拒")
	}

	// 审计：key.create×4（alice3+bob1）/key.revoke×2/admin_denied×1
	var creates, revokes, denied int
	_ = e.st.Pool.QueryRow(e.ctx, `SELECT count(*) FROM platform.audit_logs WHERE action='key.create' AND result='ok'`).Scan(&creates)
	_ = e.st.Pool.QueryRow(e.ctx, `SELECT count(*) FROM platform.audit_logs WHERE action='key.revoke' AND result='ok'`).Scan(&revokes)
	_ = e.st.Pool.QueryRow(e.ctx, `SELECT count(*) FROM platform.audit_logs WHERE action='auth.admin_denied' AND object_type='key'`).Scan(&denied)
	if creates != 4 || revokes != 2 || denied != 1 {
		t.Fatalf("审计计数不符: creates=%d revokes=%d denied=%d", creates, revokes, denied)
	}
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}

// TestSkillpack 接入包 zip 内容完整、含新 key 明文（轮换）、key 可用、模板源码在包内。
func TestSkillpack(t *testing.T) {
	e := newKeyEnv(t)
	aliceTok := e.portal(t, e.alice)

	// 先手工签发一个 key，验证下载接入包会轮换它
	_, body := e.do(t, "POST", "/api/keys", aliceTok, map[string]any{"name": "old"})
	oldKey, _ := body["key"].(string)

	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/skillpack", nil)
	req.Header.Set("Authorization", "Bearer "+aliceTok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("skillpack 响应不符: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	zb, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	if err != nil {
		t.Fatalf("zip 解析失败: %v", err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = b
	}
	for _, name := range []string{
		"SKILL.md", "conventions.md", "mcp-config.json", "README.md",
		"template/app.json", "template/vite.config.ts", "template/package.json",
		"template/index.html", "template/src/lib/platform.ts", "template/src/App.tsx",
	} {
		if len(files[name]) == 0 {
			t.Fatalf("接入包缺文件: %s", name)
		}
	}
	if !strings.Contains(string(files["SKILL.md"]), "create_app") ||
		!strings.Contains(string(files["conventions.md"]), "Accept-Profile") {
		t.Fatal("Skill/规范内容不符")
	}
	// mcp-config 渲染：含新 key 与 /mcp URL
	cfg := string(files["mcp-config.json"])
	if !strings.Contains(cfg, "/mcp") || strings.Contains(cfg, "{{") {
		t.Fatalf("mcp-config 渲染不符: %s", cfg)
	}
	m := regexp.MustCompile(`adk_[0-9a-f]{64}`).FindString(cfg)
	if m == "" || m == oldKey {
		t.Fatalf("接入包应含新签发 key: %s", cfg)
	}
	// 新 key 可用；旧 key 已轮换失效
	if _, err := e.mcpConnect(t, m); err != nil {
		t.Fatalf("接入包 key 应可用: %v", err)
	}
	if _, err := e.mcpConnect(t, oldKey); err == nil {
		t.Fatal("下载接入包后旧 key 应失效")
	}
	// 一人一 key：仅一条有效
	_, body = e.do(t, "GET", "/api/keys", aliceTok, nil)
	keys, _ := body["keys"].([]any)
	active := 0
	for _, k := range keys {
		if k.(map[string]any)["revoked_at"] == nil {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("应仅 1 条有效 key，得到 %d", active)
	}
	// 未认证 401
	req2, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/skillpack", nil)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 401 {
		t.Fatalf("未认证下载应 401，得到 %d", resp2.StatusCode)
	}
}
