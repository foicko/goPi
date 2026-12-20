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
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"gopi/ai"
	"gopi/config"
	"gopi/internal/storage"
	"gopi/tools"
)

type options struct {
	model           string
	baseURL         string
	api             string
	effort          string
	maxTokens       int
	settingsPath    string
	cwd             string
	sessionDir      string
	sessionPath     string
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

type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ", ") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

func main() {
	os.Exit(run())
}

func run() int {
	if len(os.Args) == 2 {
		switch mode := os.Args[1]; mode {
		case "-check-update", "-update", "-update-ui":
			if err := runUpdate(mode); err != nil {
				updateNotice(mode, err.Error())
				return 1
			}
			return 0
		}
	}
	if runtime.GOOS == "windows" && shouldLaunchDesktop(os.Args[1:]) {
		if err := launchDesktop(); err != nil {
			fmt.Fprintln(os.Stderr, "gopi: 启动桌面端失败：", err)
			return 1
		}
		return 0
	}
	var c options
	var showVersion bool
	defaultPath, _ := config.DefaultPath()
	flag.BoolVar(&showVersion, "version", false, "打印版本信息")
	flag.StringVar(&c.model, "model", "", "用哪个模型：设置里的 模型ID 或 服务商ID/模型ID（默认是设置里的默认模型）")
	flag.StringVar(&c.baseURL, "base-url", "", "临时指定接口地址（和 -api、-model 一起组成一个只在这次启动里有效的服务商）")
	flag.StringVar(&c.api, "api", "", "临时指定接口协议：anthropic-messages 或 openai-responses（同 -base-url）")
	flag.StringVar(&c.effort, "effort", "", "思考强度：off / low / medium / high / xhigh（默认看设置，最后是 low）")
	flag.IntVar(&c.maxTokens, "max-tokens", 0, "每次回复的最大输出 token 数（默认看设置里模型的值）")
	flag.StringVar(&c.settingsPath, "settings", defaultPath, "设置文件的位置（桌面端的设置页保存到这里）")
	flag.StringVar(&c.cwd, "cwd", "", "工作目录（默认是当前目录）")
	flag.StringVar(&c.sessionDir, "session-dir", "", "会话文件放在哪个目录（默认 <用户配置目录>/gopi/sessions/--<工作目录>--）")
	flag.StringVar(&c.sessionPath, "session", "", "启动时直接打开指定的会话文件")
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
	requirePortable := flag.Bool("require-portable", false, "要求便携版后端")
	flag.Parse()

	if showVersion {
		fmt.Println(buildVersion())
		return 0
	}
	if !rpc {
		fmt.Fprintln(os.Stderr, "gopi: 用法：gopi [目录] 打开桌面端，gopi -rpc 启动 JSONL 子进程")
		flag.PrintDefaults()
		return 2
	}
	if *requirePortable && !storage.Portable {
		fmt.Fprintln(os.Stderr, "需要同版本的便携版 gopi.exe")
		return 2
	}
	if storage.Portable {
		root, err := storage.Root()
		if err == nil {
			err = os.MkdirAll(root, 0700)
		}
		if err == nil {
			c.settingsPath, err = storage.Local(root, c.settingsPath)
		}
		if err == nil {
			c.sessionDir, err = storage.Local(root, c.sessionDir)
		}
		if err != nil || c.settingsPath == "" {
			fmt.Fprintln(os.Stderr, "便携版数据目录错误", err)
			return 2
		}
	}
	if c.maxTokens < 0 {
		fmt.Fprintf(os.Stderr, "gopi: -max-tokens 不能为负数（%d）\n", c.maxTokens)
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	defer tools.StopBackgroundJobs()
	return rpcMode(ctx, c, store)
}

func shouldLaunchDesktop(args []string) bool {
	if len(args) == 0 {
		return true
	}
	if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
		if args[0] == "." {
			return true
		}
		if info, err := os.Stat(args[0]); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

func buildVersion() string {
	if releaseVersion != "" {
		return fmt.Sprintf("gopi %s (%s)", releaseVersion, runtime.Version())
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "gopi (dev)"
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			if len(s.Value) > 7 {
				rev = s.Value[:7]
			} else {
				rev = s.Value
			}
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if rev != "" {
		return fmt.Sprintf("gopi %s%s (%s)", rev, dirty, runtime.Version())
	}
	return fmt.Sprintf("gopi %s (%s)", info.Main.Version, runtime.Version())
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
