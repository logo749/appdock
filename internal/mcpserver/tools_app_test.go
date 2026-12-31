// T013 MCP 工具测试：进程内 MCP 客户端调用 create_app / list_my_apps（真实 PG）。
// 运行：APPDOCK_TEST_DSN=... go test ./internal/mcpserver -run TestApp -v
package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestAppTools 真实 PG + 进程内 MCP：注册、冲突错误码、本人列表。
func TestAppTools(t *testing.T) {
	dsn := os.Getenv("APPDOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("APPDOCK_TEST_DSN 未设置，跳过集成测试")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试 PG 失败: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool.Exec(ctx, `TRUNCATE platform.users, platform.audit_logs RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("mcp-test-pw-1")
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "mcpuser", "member", hash)
	if err != nil {
		t.Fatal(err)
	}

	svc := apps.NewService(st, audit.NewRecorder(st))
	srv := New(stubAuth{}, "test")
	srv.RegisterAppTools(svc)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	// 进程内传输不逐调用透传客户端 ctx：身份在 Connect ctx 注入（HTTP 通道由 Handler 按请求注入）。
	if _, err := srv.mcp.Connect(WithUser(ctx, u.ID), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "script-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	// tools/list 含 app 组工具
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	if !names["create_app"] || !names["list_my_apps"] {
		t.Fatalf("tools/list 缺 app 组工具: %v", names)
	}

	userCtx := WithUser(ctx, u.ID)

	// create_app 正常
	res, err := cs.CallTool(userCtx, &mcp.CallToolParams{Name: "create_app", Arguments: map[string]any{
		"slug": "crm-lite", "display_name": "轻量 CRM", "description": "客户跟进",
	}})
	if err != nil || res.IsError {
		t.Fatalf("create_app 失败: err=%v result=%+v", err, res)
	}
	var out struct {
		Slug        string `json:"slug"`
		DisplayName string `json:"display_name"`
		Status      string `json:"status"`
		RestBase    string `json:"rest_base"`
		Profile     string `json:"profile"`
	}
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Slug != "crm-lite" || out.Status != "draft" || out.RestBase != "/rest" || out.Profile != "app_crm-lite" {
		t.Fatalf("create_app 出参不符: %+v", out)
	}

	// slug 冲突：IsError + 文本 JSON 含 CONFLICT
	res, err = cs.CallTool(userCtx, &mcp.CallToolParams{Name: "create_app", Arguments: map[string]any{
		"slug": "crm-lite", "display_name": "重复",
	}})
	if err != nil {
		t.Fatalf("协议层不应报错: %v", err)
	}
	if !res.IsError {
		t.Fatal("重复 slug 应 IsError")
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(text.Text, "CONFLICT") {
		t.Fatalf("错误文本应含 CONFLICT: %+v", res.Content[0])
	}

	// 非法 slug：VALIDATION
	res, err = cs.CallTool(userCtx, &mcp.CallToolParams{Name: "create_app", Arguments: map[string]any{
		"slug": "Bad!", "display_name": "非法",
	}})
	if err != nil || !res.IsError {
		t.Fatalf("非法 slug 应 IsError: err=%v res=%+v", err, res)
	}
	if text, ok := res.Content[0].(*mcp.TextContent); !ok || !strings.Contains(text.Text, "VALIDATION") {
		t.Fatalf("错误文本应含 VALIDATION: %+v", res.Content[0])
	}

	// list_my_apps：仅本人，含 tables_count
	res, err = cs.CallTool(userCtx, &mcp.CallToolParams{Name: "list_my_apps", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_my_apps 失败: err=%v res=%+v", err, res)
	}
	b, _ = json.Marshal(res.StructuredContent)
	var list struct {
		Apps []struct {
			Slug        string `json:"slug"`
			TablesCount int    `json:"tables_count"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Apps) != 1 || list.Apps[0].Slug != "crm-lite" || list.Apps[0].TablesCount != 0 {
		t.Fatalf("list_my_apps 出参不符: %+v", list)
	}
}
