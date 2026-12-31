package publish

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/logo749/appdock/internal/store"
)

// Manifest app.json 发布契约（contracts/app-manifest.md）。
type Manifest struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName"`
	Version     string   `json:"version"`
	Entry       string   `json:"entry"`
	Description string   `json:"description"`
	Icon        string   `json:"icon"`
	Tables      []string `json:"tables"`
}

var semverRe = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

const maxManifestSize = 1 << 20 // app.json 读取上限 1MB
const maxIconSize = 100 * 1024  // icon ≤100KB

// unsafeEntry 解压防护：绝对路径、.. 穿越、软链/硬链/非常规条目（ZIP_UNSAFE_ENTRY）。
func unsafeEntry(name string, mode fs.FileMode) bool {
	if mode&fs.ModeSymlink != 0 || mode&fs.ModeIrregular != 0 {
		return true
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || path.IsAbs(name) {
		return true
	}
	if len(name) >= 2 && name[1] == ':' { // Windows 盘符
		return true
	}
	for _, seg := range strings.Split(strings.ReplaceAll(name, `\`, "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// ValidateZip 发布包全量校验（两通道同一实现，FR-008/SC-007）。
// 返回解析后的 Manifest；错误为 *apps.Error（code 见 app-manifest.md）。
func ValidateZip(zipPath string, app store.App, ownedTables []string) (Manifest, error) {
	st, err := os.Stat(zipPath)
	if err != nil {
		return Manifest{}, errf("NOT_FOUND", "上传文件不存在或已过期")
	}
	if st.Size() > MaxZipSize {
		return Manifest{}, errf("PAYLOAD_TOO_LARGE", fmt.Sprintf("发布包超限：%d 字节 > 上限 %d 字节（50MB）", st.Size(), MaxZipSize))
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return Manifest{}, errf("MANIFEST_INVALID", "zip 无法解析："+err.Error())
	}
	defer zr.Close()

	entries := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if unsafeEntry(f.Name, f.Mode()) {
			return Manifest{}, errf("ZIP_UNSAFE_ENTRY", "拒绝危险条目（绝对路径/.. 穿越/软链）："+f.Name)
		}
		entries[f.Name] = f
	}

	mf, ok := entries["app.json"]
	if !ok {
		return Manifest{}, errf("MANIFEST_INVALID", "zip 根缺少 app.json")
	}
	if mf.UncompressedSize64 > maxManifestSize {
		return Manifest{}, errf("MANIFEST_INVALID", "app.json 超过 1MB")
	}
	rc, err := mf.Open()
	if err != nil {
		return Manifest{}, errf("MANIFEST_INVALID", "app.json 读取失败")
	}
	mb, err := io.ReadAll(io.LimitReader(rc, maxManifestSize+1))
	rc.Close()
	if err != nil || int64(len(mb)) > maxManifestSize {
		return Manifest{}, errf("MANIFEST_INVALID", "app.json 读取失败或超过 1MB")
	}
	var m Manifest
	if err := json.Unmarshal(mb, &m); err != nil {
		return Manifest{}, errf("MANIFEST_INVALID", "app.json 非法 JSON："+err.Error())
	}

	// 逐字段校验（MANIFEST_INVALID 带字段原因；name 不匹配单列码）。
	if m.Name != app.Slug {
		return Manifest{}, errf("MANIFEST_APP_MISMATCH", fmt.Sprintf("app.json name=%q 与目标应用 slug=%q 不一致", m.Name, app.Slug))
	}
	if n := len([]rune(m.DisplayName)); n < 1 || n > 40 {
		return Manifest{}, errf("MANIFEST_INVALID", "displayName 须为 1–40 字符")
	}
	if !semverRe.MatchString(m.Version) {
		return Manifest{}, errf("MANIFEST_INVALID", "version 须为 semver（如 1.2.0），当前："+m.Version)
	}
	if m.Entry == "" {
		m.Entry = "index.html"
	}
	if !strings.HasSuffix(m.Entry, ".html") {
		return Manifest{}, errf("MANIFEST_INVALID", "entry 必须为 .html 文件："+m.Entry)
	}
	if unsafeEntry(m.Entry, 0) {
		return Manifest{}, errf("MANIFEST_INVALID", "entry 路径非法："+m.Entry)
	}
	if _, ok := entries[m.Entry]; !ok {
		return Manifest{}, errf("ENTRY_MISSING", "entry 指向的文件不在包内："+m.Entry)
	}
	if len([]rune(m.Description)) > 200 {
		return Manifest{}, errf("MANIFEST_INVALID", "description 最长 200 字符")
	}
	if m.Icon != "" {
		ext := strings.ToLower(path.Ext(m.Icon))
		if ext != ".svg" && ext != ".png" {
			return Manifest{}, errf("MANIFEST_INVALID", "icon 仅支持 svg/png："+m.Icon)
		}
		icf, ok := entries[m.Icon]
		if !ok {
			return Manifest{}, errf("MANIFEST_INVALID", "icon 指向的文件不在包内："+m.Icon)
		}
		if icf.UncompressedSize64 > maxIconSize {
			return Manifest{}, errf("MANIFEST_INVALID", "icon 超过 100KB："+m.Icon)
		}
	}
	owned := make(map[string]bool, len(ownedTables))
	for _, t := range ownedTables {
		owned[t] = true
	}
	var alien []string
	for _, t := range m.Tables {
		if !owned[t] {
			alien = append(alien, t)
		}
	}
	if len(alien) > 0 {
		return Manifest{}, errf("TABLE_NOT_OWNED", "tables 声明了本应用未创建的表："+strings.Join(alien, ", ")+"（先 create_table）")
	}
	return m, nil
}
