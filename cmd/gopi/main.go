// Command gopi 启动 goPi：命令行的打印模式（-p），或者给桌面端用的 RPC 模式（-rpc）。
//
//	main.go     读参数、选模型，分派到打印模式或 RPC 模式
//	print.go    打印模式：跑一次 agent，把事件打印成人能读的样子
//	approve.go  终端里的工具审批
//	rpc.go      【RPC 模式】-rpc：stdin / stdout 上的 JSONL 命令和事件（pi 的 --mode rpc，协议在 gopi/rpc）
//	settings.go 从设置（gopi/config）创建模型和 provider；每次运行前重新读取设置
//	sessions.go 会话存在哪里（gopi/session）：新建、继续或打开一个会话
//	sysprompts.go 系统提示词预设的列表（桌面端设置页用）
//	demo.go     -demo：用 faux 假模型演示，不联网
//
// 对应 pi 的 packages/coding-agent/src/main.ts 和 modes/print-mode.ts（goPi 没有 TUI，交互界面是 desktop/ 的桌面端）。
//
//	export ANTHROPIC_API_KEY=...
//	go run ./cmd/gopi -p "把 README 里的错别字改掉"
//
// 用兼容端点（例如 DeepSeek）：
//
//	export ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic
//	go run ./cmd/gopi -model deepseek-flash -p "列出这个目录里的 Go 文件"
//
// 可以配置多个模型服务商（各自的接口地址、协议、key 和模型），在桌面端的设置页里管理，保存在
// <用户配置目录>/gopi/settings.json。命令行参数只影响这次启动，环境变量是没有设置文件时的起点（见 gopi/config）。
//
// 对话默认存进 <用户配置目录>/gopi/sessions/--<工作目录>--/ 下的 JSONL 文件（和 pi 的格式相同）：
// -c 接着上一次的会话说，-no-session 不保存。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"gopi/ai"
	"gopi/config"
	"gopi/session"
	"gopi/tools"
)

// options 是命令行参数。model、baseURL、effort、maxTokens 只在命令行上明确写出时才覆盖设置（零值表示没写）。
type options struct {
	prompt          string
	model           string
	baseURL         string
	api             string
	effort          string
	maxTokens       int
	settingsPath    string
	cwd             string
	sessionDir      string
	noSession       bool
	continueLast    bool
	noContextFiles  bool
	systemPrompt    string
	appendPrompts   stringList
	yes             bool
	noColor         bool
	showRaw         bool
	sequentialTools bool
	tools           string

	rpc  bool // 【RPC 模式】-rpc（2026-12-10，回退点是标签 pre-rpc-mode）
	demo bool
}

// stringList 是可以写多次的参数（flag.Var 要求实现 flag.Value 的 String 和 Set）：每次 Set 追加一个值。
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ", ") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

func main() {
	// 真正的逻辑放在 run() 里并返回退出码：os.Exit 会跳过所有 defer，
	// 所以只在最外层调用一次，run 里的 defer（例如 stop()）都能正常执行。
	os.Exit(run())
}

func run() int {
	if runtime.GOOS == "windows" && (len(os.Args) == 1 || len(os.Args) == 2 && os.Args[1] == ".") {
		if err := launchDesktop(); err != nil {
			fmt.Fprintln(os.Stderr, "gopi: 启动桌面端失败：", err)
			return 1
		}
		return 0
	}
	// flag.String 等函数把命令行的值写进指针指向的变量，flag.Parse() 之后才有值。
	// 模型相关的参数默认值都是零值：没写就用设置文件、环境变量或默认值（config.Load 按优先级合并）。
	var c options
	defaultPath, _ := config.DefaultPath()
	flag.StringVar(&c.prompt, "p", "", "打印模式：发送这条消息，agent 做完后退出")
	flag.StringVar(&c.model, "model", "", "用哪个模型：设置里的 模型ID 或 服务商ID/模型ID（默认是设置里的默认模型）")
	flag.StringVar(&c.baseURL, "base-url", "", "临时指定接口地址（和 -api、-model 一起组成一个只在这次启动里有效的服务商）")
	flag.StringVar(&c.api, "api", "", "临时指定接口协议：anthropic-messages 或 openai-responses（同 -base-url）")
	flag.StringVar(&c.effort, "effort", "", "思考强度：off / low / medium / high / xhigh（默认看设置，最后是 low）")
	flag.IntVar(&c.maxTokens, "max-tokens", 0, "每次回复的最大输出 token 数（默认看设置里模型的值）")
	flag.StringVar(&c.settingsPath, "settings", defaultPath, "设置文件的位置（桌面端的设置页保存到这里）")
	flag.StringVar(&c.cwd, "cwd", "", "工作目录（默认是当前目录）")
	flag.StringVar(&c.sessionDir, "session-dir", "", "会话文件放在哪个目录（默认 <用户配置目录>/gopi/sessions/--<工作目录>--）")
	flag.BoolVar(&c.noSession, "no-session", false, "不把对话保存到会话文件")
	flag.BoolVar(&c.continueLast, "c", false, "打印模式：接着这个工作目录最近的一个会话说")
	flag.BoolVar(&c.noContextFiles, "no-context-files", false, "不加载 AGENTS.md / CLAUDE.md 等项目说明文件")
	flag.StringVar(&c.systemPrompt, "system-prompt", "", "自定义 system prompt（文字，或文件路径）：替换默认的开场白，不再列出工具和规则（pi 的 --system-prompt）；不写时找 .gopi/SYSTEM.md，再找 <用户配置目录>/gopi/SYSTEM.md")
	flag.Var(&c.appendPrompts, "append-system-prompt", "追加到 system prompt 的文字（或文件路径），放在 <addendum> 段，可以写多次（pi 的 --append-system-prompt）；不写时找 .gopi/APPEND_SYSTEM.md，再找 <用户配置目录>/gopi/APPEND_SYSTEM.md")
	flag.BoolVar(&c.yes, "yes", false, "不询问，自动允许所有工具调用")
	flag.BoolVar(&c.noColor, "no-color", os.Getenv("NO_COLOR") != "", "不用 ANSI 颜色")
	flag.BoolVar(&c.showRaw, "raw", false, "把实际发出的请求体打印到 stderr")
	flag.BoolVar(&c.sequentialTools, "sequential-tools", false, "按模型给出的顺序逐个执行工具")
	flag.StringVar(&c.tools, "tools", "", "启用哪些工具，逗号分隔（pi 的 --tools）：read,bash,edit,write,grep,find,ls；默认 read,bash,edit,write")
	flag.BoolVar(&c.demo, "demo", false, "用内置的假模型演示（不联网，不需要 API key）")
	// 【RPC 模式】
	flag.BoolVar(&c.rpc, "rpc", false, "RPC 模式（pi 的 --mode rpc）：从 stdin 读 JSONL 命令，往 stdout 写回应和事件，供桌面端、IDE 插件等宿主程序驱动")
	flag.Parse()

	if c.prompt == "" && !c.rpc {
		fmt.Fprintln(os.Stderr, "gopi: 用法：gopi -p \"你的要求\"，或者 gopi -rpc 作为子进程用 JSONL 驱动（桌面端就是这样用的）")
		flag.PrintDefaults()
		return 2
	}
	// 【RPC 模式】两种模式只能选一种。
	if c.rpc && c.prompt != "" {
		fmt.Fprintln(os.Stderr, "gopi: -rpc 不能和 -p 一起用")
		return 2
	}
	for _, n := range toolList(c) {
		if n = strings.ToLower(n); n != "powershell" && !slices.Contains(tools.AllToolNames, n) {
			fmt.Fprintf(os.Stderr, "gopi: -tools 里有不认识的工具 %q（可用：%s）\n", n, strings.Join(tools.AllToolNames, ","))
			return 2
		}
	}
	store, err := config.Load(c.settingsPath, config.Overrides{
		Model: c.model, API: c.api, BaseURL: c.baseURL, ThinkingLevel: ai.ThinkingLevel(c.effort), MaxTokens: c.maxTokens,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 2
	}
	// 打印模式没有别的办法补上 key，所以缺模型或缺 key 直接退出；RPC 模式照常启动
	// （运行会以 agent_settled.errorMessage 报告缺 key，桌面端在设置页里填）。
	if !c.demo && !c.rpc {
		res, _, err := store.Resolve(store.Default())
		if err == nil && res.Key == "" {
			err = fmt.Errorf("服务商 %s 还没有 API key：在桌面端的设置页里填写，或者设置环境变量 ANTHROPIC_API_KEY", res.ProviderName)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "gopi: %v（或者加 -demo 用假模型试一试）\n", err)
			return 2
		}
	}

	// Ctrl+C 取消 ctx：agent 会中断当前的模型请求或工具，并且仍然把事件序列收尾。
	// stop 恢复默认的信号处理，之后再按一次 Ctrl+C 就会直接结束进程。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if c.rpc { // 【RPC 模式】
		return rpcMode(ctx, c, store)
	}
	sm, err := printSession(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	s, err := newSession(c, store, sm)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	return printMode(ctx, c, s, runnerFor(c, store, s, sm))
}

func launchDesktop() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	desktop := exec.Command(filepath.Join(filepath.Dir(exe), "gopi-desktop.exe"), os.Args[1:]...)
	if err := desktop.Start(); err != nil {
		return err
	}
	return desktop.Process.Release()
}

// printSession 选打印模式的会话（pi 的 main.ts）：-no-session 只在内存里，-c 继续最近的一个，否则新建。
func printSession(c options) (*session.Manager, error) {
	if !persistSessions(c) {
		return session.InMemory(c.cwd), nil
	}
	dir, err := sessionDir(c)
	if err != nil {
		return nil, err
	}
	if c.continueLast {
		return session.ContinueRecent(c.cwd, dir)
	}
	return session.Create(c.cwd, dir)
}
