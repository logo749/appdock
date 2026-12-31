// T028 磁盘水位测试：纯函数阈值 + Statfs 实测 + 发布明示告警（真实 PG）。
// 运行：APPDOCK_TEST_DSN=... go test ./internal/publish -run TestDisk -v
package publish

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDisk(t *testing.T) {
	// 阈值纯函数：低于阈值/不可测不告警，达到阈值告警。
	if diskWarning(50, 90) != "" {
		t.Fatal("50% 不应告警")
	}
	if diskWarning(-1, 90) != "" {
		t.Fatal("不可测(-1)不应告警")
	}
	if diskWarning(95, 90) == "" {
		t.Fatal("95% 应告警")
	}
	if diskWarning(90, 90) == "" {
		t.Fatal("恰好阈值应告警")
	}
	// Statfs 实测：已存在目录与未创建目录（向上取祖先）均应可测。
	pct := DiskUsagePct(t.TempDir())
	if pct < 0 || pct >= 100 {
		t.Fatalf("使用率应在 [0,100): %v", pct)
	}
	pct2 := DiskUsagePct(filepath.Join(t.TempDir(), "not-exist", "sub"))
	if pct2 < 0 || pct2 >= 100 {
		t.Fatalf("未创建目录应回退祖先可测: %v", pct2)
	}
}

// TestDiskWarningOnRelease 发布明示告警：阈值不可达时无告警；阈值强制触发时
// ReleaseResult.disk_warning 非空且落审计 detail（发布仍成功，不静默失败）。
func TestDiskWarningOnRelease(t *testing.T) {
	e := newUpEnv(t)
	ctx := context.Background()
	app, err := e.st.AppBySlug(ctx, "up-app")
	if err != nil {
		t.Fatalf("取应用: %v", err)
	}
	if _, err := e.st.Pool.Exec(ctx, `INSERT INTO platform.app_tables (app_id, table_name, columns) VALUES ($1, 'todos', '[]')`, app.ID); err != nil {
		t.Fatalf("种子表: %v", err)
	}

	// 阈值 101%：任何真实水位都不触发。
	e.pub.warnPct = 101
	res, err := e.pub.Release(ctx, app, e.alice, relZip(t, "1.0.0"), "mcp")
	if err != nil {
		t.Fatalf("发布 v1: %v", err)
	}
	if res.DiskWarning != "" {
		t.Fatalf("阈值 101%% 不应告警: %s", res.DiskWarning)
	}

	// 阈值 0%：强制触发，发布成功但明示告警。
	e.pub.warnPct = 0
	res2, err := e.pub.Release(ctx, app, e.alice, relZip(t, "1.0.1"), "mcp")
	if err != nil {
		t.Fatalf("发布 v2 应成功（告警不失败）: %v", err)
	}
	if res2.Version != 2 || res2.DiskWarning == "" {
		t.Fatalf("应发布成功且带告警: %+v", res2)
	}

	// 告警落审计：get_logs publish 数据源可见。
	recs, err := e.st.ListAppAudit(ctx, []string{"up-app"}, 10)
	if err != nil {
		t.Fatalf("查应用日志: %v", err)
	}
	found := false
	for _, r := range recs {
		if r.Action == "app.publish" && r.Detail["disk_warning"] != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("审计应含 disk_warning 记录: %+v", recs)
	}
}
