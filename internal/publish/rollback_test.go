package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRollback T026：回滚软链+DB+审计、门禁、REST 契约（v1→v2→回滚 v1，US5）。
func TestRollback(t *testing.T) {
	e := newUpEnv(t)
	ctx := context.Background()
	app, err := e.st.AppBySlug(ctx, "up-app")
	if err != nil {
		t.Fatalf("取应用: %v", err)
	}
	if _, err := e.st.Pool.Exec(ctx, `INSERT INTO platform.app_tables (app_id, table_name, columns) VALUES ($1, 'todos', '[]')`, app.ID); err != nil {
		t.Fatalf("种子表: %v", err)
	}
	appDir := filepath.Join(e.pub.dataDir, "apps", "up-app")
	if _, err := e.pub.Release(ctx, app, e.alice, relZip(t, "1.0.0"), "mcp"); err != nil {
		t.Fatalf("Release v1: %v", err)
	}
	if _, err := e.pub.Release(ctx, app, e.alice, relZip(t, "2.0.0"), "mcp"); err != nil {
		t.Fatalf("Release v2: %v", err)
	}

	// —— 回滚 v1：软链/DB/状态 ——
	res, err := e.pub.Rollback(ctx, e.alice, "up-app", 1)
	if err != nil || res.CurrentVersion != 1 {
		t.Fatalf("Rollback v1: %+v %v", res, err)
	}
	if tgt, err := os.Readlink(filepath.Join(appDir, "current")); err != nil || tgt != filepath.Join("versions", "1") {
		t.Fatalf("current 软链应指 versions/1: %q %v", tgt, err)
	}
	a2, _ := e.st.AppBySlug(ctx, "up-app")
	if a2.CurrentVersion == nil || *a2.CurrentVersion != 1 || a2.Status != "published" {
		t.Fatalf("回滚后 DB current=1 且 status 不变: %+v", a2)
	}
	// 幂等：再回滚当前版本仍成功
	if res, err := e.pub.Rollback(ctx, e.alice, "up-app", 1); err != nil || res.CurrentVersion != 1 {
		t.Fatalf("幂等回滚: %+v %v", res, err)
	}

	// —— 不存在版本 / 他人应用 ——
	if _, err := e.pub.Rollback(ctx, e.alice, "up-app", 99); err == nil || codeOf(t, err) != "NOT_FOUND" {
		t.Fatalf("不存在版本应 NOT_FOUND: %v", err)
	}
	if _, err := e.pub.Rollback(ctx, e.bob, "up-app", 2); err == nil || codeOf(t, err) != "FORBIDDEN_APP" {
		t.Fatalf("他人回滚应 FORBIDDEN_APP: %v", err)
	}

	// —— REST 契约：200 {current_version} / 403 / 401 / 400 ——
	doRollback := func(token, body string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/apps/up-app/rollback", strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if status, body := doRollback(e.token(t, e.alice), `{"version":2}`); status != 200 || body["current_version"] != float64(2) {
		t.Fatalf("REST rollback 应 200 {current_version:2}: %d %v", status, body)
	}
	if tgt, _ := os.Readlink(filepath.Join(appDir, "current")); tgt != filepath.Join("versions", "2") {
		t.Fatalf("REST 回滚后软链应指 versions/2: %q", tgt)
	}
	if status, _ := doRollback(e.token(t, e.bob), `{"version":1}`); status != 403 {
		t.Fatalf("他人 REST 回滚应 403: %d", status)
	}
	if status, _ := doRollback("", `{"version":1}`); status != 401 {
		t.Fatalf("匿名 REST 回滚应 401: %d", status)
	}
	if status, body := doRollback(e.token(t, e.alice), `{"version":0}`); status != 400 {
		t.Fatalf("非法 version 应 400: %d %v", status, body)
	}
	if status, _ := doRollback(e.token(t, e.alice), `{"version":99}`); status != 404 {
		t.Fatalf("不存在版本 REST 应 404: %d", status)
	}

	// —— 审计：app.rollback ok×3（v1、幂等、REST v2），denied 他人拒绝 ——
	var okCount, denied int
	if err := e.st.Pool.QueryRow(ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='app.rollback' AND result='ok' AND object_id='up-app'`).Scan(&okCount); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Pool.QueryRow(ctx,
		`SELECT count(*) FROM platform.audit_logs WHERE action='auth.admin_denied' AND object_id='up-app'`).Scan(&denied); err != nil {
		t.Fatal(err)
	}
	if okCount != 3 || denied < 1 {
		t.Fatalf("审计计数不符: rollback ok=%d denied=%d", okCount, denied)
	}
}

// TestGC T026：保留最近 10 版，current/最新版永不删；被 GC 版本回滚 NOT_FOUND。
func TestGC(t *testing.T) {
	e := newUpEnv(t)
	ctx := context.Background()
	app, err := e.st.AppBySlug(ctx, "up-app")
	if err != nil {
		t.Fatalf("取应用: %v", err)
	}
	if _, err := e.st.Pool.Exec(ctx, `INSERT INTO platform.app_tables (app_id, table_name, columns) VALUES ($1, 'todos', '[]')`, app.ID); err != nil {
		t.Fatalf("种子表: %v", err)
	}
	appDir := filepath.Join(e.pub.dataDir, "apps", "up-app")

	// 连续发布 12 版 → 仅保留 3..12（10 版），1/2 目录与记录均清理
	for i := 1; i <= 12; i++ {
		if _, err := e.pub.Release(ctx, app, e.alice, relZip(t, fmt.Sprintf("1.%d.0", i)), "mcp"); err != nil {
			t.Fatalf("Release v%d: %v", i, err)
		}
	}
	vs, _ := e.st.ListVersions(ctx, app.ID)
	if len(vs) != 10 || vs[0].Version != 12 || vs[9].Version != 3 {
		t.Fatalf("GC 后应保留 3..12 共 10 版: %d 条", len(vs))
	}
	for _, n := range []int{1, 2} {
		if _, err := os.Stat(filepath.Join(appDir, "versions", fmt.Sprint(n))); !os.IsNotExist(err) {
			t.Fatalf("versions/%d 目录应被 GC 删除", n)
		}
	}
	if _, err := os.Stat(filepath.Join(appDir, "versions", "3", "index.html")); err != nil {
		t.Fatalf("保留版目录应存在: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "versions", "12", "index.html")); err != nil {
		t.Fatalf("最新版目录应存在: %v", err)
	}

	// 被 GC 版本回滚 → NOT_FOUND；最旧保留版可回滚
	if _, err := e.pub.Rollback(ctx, e.alice, "up-app", 1); err == nil || codeOf(t, err) != "NOT_FOUND" {
		t.Fatalf("已 GC 版本回滚应 NOT_FOUND: %v", err)
	}
	if res, err := e.pub.Rollback(ctx, e.alice, "up-app", 3); err != nil || res.CurrentVersion != 3 {
		t.Fatalf("回滚到最旧保留版: %+v %v", res, err)
	}
	if tgt, _ := os.Readlink(filepath.Join(appDir, "current")); tgt != filepath.Join("versions", "3") {
		t.Fatalf("回滚后软链应指 versions/3: %q", tgt)
	}
	// current 为旧版时 GC 不删 current（直接触发一次 GC 验证护栏）
	e.pub.gcVersions(ctx, app, 3)
	if _, err := e.st.VersionByNumber(ctx, app.ID, 3); err != nil {
		t.Fatalf("current 版本永不被 GC: %v", err)
	}

	// 再发布 v13：current 切 13，旧 current=3 不再受保护 → 保留 4..13
	if _, err := e.pub.Release(ctx, app, e.alice, relZip(t, "1.13.0"), "mcp"); err != nil {
		t.Fatalf("Release v13: %v", err)
	}
	vs2, _ := e.st.ListVersions(ctx, app.ID)
	if len(vs2) != 10 || vs2[0].Version != 13 || vs2[9].Version != 4 {
		t.Fatalf("v13 后应保留 4..13 共 10 版: %d 条", len(vs2))
	}
	if _, err := e.st.VersionByNumber(ctx, app.ID, 3); err == nil {
		t.Fatalf("v3 不再是 current/最新，应被 GC")
	}
	if b, err := os.ReadFile(filepath.Join(appDir, "current", "index.html")); err != nil || !bytes.Contains(b, []byte("1.13.0")) {
		t.Fatalf("current 内容应为 v13: %v", err)
	}
}
