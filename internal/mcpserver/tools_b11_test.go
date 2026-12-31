// T015/T016 集成测试：MCP schema/data 组工具（真实 PG + 真实 PostgREST）。
// 运行：APPDOCK_TEST_DSN=... go test ./internal/mcpserver -run 'TestSchemaTools|TestDataTools' -v
package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/modeling"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/testutil"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const b11Secret = "0123456789abcdef0123456789abcdef"

type b11Env struct {
	st     *store.Store
	svc    *apps.Service
	eng    *modeling.Engine
	issuer *auth.TokenIssuer
	srv    *Server
	ctx    context.Context
	alice  int64
	bob    int64
}

func newB11Env(t *testing.T) *b11Env {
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
	// 清理历史测试遗留的 app_% schema/role（与 modeling 测试一致）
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
	hash, err := auth.HashPassword("b11-test-pw-1")
	if err != nil {
		t.Fatal(err)
	}
	mkUser := func(name string) int64 {
		u, err := st.CreateUser(ctx, name, "member", hash)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.UpdatePassword(ctx, u.ID, hash, false); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	issuer, err := auth.NewTokenIssuer(b11Secret)
	if err != nil {
		t.Fatal(err)
	}
	rec := audit.NewRecorder(st)
	svc := apps.NewService(st, rec)
	eng := modeling.NewEngine(st.Pool, rec)
	svc.SetProvisioner(eng.Provision)
	srv := New(stubAuth{}, "test")
	srv.RegisterAppTools(svc)
	srv.RegisterSchemaTools(svc, eng)
	t.Cleanup(func() { st.Close() })
	return &b11Env{st: st, svc: svc, eng: eng, issuer: issuer, srv: srv, ctx: ctx,
		alice: mkUser("alice"), bob: mkUser("bob")}
}

// session 以指定用户身份建立进程内 MCP 会话（身份在 Connect ctx 注入）。
func (e *b11Env) session(t *testing.T, uid int64) *mcp.ClientSession {
	t.Helper()
	ct, stp := mcp.NewInMemoryTransports()
	if _, err := e.srv.mcp.Connect(WithUser(e.ctx, uid), stp, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "b11-client", Version: "0"}, nil)
	cs, err := client.Connect(e.ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// callOK 调用工具并要求成功，返回结构化出参 JSON。
func callOK(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) []byte {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res.IsError {
		msg := ""
		if res != nil && len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				msg = tc.Text
			}
		}
		t.Fatalf("%s 应成功: err=%v text=%s", name, err, msg)
	}
	b, _ := json.Marshal(res.StructuredContent)
	return b
}

// callErrCode 调用工具并要求 IsError，断言错误文本含指定错误码。
func callErrCode(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, code string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s 协议层不应报错: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s 应 IsError（期望 %s）: %+v", name, code, res)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(text.Text, code) {
		t.Fatalf("%s 错误文本应含 %s: %+v", name, code, res.Content[0])
	}
}

// TestSchemaTools schema 组：建表/增列/列表/描述 + 门禁与校验错误码。
func TestSchemaTools(t *testing.T) {
	e := newB11Env(t)
	alice := e.session(t, e.alice)
	bob := e.session(t, e.bob)

	callOK(t, alice, "create_app", map[string]any{"slug": "crm-app", "display_name": "CRM"})

	// create_table：自动补 id/created_at，rest_example 指向 /rest + Profile
	b := callOK(t, alice, "create_table", map[string]any{
		"app": "crm-app", "table": "contacts",
		"columns": []any{
			map[string]any{"name": "name", "type": "text", "nullable": false},
			map[string]any{"name": "score", "type": "numeric", "default": "0"},
		},
	})
	var ct struct {
		Table   string `json:"table"`
		Columns []struct {
			Name     string  `json:"name"`
			Type     string  `json:"type"`
			Nullable bool    `json:"nullable"`
			Default  *string `json:"default"`
		} `json:"columns"`
		RestExample string `json:"rest_example"`
	}
	if err := json.Unmarshal(b, &ct); err != nil {
		t.Fatal(err)
	}
	if ct.Table != "contacts" || len(ct.Columns) != 4 {
		t.Fatalf("create_table 出参不符: %+v", ct)
	}
	if ct.Columns[0].Name != "id" || ct.Columns[len(ct.Columns)-1].Name != "created_at" {
		t.Fatalf("应自动补 id（首列）/created_at（末列）: %+v", ct.Columns)
	}
	if !strings.Contains(ct.RestExample, "/rest/contacts") || !strings.Contains(ct.RestExample, "app_crm-app") {
		t.Fatalf("rest_example 不符: %s", ct.RestExample)
	}

	// 重复建表 CONFLICT；非法类型 VALIDATION
	callErrCode(t, alice, "create_table", map[string]any{
		"app": "crm-app", "table": "contacts",
		"columns": []any{map[string]any{"name": "x", "type": "text"}},
	}, "CONFLICT")
	callErrCode(t, alice, "create_table", map[string]any{
		"app": "crm-app", "table": "bad_type",
		"columns": []any{map[string]any{"name": "x", "type": "varchar"}},
	}, "VALIDATION")

	// add_column：nullable 默认 true
	b = callOK(t, alice, "add_column", map[string]any{
		"app": "crm-app", "table": "contacts",
		"column": map[string]any{"name": "email", "type": "text"},
	})
	var ac struct {
		Columns []struct {
			Name     string `json:"name"`
			Nullable bool   `json:"nullable"`
		} `json:"columns"`
	}
	if err := json.Unmarshal(b, &ac); err != nil {
		t.Fatal(err)
	}
	last := ac.Columns[len(ac.Columns)-1]
	if last.Name != "email" || !last.Nullable {
		t.Fatalf("add_column 应默认 nullable=true: %+v", ac)
	}

	// list_tables / describe_table
	b = callOK(t, alice, "list_tables", map[string]any{"app": "crm-app"})
	var lt struct {
		Tables []struct {
			Name         string `json:"name"`
			ColumnsCount int    `json:"columns_count"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(b, &lt); err != nil {
		t.Fatal(err)
	}
	if len(lt.Tables) != 1 || lt.Tables[0].Name != "contacts" || lt.Tables[0].ColumnsCount != 5 {
		t.Fatalf("list_tables 不符: %+v", lt)
	}
	b = callOK(t, alice, "describe_table", map[string]any{"app": "crm-app", "table": "contacts"})
	var dt struct {
		Columns     []map[string]any `json:"columns"`
		RestExample string           `json:"rest_example"`
	}
	if err := json.Unmarshal(b, &dt); err != nil {
		t.Fatal(err)
	}
	if len(dt.Columns) != 5 || dt.RestExample == "" {
		t.Fatalf("describe_table 不符: %+v", dt)
	}

	// 门禁：他人应用 FORBIDDEN_APP；不存在 NOT_FOUND
	callErrCode(t, bob, "create_table", map[string]any{
		"app": "crm-app", "table": "steal",
		"columns": []any{map[string]any{"name": "x", "type": "text"}},
	}, "FORBIDDEN_APP")
	callErrCode(t, bob, "list_tables", map[string]any{"app": "no-such-app"}, "NOT_FOUND")

	// 审计：建表/增列落库
	var n int
	if err := e.st.Pool.QueryRow(e.ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action IN ('model.create_table','model.add_column') AND result='ok'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("schema 审计应 2 条 ok，得到 %d", n)
	}
}

// TestDataTools data 组：真实 PostgREST 通道 CRUD + 过滤/分页 + 门禁 + 跨应用硬隔离（SC-003）。
func TestDataTools(t *testing.T) {
	e := newB11Env(t)
	dsn := os.Getenv("APPDOCK_TEST_DSN")
	base := testutil.StartPostgREST(t, dsn, b11Secret)
	e.srv.RegisterDataTools(e.svc, e.issuer, base)

	alice := e.session(t, e.alice)
	bob := e.session(t, e.bob)

	callOK(t, alice, "create_app", map[string]any{"slug": "shop-app", "display_name": "小店"})
	callOK(t, alice, "create_table", map[string]any{
		"app": "shop-app", "table": "items",
		"columns": []any{
			map[string]any{"name": "name", "type": "text", "nullable": false},
			map[string]any{"name": "qty", "type": "int"},
		},
	})

	// insert：返回落库行（含自动 id）
	b := callOK(t, alice, "insert_records", map[string]any{
		"app": "shop-app", "table": "items",
		"rows": []any{
			map[string]any{"name": "apple", "qty": 3},
			map[string]any{"name": "pear", "qty": 5},
		},
	})
	var ins struct {
		Inserted []map[string]any `json:"inserted"`
		Count    int              `json:"count"`
	}
	if err := json.Unmarshal(b, &ins); err != nil {
		t.Fatal(err)
	}
	if ins.Count != 2 || ins.Inserted[0]["id"] == nil {
		t.Fatalf("insert 出参不符: %+v", ins)
	}

	// query：结构化过滤 + 排序
	b = callOK(t, alice, "query_records", map[string]any{
		"app": "shop-app", "table": "items",
		"filter": []any{map[string]any{"col": "qty", "op": "gte", "value": 4}},
		"order":  "qty.desc",
	})
	var q struct {
		Rows     []map[string]any `json:"rows"`
		Returned int              `json:"returned"`
	}
	if err := json.Unmarshal(b, &q); err != nil {
		t.Fatal(err)
	}
	if q.Returned != 1 || q.Rows[0]["name"] != "pear" {
		t.Fatalf("query 过滤不符: %+v", q)
	}

	// query：in 过滤 + 投影 + limit 上限（新变量接收，避免复用 map 被 JSON 合并）
	b = callOK(t, alice, "query_records", map[string]any{
		"app": "shop-app", "table": "items",
		"select": []any{"name"},
		"filter": []any{map[string]any{"col": "name", "op": "in", "value": []any{"apple", "pear"}}},
		"limit":  1,
	})
	var q2 struct {
		Rows     []map[string]any `json:"rows"`
		Returned int              `json:"returned"`
	}
	if err := json.Unmarshal(b, &q2); err != nil {
		t.Fatal(err)
	}
	if q2.Returned != 1 || len(q2.Rows[0]) != 1 || q2.Rows[0]["name"] == nil {
		t.Fatalf("select/limit 不符: %+v", q2)
	}
	callErrCode(t, alice, "query_records", map[string]any{
		"app": "shop-app", "table": "items", "limit": 101,
	}, "VALIDATION")
	// 注入式列名拒绝
	callErrCode(t, alice, "query_records", map[string]any{
		"app": "shop-app", "table": "items",
		"filter": []any{map[string]any{"col": "qty; DROP TABLE items", "op": "eq", "value": 1}},
	}, "VALIDATION")

	// update：非空 filter；空 filter 拒绝
	b = callOK(t, alice, "update_records", map[string]any{
		"app": "shop-app", "table": "items",
		"filter": []any{map[string]any{"col": "name", "op": "eq", "value": "apple"}},
		"patch":  map[string]any{"qty": 9},
	})
	var aff struct {
		Affected int `json:"affected"`
	}
	if err := json.Unmarshal(b, &aff); err != nil {
		t.Fatal(err)
	}
	if aff.Affected != 1 {
		t.Fatalf("update 应影响 1 行: %+v", aff)
	}
	callErrCode(t, alice, "update_records", map[string]any{
		"app": "shop-app", "table": "items", "filter": []any{}, "patch": map[string]any{"qty": 0},
	}, "VALIDATION")

	// delete：非空 filter；空 filter 拒绝
	b = callOK(t, alice, "delete_records", map[string]any{
		"app": "shop-app", "table": "items",
		"filter": []any{map[string]any{"col": "name", "op": "eq", "value": "pear"}},
	})
	if err := json.Unmarshal(b, &aff); err != nil {
		t.Fatal(err)
	}
	if aff.Affected != 1 {
		t.Fatalf("delete 应影响 1 行: %+v", aff)
	}
	callErrCode(t, alice, "delete_records", map[string]any{
		"app": "shop-app", "table": "items", "filter": []any{},
	}, "VALIDATION")

	// 门禁：他人应用数据工具 FORBIDDEN_APP
	callErrCode(t, bob, "query_records", map[string]any{"app": "shop-app", "table": "items"}, "FORBIDDEN_APP")

	// SC-003 数据库层硬隔离：bob 的应用 token + 他人 Profile 直连 PostgREST 被拒
	callOK(t, bob, "create_app", map[string]any{"slug": "blog-app", "display_name": "博客"})
	bobTok, err := e.issuer.IssueAppToken(e.bob, "blog-app", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/items", nil)
	req.Header.Set("Authorization", "Bearer "+bobTok)
	req.Header.Set("Accept-Profile", "app_shop-app")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("跨应用访问应 401/403，得到 %d", resp.StatusCode)
	}

	// 匿名拒绝（未配 db-anon-role）
	req2, _ := http.NewRequest(http.MethodGet, base+"/items", nil)
	req2.Header.Set("Accept-Profile", "app_shop-app")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("匿名应 401，得到 %d", resp2.StatusCode)
	}
}
