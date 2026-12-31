// T028 get_logs 测试：进程内 MCP + 真实 PG。publish=本人应用审计日志；server=运行环形缓冲（仅 admin）。
// 运行：APPDOCK_TEST_DSN=... go test ./internal/mcpserver -run TestLogs -v
package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLogs(t *testing.T) {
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
	if _, err := st.Pool.Exec(ctx, `TRUNCATE platform.users, platform.audit_logs, platform.apps RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("logs-test-pw-1")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := st.CreateUser(ctx, "logsdev", "member", hash)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(ctx, "logsdev2", "member", hash)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.CreateUser(ctx, "logsroot", "admin", hash)
	if err != nil {
		t.Fatal(err)
	}

	rec := audit.NewRecorder(st)
	svc := apps.NewService(st, rec)
	if _, err := svc.Create(ctx, alice.ID, "log-app", "日志应用", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, bob.ID, "other-app", "他人应用", ""); err != nil {
		t.Fatal(err)
	}

	// 种子审计：log-app 成功+失败各一条，other-app 一条（新→旧应为 other→error→ok）。
	rec.Record(ctx, audit.Entry{ActorID: audit.ActorPtr(alice.ID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: "log-app", Result: audit.ResultOK, Detail: map[string]any{"version": 1}})
	rec.Record(ctx, audit.Entry{ActorID: audit.ActorPtr(alice.ID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: "log-app", Result: audit.ResultError, Detail: map[string]any{"error": "app.json 缺失"}})
	rec.Record(ctx, audit.Entry{ActorID: audit.ActorPtr(bob.ID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: "other-app", Result: audit.ResultOK, Detail: map[string]any{"version": 1}})

	// 运行日志环形缓冲：经 RingHandler 写入两条。
	ring := NewLogRing(10)
	logger := slog.New(NewRingHandler(slog.NewTextHandler(io.Discard, nil), ring))
	logger.Info("appdock 启动", "listen", "127.0.0.1:8080")
	logger.Warn("磁盘水位告警", "app", "log-app")

	srv := New(stubAuth{}, "test")
	srv.RegisterAppTools(svc)
	srv.RegisterDebugTools(svc, st, ring)

	connect := func(uid int64) *mcp.ClientSession {
		t.Helper()
		ct, stp := mcp.NewInMemoryTransports()
		if _, err := srv.mcp.Connect(WithUser(ctx, uid), stp, nil); err != nil {
			t.Fatal(err)
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "logs-client", Version: "0"}, nil)
		cs, err := client.Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs
	}
	dev := connect(alice.ID)
	root := connect(admin.ID)

	call := func(cs *mcp.ClientSession, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_logs", Arguments: args})
		if err != nil {
			t.Fatalf("协议层不应报错: %v", err)
		}
		return res
	}
	entriesOf := func(res *mcp.CallToolResult) []logEntry {
		t.Helper()
		if res.IsError {
			t.Fatalf("不应 IsError: %+v", res.Content)
		}
		b, _ := json.Marshal(res.StructuredContent)
		var out struct {
			Entries []logEntry `json:"entries"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out.Entries
	}
	errCode := func(res *mcp.CallToolResult, code string) {
		t.Helper()
		if !res.IsError {
			t.Fatalf("应 IsError(%s): %+v", code, res)
		}
		text, ok := res.Content[0].(*mcp.TextContent)
		if !ok || !strings.Contains(text.Text, code) {
			t.Fatalf("错误文本应含 %s: %+v", code, res.Content[0])
		}
	}

	// —— publish：指定本人应用，新→旧，级别映射，detail 带 app ——
	es := entriesOf(call(dev, map[string]any{"kind": "publish", "app": "log-app"}))
	if len(es) != 2 {
		t.Fatalf("log-app 应 2 条: %+v", es)
	}
	if es[0].Level != "error" || es[0].Event != "app.publish" || es[0].Detail["app"] != "log-app" {
		t.Fatalf("最新应为 error 级发布失败: %+v", es[0])
	}
	if es[1].Level != "info" || es[0].Ts < es[1].Ts {
		t.Fatalf("排序/级别不符: %+v", es)
	}

	// —— publish：省略 app 仅聚合本人应用（不含 other-app）——
	es = entriesOf(call(dev, map[string]any{"kind": "publish"}))
	if len(es) != 2 {
		t.Fatalf("本人聚合应 2 条: %+v", es)
	}
	for _, e := range es {
		if e.Detail["app"] != "log-app" {
			t.Fatalf("不应含他人应用日志: %+v", e)
		}
	}

	// —— limit 生效与越界 ——
	es = entriesOf(call(dev, map[string]any{"kind": "publish", "limit": 1}))
	if len(es) != 1 {
		t.Fatalf("limit=1 应 1 条: %+v", es)
	}
	errCode(call(dev, map[string]any{"kind": "publish", "limit": 201}), "VALIDATION")
	errCode(call(dev, map[string]any{"kind": "bogus"}), "VALIDATION")

	// —— 门禁：他人应用 / member 查 server ——
	errCode(call(dev, map[string]any{"kind": "publish", "app": "other-app"}), "FORBIDDEN_APP")
	errCode(call(dev, map[string]any{"kind": "server"}), "FORBIDDEN")

	// —— admin：server 取环形缓冲（新→旧）；publish 省略 app 可见他人应用 ——
	es = entriesOf(call(root, map[string]any{"kind": "server"}))
	if len(es) != 2 || es[0].Event != "磁盘水位告警" || es[0].Level != "warn" || es[1].Level != "info" {
		t.Fatalf("server 日志不符: %+v", es)
	}
	es = entriesOf(call(root, map[string]any{"kind": "publish", "app": "other-app"}))
	if len(es) != 1 || es[0].Detail["app"] != "other-app" {
		t.Fatalf("admin 应可查他人应用: %+v", es)
	}
}
