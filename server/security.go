package server

// 本地 Web 服务的安全检查。为什么需要：goPi 的 bash 工具能执行任意命令，如果随便哪个网页都能调用
// http://127.0.0.1:8787/api/...，打开一个恶意网页就等于把自己的电脑交出去。三道防线：
//
//  1. 只监听 127.0.0.1（在 cmd/gopi 里），别的机器连不上；
//  2. Host 检查，防 DNS rebinding：恶意网站把自己的域名解析到 127.0.0.1，浏览器会认为请求是发给
//     "evil.com" 的同源请求，但 Host 头仍然是 evil.com，所以只接受 127.0.0.1 / localhost；
//  3. Origin 检查 + 启动 token：别的网站发来的请求带着它自己的 Origin，直接拒绝；
//     即使检查有遗漏，没有 token（只在启动时打印在终端里）也调不了 API。
//
// token 怎么到浏览器里：终端打印 http://127.0.0.1:8787/api/auth?token=…，打开后服务器把它换成一个
// HttpOnly、SameSite=Strict 的 cookie，再跳转到首页，网址里就不再有 token 了。
// 之后浏览器每个同源请求自动带上 cookie；EventSource 不能自定义请求头，用 cookie 正好。

import (
	"crypto/subtle"
	"net"
	"net/http"
	"slices"
	"strings"
)

const tokenCookie = "gopi_token"

// secure 在路由之前做 Host / Origin 检查，并要求 /api/ 下的请求（除了 /api/auth）带 token。
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowedHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !s.allowedOrigin(origin) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/auth" && !s.hasToken(r) {
			writeError(w, http.StatusUnauthorized, "missing or wrong token; open the URL printed by gopi")
			return
		}
		// 浏览器不要缓存 API 响应，也不要把页面嵌进别的网站的 iframe（防点击劫持）。
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// allowedHost 只接受回环地址：127.0.0.1、localhost、[::1]（端口不限，Vite 代理时端口会不同）。
func (s *Server) allowedHost(host string) bool {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host // 没有端口
	}
	switch strings.ToLower(h) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// allowedOrigin 接受和服务器同源的网页，以及显式配置的开发服务器。
func (s *Server) allowedOrigin(origin string) bool {
	if slices.Contains(s.opts.DevOrigins, origin) {
		return true
	}
	_, port, err := net.SplitHostPort(s.opts.Addr)
	if err != nil {
		return false
	}
	for _, host := range []string{"127.0.0.1", "localhost", "[::1]"} {
		if origin == "http://"+host+":"+port {
			return true
		}
	}
	return false
}

// hasToken 检查 cookie 或请求头（Authorization: Bearer … / X-Gopi-Token）里的 token。
// 用 subtle.ConstantTimeCompare：普通的 == 一发现不同就返回，比较耗时会泄露"前几位猜对了"。
func (s *Server) hasToken(r *http.Request) bool {
	var got string
	if c, err := r.Cookie(tokenCookie); err == nil {
		got = c.Value
	} else if v := r.Header.Get("X-Gopi-Token"); v != "" {
		got = v
	} else if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		got = v
	}
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.opts.Token)) == 1
}

// handleAuth 用网址里的 token 换 cookie，然后跳转到首页（网址里不再留着 token）。
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.opts.Token)) != 1 {
		http.Error(w, "wrong token", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     tokenCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,                    // 页面里的 JavaScript 读不到它
		SameSite: http.SameSiteStrictMode, // 别的网站发起的请求不会带上它
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
