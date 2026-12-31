package publish

import (
	"archive/zip"
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/store"
)

type zentry struct {
	name string
	body []byte
	mode os.FileMode // 0=常规；fs.ModeSymlink 造软链条目
}

// buildZip 造测试 zip；name 原样写入（可含 ../ 等危险路径）。
func buildZip(t *testing.T, entries []zentry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dist.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatalf("zip header: %v", err)
		}
		if _, err := w.Write(e.body); err != nil {
			t.Fatalf("zip write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip: %v", err)
	}
	return p
}

func manifestJSON(name, display, version, entry, desc, icon string, tables []string) []byte {
	tj := "[]"
	if len(tables) > 0 {
		tj = `["` + strings.Join(tables, `","`) + `"]`
	}
	return []byte(`{"name":"` + name + `","displayName":"` + display + `","version":"` + version +
		`","entry":"` + entry + `","description":"` + desc + `","icon":"` + icon + `","tables":` + tj + `}`)
}

func validEntries() []zentry {
	return []zentry{
		{name: "app.json", body: manifestJSON("v-app", "校验应用", "1.0.0", "index.html", "示例", "", []string{"todos"})},
		{name: "index.html", body: []byte("<!doctype html><title>v</title>")},
		{name: "assets/app.js", body: []byte("console.log(1)")},
	}
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	ae, ok := err.(*apps.Error)
	if !ok {
		t.Fatalf("错误应为 *apps.Error: %v", err)
	}
	return ae.Code
}

func TestValidate(t *testing.T) {
	app := store.App{Slug: "v-app", ID: 1}
	owned := []string{"todos", "notes"}

	// 合法最小包 / 全字段包（icon+tables）
	if _, err := ValidateZip(buildZip(t, validEntries()), app, owned); err != nil {
		t.Fatalf("合法包应通过: %v", err)
	}
	full := []zentry{
		{name: "app.json", body: manifestJSON("v-app", "全字段", "2.1.0-beta.1", "main.html", strings.Repeat("描", 200), "icon.svg", owned)},
		{name: "main.html", body: []byte("<html></html>")},
		{name: "icon.svg", body: []byte("<svg/>")},
	}
	if _, err := ValidateZip(buildZip(t, full), app, owned); err != nil {
		t.Fatalf("全字段合法包应通过: %v", err)
	}

	cases := []struct {
		label   string
		entries []zentry
		owned   []string
		code    string
	}{
		{"缺 app.json", []zentry{{name: "index.html", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"非法 JSON", []zentry{{name: "app.json", body: []byte("{bad")}, {name: "index.html", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"name 不匹配", []zentry{
			{name: "app.json", body: manifestJSON("other-app", "x", "1.0.0", "index.html", "", "", nil)},
			{name: "index.html", body: []byte("x")}}, owned, "MANIFEST_APP_MISMATCH"},
		{"displayName 缺失", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "", "1.0.0", "index.html", "", "", nil)},
			{name: "index.html", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"displayName 超 40", []zentry{
			{name: "app.json", body: manifestJSON("v-app", strings.Repeat("名", 41), "1.0.0", "index.html", "", "", nil)},
			{name: "index.html", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"semver 非法", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0", "index.html", "", "", nil)},
			{name: "index.html", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"entry 缺文件", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0.0", "index.html", "", "", nil)}}, owned, "ENTRY_MISSING"},
		{"entry 非 html", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0.0", "main.js", "", "", nil)},
			{name: "main.js", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"description 超 200", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0.0", "index.html", strings.Repeat("d", 201), "", nil)},
			{name: "index.html", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"icon 缺文件", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0.0", "index.html", "", "icon.png", nil)},
			{name: "index.html", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"icon 类型非法", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0.0", "index.html", "", "icon.jpg", nil)},
			{name: "index.html", body: []byte("x")}, {name: "icon.jpg", body: []byte("x")}}, owned, "MANIFEST_INVALID"},
		{"icon 超 100KB", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0.0", "index.html", "", "icon.png", nil)},
			{name: "index.html", body: []byte("x")}, {name: "icon.png", body: bytes.Repeat([]byte("i"), 100*1024+1)}}, owned, "MANIFEST_INVALID"},
		{"tables 非本应用", []zentry{
			{name: "app.json", body: manifestJSON("v-app", "x", "1.0.0", "index.html", "", "", []string{"todos", "alien"})},
			{name: "index.html", body: []byte("x")}}, owned, "TABLE_NOT_OWNED"},
		{"zip-slip 穿越", append(validEntries(), zentry{name: "../evil.txt", body: []byte("x")}), owned, "ZIP_UNSAFE_ENTRY"},
		{"绝对路径条目", append(validEntries(), zentry{name: "/etc/evil", body: []byte("x")}), owned, "ZIP_UNSAFE_ENTRY"},
		{"软链条目", append(validEntries(), zentry{name: "link", body: []byte("/etc/passwd"), mode: os.ModeSymlink}), owned, "ZIP_UNSAFE_ENTRY"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			_, err := ValidateZip(buildZip(t, c.entries), app, c.owned)
			if err == nil {
				t.Fatalf("%s 应拒绝", c.label)
			}
			if got := codeOf(t, err); got != c.code {
				t.Fatalf("%s 错误码应 %s，得 %s（%v）", c.label, c.code, got, err)
			}
		})
	}

	// 超 50MB 包（不可压缩随机数据，确保文件体积超限）
	big := make([]byte, MaxZipSize+1024)
	rnd := rand.New(rand.NewSource(7))
	rnd.Read(big)
	bigZip := buildZip(t, append(validEntries(), zentry{name: "big.bin", body: big}))
	if _, err := ValidateZip(bigZip, app, owned); err == nil || codeOf(t, err) != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("超 50MB 应 PAYLOAD_TOO_LARGE: %v", err)
	}

	// 文件不存在
	if _, err := ValidateZip(filepath.Join(t.TempDir(), "nope.zip"), app, owned); err == nil || codeOf(t, err) != "NOT_FOUND" {
		t.Fatalf("缺文件应 NOT_FOUND: %v", err)
	}
}
