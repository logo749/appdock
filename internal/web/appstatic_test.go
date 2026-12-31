package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/logo749/appdock/internal/config"
)

// setupStatic 构造两版本产物 + current 软链（模拟 T021 落位布局），无需数据库。
func setupStatic(t *testing.T) (string, *Router) {
	t.Helper()
	dir := t.TempDir()
	appDir := filepath.Join(dir, "apps", "demo")
	v1 := filepath.Join(appDir, "versions", "1")
	v2 := filepath.Join(appDir, "versions", "2")
	for _, d := range []string{v1, v2, filepath.Join(v1, "assets")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(v1, "app.json"), `{"name":"demo","displayName":"演示","version":"1.0.0","entry":"index.html"}`)
	write(filepath.Join(v1, "index.html"), "<html>v1</html>")
	write(filepath.Join(v1, "assets", "app-abc123.js"), "console.log(1)")
	write(filepath.Join(v2, "app.json"), `{"name":"demo","displayName":"演示","version":"2.0.0","entry":"main.html"}`)
	write(filepath.Join(v2, "main.html"), "<html>v2-main</html>")
	write(filepath.Join(v2, "index.html"), "<html>v2-index</html>")
	write(filepath.Join(dir, "secret.txt"), "TOP-SECRET")
	if err := os.Symlink(filepath.Join("versions", "1"), filepath.Join(appDir, "current")); err != nil {
		t.Fatal(err)
	}
	rt := NewRouter(Deps{Config: &config.Config{DataDir: dir, PostgRESTURL: "http://127.0.0.1:1"}})
	return dir, rt
}

func staticReq(rt http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	rt.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

// TestAppStatic 覆盖 T022 完成标准：发布后可访问、缓存策略、404/目录/非法 slug。
func TestAppStatic(t *testing.T) {
	_, rt := setupStatic(t)

	// 根路径 → entry（index.html），HTML no-cache。
	rec := staticReq(rt, "/apps/demo/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "v1") {
		t.Fatalf("根路径应返回 v1 入口，got %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("HTML 应 no-cache，got %q", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type 应为 text/html，got %q", ct)
	}

	// 无尾斜杠 → 301 补斜杠。
	rec = staticReq(rt, "/apps/demo")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/apps/demo/" {
		t.Fatalf("应 301 到 /apps/demo/，got %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// 指纹资源长缓存 immutable。
	rec = staticReq(rt, "/apps/demo/assets/app-abc123.js")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log(1)") {
		t.Fatalf("资源应 200，got %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("assets 应长缓存，got %q", cc)
	}

	// 缺失文件 / 未知应用 / 非法 slug / 目录列举 → 404。
	for _, p := range []string{"/apps/demo/nope.js", "/apps/unknown/", "/apps/DEMO/", "/apps/demo/assets/"} {
		if rec = staticReq(rt, p); rec.Code != http.StatusNotFound {
			t.Fatalf("%s 应 404，got %d", p, rec.Code)
		}
	}
}

// TestAppStaticSwitch 回滚/发布切换软链后即时生效（同进程不重启）；current 缺失 404。
func TestAppStaticSwitch(t *testing.T) {
	dir, rt := setupStatic(t)
	appDir := filepath.Join(dir, "apps", "demo")
	link := filepath.Join(appDir, "current")

	// 切到 v2（entry=main.html，验证自定义入口）。
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("versions", "2"), link); err != nil {
		t.Fatal(err)
	}
	rec := staticReq(rt, "/apps/demo/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "v2-main") {
		t.Fatalf("切换后应返回 v2 自定义入口，got %d %q", rec.Code, rec.Body.String())
	}
	// v1 的指纹资源在 v2 不存在 → 404（版本内容隔离）。
	if rec = staticReq(rt, "/apps/demo/assets/app-abc123.js"); rec.Code != http.StatusNotFound {
		t.Fatalf("v2 无该资源应 404，got %d", rec.Code)
	}

	// current 缺失（未发布/被移除）→ 404。
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if rec = staticReq(rt, "/apps/demo/"); rec.Code != http.StatusNotFound {
		t.Fatalf("无 current 应 404，got %d", rec.Code)
	}
}

// TestAppStaticTraversal 路径穿越与软链逃逸全部拒绝，不泄露版本目录外文件。
func TestAppStaticTraversal(t *testing.T) {
	dir, rt := setupStatic(t)

	// 经 ServeMux：编码穿越被路径清洗重定向，最终不泄露 secret。
	rec := staticReq(rt, "/apps/demo/%2e%2e/secret.txt")
	if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "TOP-SECRET") {
		t.Fatal("编码穿越泄露了版本目录外文件")
	}
	if rec.Code == http.StatusMovedPermanently || rec.Code == http.StatusTemporaryRedirect {
		loc := rec.Header().Get("Location")
		rec2 := staticReq(rt, loc)
		if strings.Contains(rec2.Body.String(), "TOP-SECRET") {
			t.Fatal("重定向后仍泄露 secret")
		}
	}

	// 直连 handler（绕过 mux 清洗）：原始 .. 路径显式 400。
	h := appStatic(dir)
	for _, p := range []string{"/apps/demo/../secret.txt", "/apps/demo/a/../../secret.txt", "/apps/demo/..%5csecret.txt"} {
		req := httptest.NewRequest(http.MethodGet, "/apps/demo/", nil)
		req.URL.Path = strings.ReplaceAll(p, "%5c", "\\")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("原始穿越路径 %q 应 400，got %d", p, rec.Code)
		}
	}

	// 软链逃逸兜底：版本目录内指向外部的软链 → 404。
	evil := filepath.Join(dir, "apps", "demo", "versions", "1", "evil.html")
	if err := os.Symlink(filepath.Join(dir, "secret.txt"), evil); err != nil {
		t.Fatal(err)
	}
	rec = staticReq(rt, "/apps/demo/evil.html")
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "TOP-SECRET") {
		t.Fatalf("软链逃逸应 404，got %d %q", rec.Code, rec.Body.String())
	}
}
