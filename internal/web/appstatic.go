package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// appSlugRe 与 apps 包 slug 规则一致（契约 app-manifest.md）。
var appSlugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)

// appStatic 托管 /apps/<slug>/*：读 dataDir/apps/<slug>/current 软链（T021 落位）。
// 每次请求解析软链，发布/回滚切换即时生效，无需重启。
// 缓存策略（契约 rest-api.md）：assets/ 指纹资源长缓存 immutable；其余（HTML 等）no-cache。
func appStatic(dataDir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/apps/")
		slug, sub, hasSlash := strings.Cut(rest, "/")
		if !appSlugRe.MatchString(slug) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "应用不存在")
			return
		}
		if !hasSlash {
			// /apps/<slug> → 补尾斜杠，保证相对资源路径正确解析。
			http.Redirect(w, r, "/apps/"+slug+"/", http.StatusMovedPermanently)
			return
		}
		base := filepath.Join(dataDir, "apps", slug, "current")
		if sub == "" {
			sub = entryOf(base)
		}
		// 路径穿越防护：ServeMux 已做路径清洗，此处对解码后的原始路径再显式拒绝。
		if strings.Contains(sub, "..") || strings.Contains(sub, "\\") || strings.ContainsRune(sub, 0) {
			WriteError(w, http.StatusBadRequest, "VALIDATION", "非法路径")
			return
		}
		clean := path.Clean("/" + sub)
		if strings.Contains(clean, "..") {
			WriteError(w, http.StatusBadRequest, "VALIDATION", "非法路径")
			return
		}
		target := filepath.Join(base, filepath.FromSlash(clean))
		fi, err := os.Stat(target)
		if err != nil || fi.IsDir() {
			// 目录不列目录（防信息泄露）；current 不存在同样 404。
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "文件不存在")
			return
		}
		// 软链逃逸兜底：发布校验已拒绝软链条目，此处再验真实路径仍在版本目录内。
		resolvedBase, err1 := filepath.EvalSymlinks(base)
		resolvedTarget, err2 := filepath.EvalSymlinks(target)
		if err1 != nil || err2 != nil || !strings.HasPrefix(resolvedTarget, resolvedBase+string(filepath.Separator)) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "文件不存在")
			return
		}
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		f, err := os.Open(target)
		if err != nil {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "文件不存在")
			return
		}
		defer f.Close()
		http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	})
}

// entryOf 读版本目录内 app.json 的 entry（默认 index.html）；非法/缺失回退 index.html。
func entryOf(dir string) string {
	const fallback = "index.html"
	b, err := os.ReadFile(filepath.Join(dir, "app.json"))
	if err != nil || len(b) > 1<<20 {
		return fallback
	}
	var m struct {
		Entry string `json:"entry"`
	}
	if json.Unmarshal(b, &m) != nil || m.Entry == "" {
		return fallback
	}
	if !strings.HasSuffix(m.Entry, ".html") || strings.Contains(m.Entry, "..") || path.IsAbs(m.Entry) {
		return fallback
	}
	return m.Entry
}
