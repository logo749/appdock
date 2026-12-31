// T027 集成测试：下架/重新上架（US6）+ 审计查询 REST（真实 PG + 真实路由）。
// 运行：APPDOCK_TEST_DSN=... go test ./internal/apps -run TestUnpublish -v
package apps_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/logo749/appdock/internal/store"
)

// publishDirect 以存储层直置 published+current（不经发布引擎，聚焦状态机与可见性）。
func publishDirect(t *testing.T, e *appEnv, appID, owner int64) {
	t.Helper()
	_, err := e.st.PublishVersion(context.Background(), store.AppVersion{
		AppID: appID, Version: 1, Semver: "1.0.0", Channel: "mcp",
		Manifest: json.RawMessage(`{}`), DirPath: t.TempDir(), CreatedBy: owner,
	}, "published")
	if err != nil {
		t.Fatalf("直置发布态: %v", err)
	}
}

func TestUnpublish(t *testing.T) {
	e := newAppEnv(t)
	ctx := context.Background()

	// —— 准备：alice 的 shop-app（published v1 + todos 表元数据）——
	shop, err := e.svc.Create(ctx, e.alice, "shop-app", "商店应用", "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	publishDirect(t, e, shop.ID, e.alice)
	if _, err := e.st.Pool.Exec(ctx, `INSERT INTO platform.app_tables (app_id, table_name, columns) VALUES ($1, 'todos', '[]')`, shop.ID); err != nil {
		t.Fatalf("种子表: %v", err)
	}

	// —— 他人下架拒绝；owner 下架成功 ——
	if _, err := e.svc.Unpublish(ctx, e.bob, "shop-app"); err == nil || errCode(t, err) != "FORBIDDEN_APP" {
		t.Fatalf("他人下架应 FORBIDDEN_APP: %v", err)
	}
	a, err := e.svc.Unpublish(ctx, e.alice, "shop-app")
	if err != nil || a.Status != "unpublished" {
		t.Fatalf("Unpublish: %+v %v", a, err)
	}
	// 数据保留：表元数据与版本记录不动，current 不变
	var n int
	if err := e.st.Pool.QueryRow(ctx, `SELECT count(*) FROM platform.app_tables WHERE app_id=$1`, shop.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("下架后表元数据应保留: %d %v", n, err)
	}
	vs, _ := e.st.ListVersions(ctx, shop.ID)
	if len(vs) != 1 {
		t.Fatalf("下架后版本应保留: %d", len(vs))
	}
	a2, _ := e.st.AppBySlug(ctx, "shop-app")
	if a2.CurrentVersion == nil || *a2.CurrentVersion != 1 {
		t.Fatalf("下架不应动 current: %+v", a2.CurrentVersion)
	}
	// 可见性：bob 视同不存在、列表不含；owner/admin 仍可见
	if _, err := e.svc.Get(ctx, e.bob, "shop-app"); err == nil || errCode(t, err) != "NOT_FOUND" {
		t.Fatalf("下架后他人 Get 应 NOT_FOUND: %v", err)
	}
	bobList, _ := e.svc.ListVisible(ctx, e.bob)
	for _, x := range bobList {
		if x.Slug == "shop-app" {
			t.Fatalf("下架后 bob 列表不应含 shop-app")
		}
	}
	aliceList, _ := e.svc.ListVisible(ctx, e.alice)
	found := false
	for _, x := range aliceList {
		if x.Slug == "shop-app" && x.Status == "unpublished" {
			found = true
		}
	}
	if !found {
		t.Fatalf("owner 列表应含本人 unpublished 应用")
	}
	adminList, _ := e.svc.ListVisible(ctx, e.admin)
	if len(adminList) < 1 {
		t.Fatalf("admin 应可见全部应用")
	}

	// —— 状态机：重复下架/草稿下架/草稿上架/已上架再上架 均 VALIDATION ——
	if _, err := e.svc.Unpublish(ctx, e.alice, "shop-app"); err == nil || errCode(t, err) != "VALIDATION" {
		t.Fatalf("重复下架应 VALIDATION: %v", err)
	}
	draft, _ := e.svc.Create(ctx, e.alice, "draft-app", "草稿", "")
	if _, err := e.svc.Unpublish(ctx, e.alice, "draft-app"); err == nil || errCode(t, err) != "VALIDATION" {
		t.Fatalf("草稿下架应 VALIDATION: %v", err)
	}
	if _, err := e.svc.Republish(ctx, e.alice, "draft-app"); err == nil || errCode(t, err) != "VALIDATION" {
		t.Fatalf("草稿上架应 VALIDATION: %v", err)
	}
	_ = draft

	// —— 重新上架：全员恢复可见 ——
	a3, err := e.svc.Republish(ctx, e.alice, "shop-app")
	if err != nil || a3.Status != "published" {
		t.Fatalf("Republish: %+v %v", a3, err)
	}
	if _, err := e.svc.Get(ctx, e.bob, "shop-app"); err != nil {
		t.Fatalf("重新上架后他人应可见: %v", err)
	}
	if _, err := e.svc.Republish(ctx, e.alice, "shop-app"); err == nil || errCode(t, err) != "VALIDATION" {
		t.Fatalf("已上架再上架应 VALIDATION: %v", err)
	}

	// —— admin 可下架他人应用 ——
	bobApp, _ := e.svc.Create(ctx, e.bob, "bob-app", "鲍勃应用", "")
	publishDirect(t, e, bobApp.ID, e.bob)
	if a, err := e.svc.Unpublish(ctx, e.admin, "bob-app"); err != nil || a.Status != "unpublished" {
		t.Fatalf("admin 下架他人应用: %+v %v", a, err)
	}

	// —— REST：unpublish/publish 门禁与出参 ——
	rest, _ := e.svc.Create(ctx, e.alice, "rest-app", "REST应用", "")
	publishDirect(t, e, rest.ID, e.alice)
	if status, _ := e.do(t, "POST", "/api/apps/rest-app/unpublish", e.token(t, e.bob), nil); status != 403 {
		t.Fatalf("他人 REST 下架应 403: %d", status)
	}
	if status, _ := e.do(t, "POST", "/api/apps/rest-app/unpublish", "", nil); status != 401 {
		t.Fatalf("匿名 REST 下架应 401: %d", status)
	}
	status, body := e.do(t, "POST", "/api/apps/rest-app/unpublish", e.token(t, e.alice), nil)
	if status != 200 || body["status"] != "unpublished" || body["owner_name"] != "alice" {
		t.Fatalf("REST unpublish 出参: %d %v", status, body)
	}
	status, body = e.do(t, "POST", "/api/apps/rest-app/publish", e.token(t, e.alice), nil)
	if status != 200 || body["status"] != "published" {
		t.Fatalf("REST publish 出参: %d %v", status, body)
	}
	if status, _ := e.do(t, "POST", "/api/apps/no-such-app/unpublish", e.token(t, e.alice), nil); status != 404 {
		t.Fatalf("不存在应用应 404: %d", status)
	}

	// —— 审计 REST：admin 门禁 + action/actor 过滤 + 分页 + actor_name ——
	if status, _ := e.do(t, "GET", "/api/audit", e.token(t, e.bob), nil); status != 403 {
		t.Fatalf("member 审计应 403: %d", status)
	}
	if status, _ := e.do(t, "GET", "/api/audit", "", nil); status != 401 {
		t.Fatalf("匿名审计应 401: %d", status)
	}
	status, body = e.do(t, "GET", "/api/audit", e.token(t, e.admin), nil)
	if status != 200 || body["total"].(float64) < 1 {
		t.Fatalf("admin 审计应 200 且非空: %d %v", status, body)
	}
	items := body["items"].([]any)
	first := items[0].(map[string]any)
	if first["action"] == nil || first["created_at"] == nil || first["actor_name"] == nil {
		t.Fatalf("审计条目字段不全: %v", first)
	}
	status, body = e.do(t, "GET", "/api/audit?action=app.unpublish", e.token(t, e.admin), nil)
	if status != 200 || body["total"].(float64) < 2 {
		t.Fatalf("action 过滤应含 alice+admin 两次下架: %d %v", status, body)
	}
	for _, it := range body["items"].([]any) {
		if it.(map[string]any)["action"] != "app.unpublish" {
			t.Fatalf("action 过滤失效: %v", it)
		}
	}
	status, body = e.do(t, "GET", "/api/audit?action=app.republish&actor=alice", e.token(t, e.admin), nil)
	if status != 200 || body["total"].(float64) != 2 {
		t.Fatalf("actor+action 过滤应恰 2 条（shop-app + REST rest-app）: %d %v", status, body)
	}
	for _, it := range body["items"].([]any) {
		if it.(map[string]any)["actor_name"] != "alice" {
			t.Fatalf("actor_name 应为 alice: %v", it)
		}
	}
	status, body = e.do(t, "GET", "/api/audit?actor=ghost-user", e.token(t, e.admin), nil)
	if status != 200 || body["total"].(float64) != 0 {
		t.Fatalf("未知 actor 应空结果: %d %v", status, body)
	}
	if status, _ := e.do(t, "GET", "/api/audit?page=0", e.token(t, e.admin), nil); status != 400 {
		t.Fatalf("page=0 应 400: %d", status)
	}

	// —— 审计落库计数：unpublish ok×3（alice shop/admin bob-app/REST rest-app）、republish ok×2 ——
	var unpub, repub int
	if err := e.st.Pool.QueryRow(ctx, `SELECT count(*) FROM platform.audit_logs WHERE action='app.unpublish' AND result='ok'`).Scan(&unpub); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Pool.QueryRow(ctx, `SELECT count(*) FROM platform.audit_logs WHERE action='app.republish' AND result='ok'`).Scan(&repub); err != nil {
		t.Fatal(err)
	}
	if unpub != 3 || repub != 2 {
		t.Fatalf("审计计数不符: unpublish=%d republish=%d", unpub, repub)
	}
}
