// T011 审计测试：Recorder 容错单测 + 真实 PG 落库/查询集成。
package audit_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
)

type failWriter struct{}

func (failWriter) Write(context.Context, audit.Entry) error { return errors.New("db down") }

type captureWriter struct{ entries []audit.Entry }

func (c *captureWriter) Write(_ context.Context, e audit.Entry) error {
	c.entries = append(c.entries, e)
	return nil
}

// 写入失败不 panic、不阻断（仅记日志）；nil 接收者/Writer 安全。
func TestRecorderResilience(t *testing.T) {
	audit.NewRecorder(failWriter{}).Record(context.Background(), audit.Entry{Action: audit.ActionLogin, Result: audit.ResultOK})
	var nilRec *audit.Recorder
	nilRec.Record(context.Background(), audit.Entry{})
	audit.NewRecorder(nil).Record(context.Background(), audit.Entry{})

	c := &captureWriter{}
	audit.NewRecorder(c).Record(context.Background(), audit.Entry{Action: audit.ActionLogin, ObjectType: "user", ObjectID: "alice", Result: audit.ResultOK})
	if len(c.entries) != 1 || c.entries[0].ObjectID != "alice" {
		t.Fatalf("透传失败: %+v", c.entries)
	}
}

// 集成：Write→ListAudit 往返、action/actor 过滤、分页与 JSONB detail。
func TestAuditStoreRoundtrip(t *testing.T) {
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
	if _, err := st.Pool.Exec(ctx, `TRUNCATE platform.audit_logs RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}

	rec := audit.NewRecorder(st)
	rec.Record(ctx, audit.Entry{ActorID: audit.ActorPtr(7), Action: audit.ActionPublish, ObjectType: "app", ObjectID: "demo", Result: audit.ResultOK, Detail: map[string]any{"version": 2}})
	rec.Record(ctx, audit.Entry{Action: audit.ActionLogin, ObjectType: "user", ObjectID: "ghost", Result: audit.ResultDenied})
	rec.Record(ctx, audit.Entry{ActorID: audit.ActorPtr(7), Action: audit.ActionRollback, ObjectType: "app", ObjectID: "demo", Result: audit.ResultOK})

	// action 过滤 + detail 往返
	recs, total, err := st.ListAudit(ctx, audit.ActionPublish, nil, 1, 10)
	if err != nil || total != 1 {
		t.Fatalf("publish 过滤失败: total=%d err=%v", total, err)
	}
	if recs[0].Detail["version"].(float64) != 2 || recs[0].ActorID == nil || *recs[0].ActorID != 7 {
		t.Fatalf("detail/actor 往返失败: %+v", recs[0])
	}
	// actor 过滤
	_, total, err = st.ListAudit(ctx, "", audit.ActorPtr(7), 1, 10)
	if err != nil || total != 2 {
		t.Fatalf("actor 过滤失败: total=%d err=%v", total, err)
	}
	// 无 actor（未认证登录失败）
	recs, total, err = st.ListAudit(ctx, audit.ActionLogin, nil, 1, 10)
	if err != nil || total != 1 || recs[0].ActorID != nil {
		t.Fatalf("匿名审计失败: total=%d err=%v", total, err)
	}
	// 分页：全量 3 条，page_size=2 → 第一页 2 条（按 id 倒序，最新在前）
	recs, total, err = st.ListAudit(ctx, "", nil, 1, 2)
	if err != nil || total != 3 || len(recs) != 2 || recs[0].Action != audit.ActionRollback {
		t.Fatalf("分页失败: total=%d len=%d err=%v", total, len(recs), err)
	}
}
