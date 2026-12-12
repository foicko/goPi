// Command gopi 启动原生桌面端，或通过 -rpc 提供桌面端使用的 JSONL 协议。
//
//	main.go     启动桌面端，或读取 RPC 参数和设置
//	rpc.go      接线，RPC 协议在 gopi/rpc（对应 pi 的 modes/rpc/rpc-mode.ts）
//	settings.go 从设置创建模型和 provider，每次运行前重新读取设置
//	sessions.go 创建、继续和打开会话
//	sysprompts.go 列出桌面端的系统提示词预设
//	demo.go     -demo 使用 faux 假模型演示，不联网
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
	"gopi/tools"
)

// options 是命令行参数。model、baseURL、effort、maxTokens 只在命令行上明确写出时才覆盖设置（零值表示没写）。
type options struct {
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
	showRaw         bool
	sequentialTools bool
	tools           string

	pagedHistory bool
	demo         bool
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
	flag.StringVar(&c.model, "model", "", "用哪个模型：设置里的 模型ID 或 服务商ID/模型ID（默认是设置里的默认模型）")
	flag.StringVar(&c.baseURL, "base-url", "", "临时指定接口地址（和 -api、-model 一起组成一个只在这次启动里有效的服务商）")
	flag.StringVar(&c.api, "api", "", "临时指定接口协议：anthropic-messages 或 openai-responses（同 -base-url）")
	flag.StringVar(&c.effort, "effort", "", "思考强度：off / low / medium / high / xhigh（默认看设置，最后是 low）")
	flag.IntVar(&c.maxTokens, "max-tokens", 0, "每次回复的最大输出 token 数（默认看设置里模型的值）")
	flag.StringVar(&c.settingsPath, "settings", defaultPath, "设置文件的位置（桌面端的设置页保存到这里）")
	flag.StringVar(&c.cwd, "cwd", "", "工作目录（默认是当前目录）")
	flag.StringVar(&c.sessionDir, "session-dir", "", "会话文件放在哪个目录（默认 <用户配置目录>/gopi/sessions/--<工作目录>--）")
	flag.BoolVar(&c.noSession, "no-session", false, "不把对话保存到会话文件")
	flag.BoolVar(&c.continueLast, "c", false, "接着这个工作目录最近的一个会话说")
	flag.BoolVar(&c.noContextFiles, "no-context-files", false, "不加载 AGENTS.md / CLAUDE.md 等项目说明文件")
	flag.StringVar(&c.systemPrompt, "system-prompt", "", "自定义 system prompt（文字，或文件路径）：替换默认的开场白，不再列出工具和规则（pi 的 --system-prompt）；不写时找 .gopi/SYSTEM.md，再找 <用户配置目录>/gopi/SYSTEM.md")
	flag.Var(&c.appendPrompts, "append-system-prompt", "追加到 system prompt 的文字（或文件路径），放在 <addendum> 段，可以写多次（pi 的 --append-system-prompt）；不写时找 .gopi/APPEND_SYSTEM.md，再找 <用户配置目录>/gopi/APPEND_SYSTEM.md")
	flag.BoolVar(&c.yes, "yes", false, "不询问，自动允许所有工具调用")
	flag.BoolVar(&c.showRaw, "raw", false, "把实际发出的请求体打印到 stderr")
	flag.BoolVar(&c.sequentialTools, "sequential-tools", false, "按模型给出的顺序逐个执行工具")
	flag.StringVar(&c.tools, "tools", "", "启用哪些工具，逗号分隔（pi 的 --tools）：read,bash,edit,write,grep,find,ls；默认 read,bash,edit,write")
	flag.BoolVar(&c.pagedHistory, "paged-history", false, "桌面端按页加载会话，按需获取图片和工具输出")
	flag.BoolVar(&c.demo, "demo", false, "用内置的假模型演示（不联网，不需要 API key）")
	var rpc bool
	flag.BoolVar(&rpc, "rpc", false, "RPC 模式（pi 的 --mode rpc）：从 stdin 读 JSONL 命令，往 stdout 写回应和事件，供桌面端、IDE 插件等宿主程序驱动")
	flag.Parse()

	if !rpc {
		fmt.Fprintln(os.Stderr, "gopi: 用法：gopi 打开桌面端，gopi -rpc 启动 JSONL 子进程")
		flag.PrintDefaults()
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
	// Ctrl+C 取消 ctx：agent 会中断当前的模型请求或工具，并且仍然把事件序列收尾。
	// stop 恢复默认的信号处理，之后再按一次 Ctrl+C 就会直接结束进程。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	return rpcMode(ctx, c, store)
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
