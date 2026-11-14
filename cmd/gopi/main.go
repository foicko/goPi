// Command gopi 启动 goPi：命令行的打印模式（-p），或者本地的 Web 服务（-web）。
//
//	main.go     读参数、选模型，分派到打印模式或 Web 模式
//	print.go    打印模式：跑一次 agent，把事件打印成人能读的样子，或者按 JSONL 输出（-json）
//	approve.go  终端里的工具审批
//	web.go      Web 模式：启动 server，打印带 token 的网址
//	demo.go     -demo：用 faux 假模型演示，不联网
//
// 对应 pi 的 packages/coding-agent/src/main.ts 和 modes/print-mode.ts（goPi 没有 TUI，交互用 Web）。
//
//	export ANTHROPIC_API_KEY=...
//	go run ./cmd/gopi -p "把 README 里的错别字改掉"
//
// 用兼容端点（例如 DeepSeek）：
//
//	export ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic
//	go run ./cmd/gopi -model deepseek-flash -p "列出这个目录里的 Go 文件"
package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/ai/providers/anthropic"
	"gopi/coding"
)

// config 是命令行参数。
type config struct {
	prompt    string
	model     string
	baseURL   string
	effort    string
	maxTokens int
	cwd       string
	yes       bool
	jsonOut   bool
	noColor   bool
	showRaw   bool

	web       bool
	addr      string
	devOrigin string
	demo      bool
}

func main() {
	// 真正的逻辑放在 run() 里并返回退出码：os.Exit 会跳过所有 defer，
	// 所以只在最外层调用一次，run 里的 defer（例如 stop()）都能正常执行。
	os.Exit(run())
}

func run() int {
	// flag.String 等函数把命令行的值写进指针指向的变量，flag.Parse() 之后才有值。
	// 默认值先看环境变量，再用写死的值（envOr）。
	var c config
	flag.StringVar(&c.prompt, "p", "", "打印模式：发送这条消息，agent 做完后退出")
	flag.StringVar(&c.model, "model", envOr("GOPI_MODEL", "claude-opus-5-5"), "模型名（环境变量 GOPI_MODEL）")
	flag.StringVar(&c.baseURL, "base-url", envOr("ANTHROPIC_BASE_URL", anthropic.DefaultBaseURL), "Anthropic Messages 端点（环境变量 ANTHROPIC_BASE_URL）")
	flag.StringVar(&c.effort, "effort", "low", "思考强度：off / low / medium / high / xhigh")
	flag.IntVar(&c.maxTokens, "max-tokens", 16384, "每次回复的最大输出 token 数")
	flag.StringVar(&c.cwd, "cwd", "", "工作目录（默认是当前目录）")
	flag.BoolVar(&c.yes, "yes", false, "不询问，自动允许所有工具调用")
	flag.BoolVar(&c.jsonOut, "json", false, "按 JSONL 输出线上事件（每行一个 Envelope，格式见 docs/event-contract.md）")
	flag.BoolVar(&c.noColor, "no-color", os.Getenv("NO_COLOR") != "", "不用 ANSI 颜色")
	flag.BoolVar(&c.showRaw, "raw", false, "把实际发出的请求体打印到 stderr")
	flag.BoolVar(&c.web, "web", false, "启动本地 Web 服务，在浏览器里对话")
	flag.StringVar(&c.addr, "addr", "127.0.0.1:8787", "Web 服务的监听地址（只允许回环地址）")
	flag.StringVar(&c.devOrigin, "dev-origin", "", "开发时额外允许的 Origin，例如 Vite 的 http://localhost:5173")
	flag.BoolVar(&c.demo, "demo", false, "用内置的假模型演示（不联网，不需要 API key）")
	flag.Parse()

	if c.prompt == "" && !c.web {
		fmt.Fprintln(os.Stderr, "gopi: 用法：gopi -p \"你的要求\"，或者 gopi -web 启动 Web 界面")
		flag.PrintDefaults()
		return 2
	}
	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" && !c.demo {
		fmt.Fprintln(os.Stderr, "gopi: 请先设置环境变量 ANTHROPIC_API_KEY（或者加 -demo 用假模型试一试）")
		return 2
	}

	// Ctrl+C 取消 ctx：agent 会中断当前的模型请求或工具，并且仍然把事件序列收尾。
	// stop 恢复默认的信号处理，之后再按一次 Ctrl+C 就会直接结束进程。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if c.web {
		return webMode(ctx, c, apiKey)
	}
	a, err := newAgent(c, apiKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopi:", err)
		return 1
	}
	return printMode(ctx, c, a)
}

// newAgent 按参数创建编码 agent：模型 + 按协议分派的 provider 注册表 + 四个工具。
func newAgent(c config, apiKey string) (*agent.Agent, error) {
	if c.demo {
		return coding.New(coding.Options{Model: demoModel, Provider: demoProvider(), Cwd: c.cwd, ThinkingLevel: ai.ThinkingLow})
	}
	m := ai.Model{
		ID:        c.model,
		API:       ai.APIAnthropicMessages,
		Provider:  providerName(c.baseURL),
		BaseURL:   c.baseURL,
		Reasoning: true,
		MaxTokens: c.maxTokens,
	}
	registry := ai.Registry{ai.APIAnthropicMessages: &anthropic.Client{APIKey: apiKey}}
	var provider ai.Provider = registry
	if c.showRaw {
		// 包一层 provider：在原来的 OnRequest 之外，再把请求体打印到 stderr。
		// ai.ProviderFunc 让一个普通函数满足 ai.Provider 接口（和 http.HandlerFunc 是同一个技巧）。
		provider = ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
			prev := opts.OnRequest
			opts.OnRequest = func(body []byte) {
				fmt.Fprintf(os.Stderr, "→ POST %s/v1/messages\n%s\n\n", strings.TrimRight(c.baseURL, "/"), body)
				if prev != nil {
					prev(body)
				}
			}
			return registry.Stream(ctx, m, conv, opts)
		})
	}
	return coding.New(coding.Options{
		Model:         m,
		Provider:      provider,
		Cwd:           c.cwd,
		ThinkingLevel: ai.ThinkingLevel(c.effort),
		MaxTokens:     c.maxTokens,
	})
}

// providerName 用端点的主机名当 provider 名（例如 api.deepseek.com → deepseek），
// 用来判断历史消息是不是同一个模型产生的。
func providerName(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return "anthropic"
	}
	parts := strings.Split(u.Hostname(), ".")
	if len(parts) >= 2 {
		return parts[len(parts)-2]
	}
	return u.Hostname()
}

// envOr 返回环境变量的值；没设置或为空时返回 def。
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
