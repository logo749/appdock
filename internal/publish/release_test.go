package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// relZip 造合法发布包（tables 引用 todos）。
func relZip(t *testing.T, semver string) string {
	t.Helper()
	return buildZip(t, []zentry{
		{name: "app.json", body: manifestJSON("up-app", "上传应用", semver, "index.html", "", "", []string{"todos"})},
		{name: "index.html", body: []byte("<!doctype html><title>" + semver + "</title>")},
		{name: "assets/app.js", body: []byte("console.log('" + semver + "')")},
	})
}

func TestRelease(t *testing.T) {
	e := newUpEnv(t)
	ctx := context.Background()
	app, err := e.st.AppBySlug(ctx, "up-app")
	if err != nil {
		t.Fatalf("取应用: %v", err)
	}
	if _, err := e.st.Pool.Exec(ctx, `INSERT INTO platform.app_tables (app_id, table_name, columns) VALUES ($1, 'todos', '[]')`, app.ID); err != nil {
		t.Fatalf("种子表: %v", err)
	}

	// —— v1 落位 ——
	z1 := relZip(t, "1.0.0")
	res, err := e.pub.Release(ctx, app, e.alice, z1, "mcp")
	if err != nil {
		t.Fatalf("Release v1: %v", err)
	}
	if res.Version != 1 || res.Semver != "1.0.0" || res.URL != "/apps/up-app/" || res.PublishedAt == "" {
		t.Fatalf("v1 出参不符: %+v", res)
	}
	appDir := filepath.Join(e.pub.dataDir, "apps", "up-app")
	if b, err := os.ReadFile(filepath.Join(appDir, "versions", "1", "index.html")); err != nil || !bytes.Contains(b, []byte("1.0.0")) {
		t.Fatalf("versions/1 内容不符: %v", err)
	}
	if tgt, err := os.Readlink(filepath.Join(appDir, "current")); err != nil || tgt != filepath.Join("versions", "1") {
		t.Fatalf("current 软链应指 versions/1: %q %v", tgt, err)
	}
	if _, err := os.Stat(z1); !os.IsNotExist(err) {
		t.Fatalf("发布后暂存包应被消费删除")
	}
	a2, _ := e.st.AppBySlug(ctx, "up-app")
	if a2.Status != "published" || a2.CurrentVersion == nil || *a2.CurrentVersion != 1 {
		t.Fatalf("apps 状态应 published/current=1: %+v", a2)
	}

	// —— v2 落位：current 切换、旧版保留 ——
	res2, err := e.pub.Release(ctx, app, e.alice, relZip(t, "2.0.0"), "mcp")
	if err != nil || res2.Version != 2 {
		t.Fatalf("Release v2: %+v %v", res2, err)
	}
	if tgt, _ := os.Readlink(filepath.Join(appDir, "current")); tgt != filepath.Join("versions", "2") {
		t.Fatalf("current 应切 versions/2: %q", tgt)
	}
	if _, err := os.Stat(filepath.Join(appDir, "versions", "1", "index.html")); err != nil {
		t.Fatalf("旧版应保留: %v", err)
	}

	// —— 非法包：current 不变、无新版本 ——
	bad := buildZip(t, []zentry{
		{name: "app.json", body: manifestJSON("other-app", "x", "3.0.0", "index.html", "", "", nil)},
		{name: "index.html", body: []byte("x")},
	})
	if _, err := e.pub.Release(ctx, app, e.alice, bad, "mcp"); err == nil || codeOf(t, err) != "MANIFEST_APP_MISMATCH" {
		t.Fatalf("非法包应 MANIFEST_APP_MISMATCH: %v", err)
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("失败发布的暂存包也应被消费")
	}
	if tgt, _ := os.Readlink(filepath.Join(appDir, "current")); tgt != filepath.Join("versions", "2") {
		t.Fatalf("失败后 current 应仍指 versions/2: %q", tgt)
	}
	vs, _ := e.st.ListVersions(ctx, app.ID)
	if len(vs) != 2 {
		t.Fatalf("失败不应产生新版本行: %d", len(vs))
	}

	// —— 并发发布串行：版本号不冲突 ——
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := e.pub.Release(ctx, app, e.alice, relZip(t, fmt.Sprintf("3.%d.0", i)), "mcp")
			if err != nil {
				errs <- err
				return
			}
			if r.Version != 3 && r.Version != 4 {
				errs <- fmt.Errorf("并发版本号异常: %d", r.Version)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发发布: %v", err)
	}
	a3, _ := e.st.AppBySlug(ctx, "up-app")
	if a3.CurrentVersion == nil || *a3.CurrentVersion != 4 {
		t.Fatalf("并发后 current 应为 4: %+v", a3.CurrentVersion)
	}

	// —— publish_app：会话+暂存→发布；重复 NOT_FOUND ——
	tk, err := e.pub.CreateUpload(ctx, e.alice, "up-app", 2048)
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(e.pub.stagePath(tk.UploadID)), 0o755); err != nil {
		t.Fatal(err)
	}
	zb, _ := os.ReadFile(relZip(t, "5.0.0"))
	if err := os.WriteFile(e.pub.stagePath(tk.UploadID), zb, 0o644); err != nil {
		t.Fatal(err)
	}
	res5, err := e.pub.Publish(ctx, e.alice, "up-app", tk.UploadID)
	if err != nil || res5.Version != 5 || res5.Semver != "5.0.0" {
		t.Fatalf("Publish: %+v %v", res5, err)
	}
	if _, err := e.pub.Publish(ctx, e.alice, "up-app", tk.UploadID); err == nil || codeOf(t, err) != "NOT_FOUND" {
		t.Fatalf("重复 publish 应 NOT_FOUND: %v", err)
	}
	if _, err := e.pub.Publish(ctx, e.alice, "up-app", "00000000-0000-4000-8000-000000000000"); err == nil || codeOf(t, err) != "NOT_FOUND" {
		t.Fatalf("未知 upload 应 NOT_FOUND: %v", err)
	}
	if _, err := e.pub.Publish(ctx, e.bob, "up-app", tk.UploadID); err == nil || codeOf(t, err) != "FORBIDDEN_APP" {
		t.Fatalf("非 owner publish 应 FORBIDDEN_APP: %v", err)
	}

	// —— Versions 列表与 REST ——
	infos, err := e.pub.Versions(ctx, e.alice, "up-app")
	if err != nil || len(infos) != 5 {
		t.Fatalf("Versions: %d %v", len(infos), err)
	}
	if infos[0].Version != 5 || !infos[0].IsCurrent || infos[1].IsCurrent {
		t.Fatalf("is_current/排序不符: %+v", infos[:2])
	}
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/apps/up-app/versions", nil)
	req.Header.Set("Authorization", "Bearer "+e.token(t, e.alice))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("REST versions 应 200: %v %d", err, resp.StatusCode)
	}
	var body struct {
		Versions []VersionInfo `json:"versions"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if len(body.Versions) != 5 {
		t.Fatalf("REST versions 数量: %d", len(body.Versions))
	}
	req2, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/apps/up-app/versions", nil)
	req2.Header.Set("Authorization", "Bearer "+e.token(t, e.bob))
	resp2, _ := http.DefaultClient.Do(req2)
	if resp2.StatusCode != 403 {
		t.Fatalf("他人 versions 应 403: %d", resp2.StatusCode)
	}
	resp2.Body.Close()
	resp3, _ := http.Get(e.srv.URL + "/api/apps/up-app/versions")
	if resp3.StatusCode != 401 {
		t.Fatalf("匿名 versions 应 401: %d", resp3.StatusCode)
	}
	resp3.Body.Close()

	// —— multipart 挂接 release 后同步发布（web 通道）——
	e.pub.SetReleaser(e.pub.Release)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("app", "up-app")
	fw, _ := mw.CreateFormFile("file", "dist.zip")
	zb6, _ := os.ReadFile(relZip(t, "6.0.0"))
	_, _ = fw.Write(zb6)
	mw.Close()
	req4, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/uploads", &buf)
	req4.Header.Set("Content-Type", mw.FormDataContentType())
	req4.Header.Set("Authorization", "Bearer "+e.token(t, e.alice))
	resp4, err := http.DefaultClient.Do(req4)
	if err != nil || resp4.StatusCode != 201 {
		t.Fatalf("multipart 发布应 201: %v %d", err, resp4.StatusCode)
	}
	var rr ReleaseResult
	_ = json.NewDecoder(resp4.Body).Decode(&rr)
	resp4.Body.Close()
	if rr.Version != 6 || rr.URL != "/apps/up-app/" {
		t.Fatalf("multipart 出参: %+v", rr)
	}
	v6, err := e.st.VersionByNumber(ctx, app.ID, 6)
	if err != nil || v6.Channel != "web" {
		t.Fatalf("web 通道标记: %+v %v", v6, err)
	}
	if tgt, _ := os.Readlink(filepath.Join(appDir, "current")); tgt != filepath.Join("versions", "6") {
		t.Fatalf("multipart 后 current 应指 versions/6: %q", tgt)
	}
}
