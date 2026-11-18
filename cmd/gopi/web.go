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

	"gopi/ai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/server"
	"gopi/session"
	"gopi/web"
)

func webMode(ctx context.Context, c options, store *config.Store) int {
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
	cwd, _ := os.Getwd()
	if c.cwd != "" {
		cwd = c.cwd
	}
	var devOrigins []string
	if c.devOrigin != "" {
		devOrigins = []string{c.devOrigin}
	}
	// 会话：默认存成文件（fileStore），重启服务后还在；-no-session 和演示模式只放在内存里。
	var sessions server.SessionStore
	dir := ""
	if persistSessions(c) {
		if dir, err = sessionDir(c); err != nil {
			fmt.Fprintln(os.Stderr, "gopi:", err)
			return 1
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "gopi: 会话目录 %s：%v\n", dir, err)
			return 1
		}
		sessions = &fileStore{c: c, store: store, dir: dir, cwd: cwd}
	}
	if !c.demo {
		if err := store.CheckWritable(); err != nil {
			fmt.Fprintf(os.Stderr, "gopi: 设置文件 %s：%v\n", c.settingsPath, err)
			return 1
		}
	}
	ln, err := net.Listen("tcp", c.addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	defer ln.Close()
	srv := server.New(server.Options{
		Store: sessions,
		NewRunner: func() (protocol.Runner, error) {
			sm := session.InMemory(cwd)
			s, err := newSession(c, store, sm)
			if err != nil {
				return nil, err
			}
			return runnerFor(c, store, s, sm), nil
		},
		NeedsApproval:  coding.NeedsApproval,
		Addr:           ln.Addr().String(),
		DevOrigins:     devOrigins,
		Static:         static,
		Settings:       store,
		DiscoverModels: discoverModels(store),
		// Info 每次请求时现算：设置页面改了默认模型，界面上显示的也跟着变。每个会话自己的模型在会话摘要里（SessionInfo.model）。
		Info: func() map[string]any {
			model, thinking, hasKey := displayModel(c, store)
			var files []string
			for _, f := range contextFiles(c) {
				files = append(files, f.Path)
			}
			return map[string]any{"model": model, "cwd": cwd, "thinkingLevel": thinking, "demo": c.demo, "hasApiKey": hasKey, "contextFiles": files}
		},
	})

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// 所有请求的 ctx 都从这里派生：Ctrl+C 时 ctx 被取消，一直开着的 SSE 连接也会结束，Shutdown 才不会卡住。
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	model, _, hasKey := displayModel(c, store)
	where := "不保存（-no-session 或演示模式）"
	if dir != "" {
		where = dir
	}
	fmt.Fprintf(os.Stderr, "goPi Web 已启动（模型 %s，工作目录 %s）\n设置文件：%s\n会话目录：%s\n在浏览器里打开：\n\n  http://%s/api/auth?token=%s\n\n", model, cwd, c.settingsPath, where, ln.Addr(), srv.Token())
	for _, f := range contextFiles(c) {
		fmt.Fprintln(os.Stderr, "项目说明："+f.Path)
	}
	printSystemPromptSources(c)
	if !hasKey {
		fmt.Fprintln(os.Stderr, "默认模型还不能用（没有配置模型，或者它的服务商没有 API key）：打开页面后点左下角的「设置」填写。")
	}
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

// displayModel 返回界面上显示的默认模型、思考强度，以及它能不能用（有 key）：演示模式是固定的假模型。
func displayModel(c options, store *config.Store) (model, thinking string, usable bool) {
	if c.demo {
		return demoModel.ID + "（演示）", string(ai.ThinkingLow), true
	}
	res, level, err := store.Resolve(store.Default())
	if err != nil {
		return "", "", false
	}
	return modelLabel(res), string(level), res.Key != ""
}

// printSystemPromptSources 在启动时说明用了哪些自定义 / 追加的 system prompt，免得用户不知道它们在起作用。
func printSystemPromptSources(c options) {
	r := resources(c)
	for _, f := range r.SystemPromptFiles {
		fmt.Fprintln(os.Stderr, "system prompt 文件："+f)
	}
	if r.SystemPrompt != "" {
		fmt.Fprintln(os.Stderr, "使用自定义 system prompt：替换默认的开场白，不再列出工具和规则")
	}
	if r.AppendSystemPrompt != "" {
		fmt.Fprintln(os.Stderr, "使用追加的 system prompt（<addendum> 段）")
	}
	for _, d := range r.Diagnostics {
		fmt.Fprintf(os.Stderr, "警告：%s（%s）\n", d.Message, d.Path)
	}
}
