// Command gopi 启动 goPi。各阶段完成后在这里把 ai、agent、tools、session、server 组装起来。
//
// 目前（阶段 1）只有打印模式：发一条消息，流式打印回复，不执行工具。
//
//	export ANTHROPIC_API_KEY=...
//	go run ./cmd/gopi -p "你好"
//
// 用兼容端点（例如 DeepSeek）：
//
//	export ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic
//	go run ./cmd/gopi -model deepseek-flash -p "现在几点"
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"strings"

	"gopi/ai"
	"gopi/ai/providers/anthropic"
)

func main() {
	// 真正的逻辑放在 run() 里并返回退出码：os.Exit 会跳过所有 defer，
	// 所以只在最外层调用一次，run 里的 defer（例如 stop()）都能正常执行。
	os.Exit(run())
}

func run() int {
	// flag.String 等函数返回指针，flag.Parse() 之后才填入命令行给的值，所以下面用 *prompt 读取。
	// 默认值先看环境变量，再用写死的值（envOr）。
	var (
		prompt    = flag.String("p", "", "打印模式：发送这条消息并流式打印回复")
		model     = flag.String("model", envOr("GOPI_MODEL", "claude-opus-5-5"), "模型名（环境变量 GOPI_MODEL）")
		baseURL   = flag.String("base-url", envOr("ANTHROPIC_BASE_URL", anthropic.DefaultBaseURL), "Anthropic Messages 端点（环境变量 ANTHROPIC_BASE_URL）")
		effort    = flag.String("effort", "low", "思考强度：off / low / medium / high / xhigh")
		maxTokens = flag.Int("max-tokens", 4096, "最大输出 token 数")
		noColor   = flag.Bool("no-color", os.Getenv("NO_COLOR") != "", "不用 ANSI 颜色")
		showRaw   = flag.Bool("raw", false, "把实际发出的请求体打印到 stderr")
	)
	flag.Parse()

	if *prompt == "" {
		fmt.Fprintln(os.Stderr, "gopi: 目前只有打印模式，用法：gopi -p \"你好\"（Web 服务在阶段 3 实现，见 docs/roadmap.md）")
		flag.PrintDefaults()
		return 2
	}
	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" {
		fmt.Fprintln(os.Stderr, "gopi: 请先设置环境变量 ANTHROPIC_API_KEY")
		return 2
	}

	// Ctrl+C 取消 ctx：provider 会以 aborted 结束，并保留已经收到的内容。
	// signal.NotifyContext：收到 Ctrl+C 时取消返回的 ctx。stop 恢复默认的信号处理，
	// 之后再按一次 Ctrl+C 就会直接结束进程。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	m := ai.Model{
		ID:        *model,
		API:       ai.APIAnthropicMessages,
		Provider:  providerName(*baseURL),
		BaseURL:   *baseURL,
		Reasoning: true,
		MaxTokens: *maxTokens,
	}
	conv := ai.Context{
		SystemPrompt: "You are goPi, a helpful assistant. Answer in the user's language.",
		Messages:     []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: *prompt}}}},
		Tools: []ai.Tool{{
			// 假工具：阶段 1 只展示模型怎么调用工具，不执行（执行是阶段 2 的事）。
			Name:        "get_time",
			Description: "Get the current local time in the given IANA time zone.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"timezone":{"type":"string","description":"IANA time zone, e.g. Asia/Shanghai"}},"required":["timezone"]}`),
		}},
	}
	opts := ai.StreamOptions{Reasoning: ai.ThinkingLevel(*effort)}
	if *showRaw {
		opts.OnRequest = func(body []byte) {
			fmt.Fprintf(os.Stderr, "→ POST %s/v1/messages\n%s\n\n", strings.TrimRight(*baseURL, "/"), body)
		}
	}

	p := newPrinter(!*noColor)
	client := &anthropic.Client{APIKey: apiKey}
	s := client.Stream(ctx, m, conv, opts)
	// 消费事件流：边收边打印，就是"打字机效果"。最终的完整消息从 Result() 取。
	for ev := range s.All() {
		p.handle(ev)
	}
	final := s.Result()
	p.summary(final)
	if final.StopReason == ai.StopReasonError || final.StopReason == ai.StopReasonAborted {
		return 1
	}
	return 0
}

// printer 把事件打印到终端：思考是灰色（或带 "[thinking]" 前缀），文本照常输出，工具调用单独一行。
//
// 它不保存消息内容，只靠事件里的增量（delta）往终端追加文字：
// 这和 Web 前端的做法一样，都是"界面 = 按顺序处理事件"。
type printer struct {
	color  bool
	inLine bool // 当前行是否还没换行
}

func newPrinter(color bool) *printer { return &printer{color: color} }

// style 用 ANSI 转义序列给文字上色："\x1b[" + 代码 + "m" 开始，"\x1b[0m" 恢复默认。
func (p *printer) style(code, s string) string {
	if !p.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p *printer) newline() {
	if p.inLine {
		fmt.Println()
		p.inLine = false
	}
}

func (p *printer) handle(ev ai.Event) {
	switch ev.Type {
	case ai.EventThinkingStart:
		p.newline()
		if !p.color {
			fmt.Print("[thinking] ")
			p.inLine = true
		}
	case ai.EventThinkingDelta:
		fmt.Print(p.style("2", ev.Delta)) // 2 = 暗淡
		p.inLine = true
	case ai.EventThinkingEnd, ai.EventTextEnd:
		p.newline()
	case ai.EventTextStart:
		p.newline()
	case ai.EventTextDelta:
		fmt.Print(ev.Delta)
		p.inLine = true
	case ai.EventToolCallStart:
		p.newline()
	case ai.EventToolCallEnd:
		tc := ev.ToolCall
		line := fmt.Sprintf("→ 工具调用 %s(%s)  id=%s", tc.Name, tc.Arguments, tc.ID)
		if tc.ArgumentsError != "" {
			line += "  参数错误: " + tc.ArgumentsError
		}
		fmt.Println(p.style("36", line)) // 36 = 青色
	}
}

func (p *printer) summary(m *ai.AssistantMessage) {
	p.newline()
	u := m.Usage
	line := fmt.Sprintf("[%s] stopReason=%s  input=%d output=%d (reasoning=%d) cacheRead=%d cacheWrite=%d",
		m.Model, m.StopReason, u.Input, u.Output, u.Reasoning, u.CacheRead, u.CacheWrite)
	fmt.Fprintln(os.Stderr, p.style("2", line))
	if m.ErrorMessage != "" {
		fmt.Fprintln(os.Stderr, p.style("31", "错误: "+m.ErrorMessage))
	}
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
