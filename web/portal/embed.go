// Package portal 内嵌门户前端构建产物（dist/），由 Go 单二进制直接服务。
// 构建流程：cd web/portal && npm run build，随后 go build 自动嵌入最新产物。
// 仓库保留一份占位 dist/index.html，保证未执行前端构建时 Go 仍可编译。
package portal

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// Handler 返回门户静态资源处理器；未命中的路径回退 index.html（SPA 前端路由）。
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(sub, p); err != nil {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}
