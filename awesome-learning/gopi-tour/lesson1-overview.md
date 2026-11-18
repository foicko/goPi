# 第 1 课：全景：一条消息怎么走到模型、又怎么回来

[目录](../gopi-tour.md) · 下一课：`ai` 的类型（待写）

> 2026-11-18 · 来源：用户说"提交一下，然后开始 Lesson"，按 [gopi-tour.md](../gopi-tour.md) 的顺序从第 1 课开始。

**读**（只读下面这些函数，其余的先跳过）：

- [cmd/gopi/main.go](../../cmd/gopi/main.go) 的 `run`（第 84 行起）
- [cmd/gopi/print.go](../../cmd/gopi/print.go) 的 `printMode`（第 31–75 行）
- [protocol/protocol.go](../../protocol/protocol.go) 的 `RunRequest`、`RunIO`（第 95–108 行）和 `Runner`（第 277 行）
- [server/server.go](../../server/server.go) 的 `handlePrompt`（第 389 行），[server/session.go](../../server/session.go) 的 `Prompt`（第 142 行）和 `operate`（第 380 行）
- [cmd/gopi/settings.go](../../cmd/gopi/settings.go) 的 `settingsProvider`（第 62 行）和 `settingsRunner.Run`（第 133 行）
- [ai/provider.go](../../ai/provider.go) 的 `Provider` 和 `Registry.Stream`

## 1.1 包的分层：依赖只朝下

![goPi 的包分层](../images/gopi-lesson1-packages.svg)

用 `go list -f '{{join .Imports " "}}' ./<包>` 可以亲手验证这张图。每一层只 import 它下面的层：

| 层 | 包 | 它知道什么 |
|---|---|---|
| 入口 | `cmd/gopi` | 什么都 import，负责把零件**接起来**（flag → 设置 → 会话 → runner → 打印模式或 Web 服务）。浏览器端的 `web/` 不是 Go 包，它通过 HTTP 和 SSE 和服务器说话 |
| 运行时 | `server`、`config` | `server` 只 import `ai`、`config`、`protocol`，**不 import `agent`、`coding`、`tools`**（用 `go list -deps ./server` 查，一个都没有） |
| 编码 agent | `coding`、`session`、`tools` | 把通用的 agent 变成"编码助手"：工具、system prompt、会话文件、重试、压缩 |
| agent 核心 | `agent` | 只 import `ai` 和 `protocol`，不知道有文件、有 HTTP 服务、有浏览器 |
| 基础 | `protocol`、`ai`、`ai/providers/*` | 消息和事件的类型、`Runner` 接口、各家模型 API 的客户端 |

对应 pi 的结构：`ai` ↔ packages/ai，`agent` ↔ packages/agent，`coding`/`session`/`tools` ↔ packages/coding-agent 的 core，`server` + `web/` 取代了 pi 的 TUI（packages/coding-agent 的 modes/interactive）。

**为什么 `server` 不 import `agent`？** 因为它只需要一个能"跑一次"的东西，这就是 1.3 节的 `protocol.Runner`。好处是：server 的测试可以塞一个假 Runner 进去，不用真的跑 agent；以后换一个 agent 实现，server 一行都不用改。

**守住分层的一个例子**：CLAUDE.md 要求 `go list -deps ./agent` 里没有 `net/http`。写这一课时发现这条规则被悄悄破坏过：`agent` 自己没 import，但 `ai/retry.go` 的 `RetryAfterHeader` 收 `http.Header`、`ai/model_list.go` 的 `ModelListError` 收 `*http.Response`，`net/http` 就经过 `ai` 带进了 `agent`。2026-11-18 的修法：

```go
// ai/retry.go
type Header interface {
	Get(key string) string
}

func RetryAfterHeader(headers Header) time.Duration { ... }
```

- **接口由使用方定义**：`ai` 只需要"按名字取一个头"，就自己声明一个只有 `Get` 的小接口。`http.Header` 恰好有这个方法，所以 providers 里的 `ai.RetryAfterHeader(resp.Header)` 一个字都不用改。这是 Go 的习惯："accept interfaces"，而且接口写在用它的包里，不写在实现它的包里。
- `http.ParseTime` 换成手写的 `parseHTTPDate`（三种 HTTP 日期格式），测试里拿它和 `http.ParseTime` 逐个对照（[ai/retry_header_test.go](../../ai/retry_header_test.go)）。测试文件可以 import `net/http`：`_test.go` 不算进包的依赖。
- `ModelListError` 改成收 `(statusCode, status, body)` 三个普通参数。
- 规则以前只写在文档里，没有检查，所以坏了也没人发现。现在 [agent/deps_test.go](../../agent/deps_test.go) 的 `TestNoHTTPDependency` 跑 `go list -deps .`，看到 `net/http` 就失败。**写在文档里的架构规则，最好变成一个会失败的测试。**

## 1.2 一条消息走过的路

![一条消息的调用链](../images/gopi-lesson1-message-flow.svg)

两个入口、一条主干：

- **命令行**：`main.run` 解析参数 → `printSession` 选会话 → `newSession` 造 `coding.AgentSession` → `runnerFor` 包上 `settingsRunner` → `printMode` 调 `runner.Run`。
- **浏览器**：`POST /api/sessions/{id}/prompt` → `handlePrompt` → `Session.Prompt` 开一个 goroutine 跑 `operate` → `operate` 调 `runner.Run`。

从 `runner.Run` 往下，两个入口走的是**同一条路**：`settingsRunner.Run` → `AgentSession.Run` → `agent.Agent.Run` → `runLoop` → `streamAssistantResponse` → 模型 API。事件沿着 `RunIO.Emit` 一层层原路送回：CLI 那边打印到终端，Web 那边写进事件日志、推给浏览器。

## 1.3 主干的接口：`protocol.Runner`

```go
// protocol/protocol.go
type RunRequest struct {
	Prompt *ai.UserMessage
}

type RunIO struct {
	Emit    func(event any)
	Approve ApproveFunc
}

type Runner interface {
	Run(ctx context.Context, req RunRequest, io RunIO) error
}
```

逐个看这三个参数，它们分别回答"跑什么、怎么停、结果交给谁"：

- **`req`**：这次用户说的话，一条 `ai.UserMessage`。历史不在这里，历史由 agent 自己保存。
- **`ctx`**：中断就是取消它。浏览器点"停止"→ `Session.Abort` 调 `cancel()`；命令行按 Ctrl+C → `signal.NotifyContext` 取消。这个 ctx 一路传到 HTTP 请求和 bash 子进程，所以一次取消能停下所有东西（CLAUDE.md 的不变量"取消一路走 context.Context"）。
- **`io`**：两个回调。`Emit` 是"把一个事件交出去"，agent 不关心事件去哪里；`Approve` 是"这个工具调用能不能执行"，agent 不关心是终端里问的还是浏览器里点的。

这就是**依赖倒置**：agent 不去调用 server，而是 server（或 CLI）把"怎么输出、怎么审批"作为参数交给 agent。于是 `agent` 包里没有一行和终端或 HTTP 有关的代码。

**返回值 `error` 的含义很窄**：只有"根本没开始"才返回 error（已经在运行、没配置 key……），这时一个事件都不发。模型出错、被中断都**不是** Run 的 error，它们是一条 `stopReason` 为 `error`/`aborted` 的 assistant 消息，照常走完事件序列（见 `agent.Agent.Run` 的注释，[agent/agent.go:235](../../agent/agent.go)）。

## 1.4 命令行入口：`printMode`

```go
// cmd/gopi/print.go
var mu sync.Mutex
emit := func(ev any) {
	mu.Lock()
	defer mu.Unlock()
	out.handle(ev)
}

gate := &protocol.ApprovalGate{Needs: coding.NeedsApproval, Ask: terminalAsk(bufio.NewReader(os.Stdin), color)}
if c.yes {
	gate.Needs = func(string) bool { return false }
}

prompt := &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: c.prompt}}, Timestamp: time.Now().UnixMilli()}
err := runner.Run(ctx, protocol.RunRequest{Prompt: prompt}, protocol.RunIO{Emit: emit, Approve: gate.Approve(emit)})

settled := protocol.AgentSettledEvent{Aborted: ctx.Err() != nil}
if err != nil {
	settled.ErrorMessage = err.Error()
}
emit(settled)
```

- **`emit` 加锁**：并行执行工具时，多个 goroutine 会同时发事件。不加锁的话，两个工具的输出会在终端上交错成一行。`out` 是 `printer`（给人看的彩色输出）或 `jsonSink`（`-json`，一行一个 Envelope）。
- **`ApprovalGate`**：`Needs` 决定哪些工具要问（`coding.NeedsApproval`：除了 read/grep/find/ls 都要问），`Ask` 决定怎么问（这里是从 stdin 读 y/n）。`-yes` 把 `Needs` 换成"永远不用问"。Web 端用的是同一个 `ApprovalGate`，只是 `Ask` 换成"发事件、等浏览器 POST /approve"。
- **`agent_settled` 由运行时发，不由 agent 发**：Run 返回之后 CLI 自己补一个。原因是只有运行时知道"这次操作真的全部结束了"（包括重试、压缩），前端看到它才把"运行中"的状态去掉。

## 1.5 浏览器入口：`Session.Prompt` 和 `operate`

```go
// server/session.go
func (s *Session) Prompt(text string, images []ai.ImageContent) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errRunning
	}
	...
	ctx, cancel := s.startLocked()
	s.mu.Unlock()

	prompt := userMessage(text, images)
	go s.operate(ctx, cancel, func(ctx context.Context, io protocol.RunIO) error {
		return s.runner.Run(ctx, protocol.RunRequest{Prompt: prompt}, io)
	})
	return nil
}
```

和 CLI 最大的不同是那个 **`go`**：HTTP 处理函数不能等 agent 跑完（可能要几分钟），所以 `Prompt` 开一个 goroutine 就返回，`handlePrompt` 马上回 202 Accepted。结果全部通过 SSE 事件流送达。

- **`s.running` 检查在锁里**：两个 prompt 同时到达，只有一个能把 `running` 从 false 改成 true，另一个得到 `errRunning`，HTTP 层回 409。
- **ctx 来自 `context.Background()`**（见 `startLocked`），而不是 HTTP 请求的 ctx：浏览器关掉页面，请求的 ctx 就取消了，但 agent 应该继续跑。agent 和 HTTP 连接是解耦的，重新打开页面时用 `Last-Event-ID` 补发错过的事件。

`operate` 收尾的那一段：

```go
s.mu.Lock()
s.running = false
s.cancel = nil
s.emitLocked(settled)
...
close(s.done)
s.mu.Unlock()
```

`running = false` 和发出 `agent_settled` 在**同一把锁**里：浏览器一收到 settled 就可以发下一条消息，不会撞上 409；新一次运行的 `agent_start` 也不可能插到这个 settled 前面。这种"状态改变和通知必须原子地一起发生"的写法，后面第 16 课还会再见到。

## 1.6 从 Runner 到模型：两层"包装"

`runnerFor` 返回的不是 `AgentSession` 本身，而是包了一层的 `settingsRunner`：

```go
// cmd/gopi/settings.go
func (r *settingsRunner) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	res, err := r.resolve()
	if err != nil {
		return err
	}
	return r.sess.Run(context.WithValue(ctx, requestKey{}, res.Key), req, io)
}
```

`resolve` 每次运行前重新读设置：用户在设置页面改了 key 或模型，已经打开的会话从下一条消息起就生效。key 放进 ctx 带下去，到了最底层的 provider 再取出来：

```go
// cmd/gopi/settings.go 的 settingsProvider
key, _ := ctx.Value(requestKey{}).(string)
registry := ai.Registry{
	ai.APIAnthropicMessages: &anthropic.Client{APIKey: key},
	ai.APIOpenAIResponses:   &openai.Client{APIKey: key},
}
return registry.Stream(ctx, m, conv, opts)
```

```go
// ai/provider.go
type Registry map[string]Provider

func (r Registry) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	p, ok := r[model.API]
	if !ok {
		return ErrorStream(ctx, model, fmt.Errorf("no provider registered for API %q", model.API))
	}
	return p.Stream(ctx, model, conv, opts)
}
```

- `Registry` 就是一个 map：模型的 `API` 字段（`anthropic-messages` 或 `openai-responses`）决定用哪个客户端。这就是"会话中途可以换协议"的入口（第 19 课）。
- **找不到也不返回 nil**：`ErrorStream` 造一个"只有一个 error 事件"的流。`Provider` 的约定是永远返回一个能读完的流，调用方（`streamAssistantResponse`）因此不需要特殊处理 nil，失败和成功走同一条路。
- 为什么 key 走 ctx 而不是存在 Client 里？一次运行里所有请求（包括压缩时生成摘要的那次）都用**运行开始时**取到的同一个 key，运行中途改设置不会让前后两个请求用上不同的 key。

中间那层 `AgentSession.Run`（写会话文件、自动重试、压缩、插话队列）是第 13、14、8 课的内容；`Agent.Run` → `runLoop` → `streamAssistantResponse` 是第 6、7 课。本课只要记住它们**都实现同一个 `protocol.Runner`**，一层包一层，每层只加自己的那件事。

## 先跳过

- `AgentSession.Run` 里重试、压缩、队列的三层循环（第 8、13、14 课）
- `runLoop` 的内部（第 6 课）和工具执行（第 7 课）
- `ApprovalGate` 的"总是允许"记忆（第 15、16 课）
- `operate` 里收缩事件日志的那段（`replayEventLimit`，第 16 课）
- 设置文件的格式和 `config.Store.Resolve`（第 15 课）

## 自己跑一跑

```powershell
go run ./cmd/gopi -demo -json -yes -p "hi" | go run ./cmd/eventcheck
```

`-demo` 用假模型，不联网也不要 key。去掉 `| go run ./cmd/eventcheck` 可以直接看事件流：先是 `agent_start`，最后一行是 CLI 自己补的 `agent_settled`。

## 检验问题

1. `server` 包一个 `agent`、`coding` 都没有 import，那它是怎么让 agent 跑起来的？如果明天要写一个 Telegram 机器人当第三个入口，最少要实现哪些东西？
2. 用户在浏览器里点了"停止"。从 `handleAbort` 开始，说出这个信号经过哪几层到达正在运行的 bash 子进程。为什么 `Session.Prompt` 用 `context.Background()` 造 ctx，而不是用 HTTP 请求的 `r.Context()`？
3. 模型 API 返回 529（过载），`runner.Run` 会返回 error 吗？CLI 最后打印的 `agent_settled` 里 `errorMessage` 是什么？（提示：看 1.3 节"返回值 `error` 的含义很窄"，再想想 `AgentSession` 的自动重试。）

[目录](../gopi-tour.md) · 下一课：`ai` 的类型（待写）
