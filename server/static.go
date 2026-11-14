package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const notBuiltPage = `<!doctype html><meta charset="utf-8"><title>goPi</title>
<p>前端还没有构建。在仓库根目录运行：</p>
<pre>npm --prefix web install
npm --prefix web run build</pre>
<p>然后重新 <code>go build</code> / <code>go run ./cmd/gopi -web</code>。</p>`

// staticHandler 提供前端的构建产物。找不到的路径回退到 index.html：前端是单页应用，
// 地址栏里的 /sessions/abc 之类的路径由前端自己处理，刷新时服务器也要返回 index.html。
func staticHandler(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 前端还没构建（dist 里只有占位的 .keep）：给一个说明页，而不是 FileServer 的目录列表。
		if _, err := fs.Stat(files, "index.html"); err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(notBuiltPage))
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(files, name); err != nil {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		// index.html 不缓存（每次都拿最新的）；带哈希的 assets 文件名变了就是新文件，可以长期缓存。
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	})
}
