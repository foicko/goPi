package main

// Web 模式：在 127.0.0.1 上启动 server，打印带启动 token 的网址。

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"time"

	"gopi/coding"
	"gopi/protocol"
	"gopi/server"
	"gopi/web"
)

func webMode(ctx context.Context, c config, apiKey string) int {
	host, _, err := net.SplitHostPort(c.addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi: -addr:", err)
		return 2
	}
	// 只允许回环地址：bash 工具能执行任意命令，绝不能让局域网里的其他机器连上来。
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		fmt.Fprintln(os.Stderr, "gopi: -addr 只能是回环地址（127.0.0.1、localhost 或 ::1）")
		return 2
	}

	static, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	model := c.model
	if c.demo {
		model = demoModel.ID + "（演示）"
	}
	cwd, _ := os.Getwd()
	if c.cwd != "" {
		cwd = c.cwd
	}
	var devOrigins []string
	if c.devOrigin != "" {
		devOrigins = []string{c.devOrigin}
	}
	srv := server.New(server.Options{
		NewRunner: func() (protocol.Runner, error) {
			return newAgent(c, apiKey)
		},
		NeedsApproval: coding.NeedsApproval,
		Addr:          c.addr,
		DevOrigins:    devOrigins,
		Static:        static,
		Info:          map[string]any{"model": model, "cwd": cwd, "thinkingLevel": c.effort, "demo": c.demo},
	})

	ln, err := net.Listen("tcp", c.addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// 所有请求的 ctx 都从这里派生：Ctrl+C 时 ctx 被取消，一直开着的 SSE 连接也会结束，Shutdown 才不会卡住。
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	fmt.Fprintf(os.Stderr, "goPi Web 已启动（模型 %s，工作目录 %s）\n在浏览器里打开：\n\n  http://%s/api/auth?token=%s\n\n", model, cwd, ln.Addr(), srv.Token())
	if c.devOrigin != "" {
		fmt.Fprintf(os.Stderr, "开发模式（Vite）：%s/api/auth?token=%s\n\n", c.devOrigin, srv.Token())
	}
	if _, err := fs.Stat(static, "index.html"); err != nil {
		fmt.Fprintln(os.Stderr, "注意：前端还没有构建，先运行 npm --prefix web install && npm --prefix web run build")
	}

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(ln) }()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "gopi:", err)
			return 1
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		httpSrv.Shutdown(shutdownCtx)
	}
	return 0
}
