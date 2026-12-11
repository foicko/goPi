# 第 1 课：全景：Harness 核心结构、一条消息的调用链与分层设计动机

[目录](../gopi-tour.md) · 下一课：`ai` 的类型（待写）

> 2026-11-24 重写 · 聚焦 Agent Harness 核心结构与设计动机，不涉及 Web UI、HTTP/SSE 与 CLI 接线细节。

---

## 一、这一部分的结构与调用链

在动手读具体函数之前，先把 goPi 的 **Agent Harness 核心**看成一台四层机器：越往下越靠近无状态的 LLM 接口和协议格式，越往上越靠近长任务编排（会话树、压缩、重试、Skills、工具）。

### 1.1 四层包结构：依赖只朝下

![goPi Harness 核心包分层](../images/gopi-lesson1-packages.svg)

用 `go list -f '{{join .Imports " "}}' ./<包>` 可以验证每一层的直接依赖：

| 层 | 包 | 它负责什么，又刻意不知道什么 |
|---|---|---|
| 外部调用方 | CLI / Web / 测试（本系列不展开） | 只认识 `protocol.Runner` 接口，把用户输入喂进来、把事件和审批接出去 |
| 编排与能力层 | `coding`、`session`、`tools` | 把通用循环变成完整的 Coding Harness：`AgentSession`（会话持久化、自动重试、自动压缩、Skills/模板展开）、JSONL v3 会话树、工具实现与 `env.Env` 抽象 |
| 核心引擎层 | `agent` | `Agent` 状态机 + `runLoop` 两层循环 + 工具执行链；**只 import `ai` 和 `protocol`**，不知道有文件、有会话文件、有 HTTP 服务 |
| 契约与协议层 | `protocol`、`ai`、`ai/providers/*` | 对外统一契约（`Runner` / `RunIO`）、统一消息与 `EventStream`、历史清洗 `TransformMessages`，以及具体模型客户端 |

对应 pi 的结构：`ai` ↔ `packages/ai`，`agent` ↔ `packages/agent`，`coding` / `session` / `tools` ↔ `packages/coding-agent` 的 core。

### 1.2 一条消息穿过核心的调用链

![一条消息穿过 Harness 核心的调用链](../images/gopi-lesson1-message-flow.svg)

不管上层是命令行、Web 服务还是单元测试，只要一条用户消息进入 Harness，走的都是同一条主干：

1. **契约入口**：调用方调用 `runner.Run(ctx, req, io)`（唯一入口 `protocol.Runner`）。
2. **工程外壳 `coding.AgentSession.Run`**：
   - 占位独占锁（同一会话一次只能跑一个任务）；
   - 补写上次失败未落盘的消息、记录模型/思考强度变更；
   - `prepareUserMessage` 展开开头的 `/skill:name` / `/template args` 并缩放图片附件；
   - 包装 `io.Emit` 拦截 `message_end` 写入 `session` 会话树，并订阅 `agent` 内部事件同步排队与重试计数；
   - `checkBeforePrompt` 检查上下文是否已超阈值，必要时先压缩；
   - 调 `agent.Agent.Run` 启动真正的主循环；
   - 循环结束后进入 `handlePostAgentRun` 外层循环（429/529 自动重试、溢出压缩后 `Continue` 重跑、补跑末尾晚到的插话）。
3. **核心状态机 `agent.Agent.Run` → `runLoop`**：
   - 检查运行状态、拷贝状态快照、通过 `BeforeToolCall` 把 `io.Approve` 接进工具审批；
   - 进入两层循环：不断调 `streamAssistantResponse` 请求模型，若模型发起工具调用则走 `executeToolCalls`（通过 `tools/` 在 `env.Env` 里读写或执行）。
4. **底层协议出口 `ai.Registry.Stream`**：
   - 根据 `Model.API` 选出对应的 `ai.Provider`（Anthropic Messages / OpenAI Responses / Faux），返回一条 `*ai.EventStream`。
5. **三条反向/穿透通道**：
   - **事件流向上**：所有过程事件经 `io.Emit` 原路逐层送出；
   - **审批回调向上**：危险工具执行前经 `io.Approve` 阻塞询问决定；
   - **中断信号向下**：`ctx` 取消一路穿透 `AgentSession` → `agent` → HTTP 请求与工具子进程。

---

## 二、为什么这样设计？

在逐行看代码之前，先理解四条贯穿全仓的设计决定：

### 2.1 为什么依赖必须单向朝下，且 `agent` 绝不碰 `net/http` 和磁盘？

Agent 核心逻辑最容易在“网络断流、并发工具、审批中途取消、超长截断”这些边界出错。如果 `agent` 里直接耦合了 HTTP 句柄、终端输入或真实磁盘路径，你就没法低成本、确定性地测试这些边界条件。

goPi 的底线是：**`agent` 只依赖 `ai` 和 `protocol`**，文件操作全部通过 `tools/env.Env` 注入（测试用内存盘 `env.Memory`），模型请求全部通过 `ai.Provider` 注入（测试用假模型 `ai/providers/faux`）。甚至在 `agent/deps_test.go` 里专门写了 `TestNoHTTPDependency` 来防止 `net/http` 被间接带进核心。

### 2.2 为什么用 `protocol.Runner`（`Run(ctx, req, io)`）做依赖倒置？

因为“怎么驱动”和“跑什么核心逻辑”必须彻底分开：
- 调用方不需要知道里面包了几层（`AgentSession` 包 `Agent`），它只传三个正交参数：**`req` 决定跑什么、`ctx` 决定何时停、`io` 决定事件往哪发以及审批问谁**。
- **`Runner.Run` 返回值 `error` 的语义刻意收窄**：只在“根本没能开始”（例如已经在运行、参数为空、缺配置）时返回 `error`（此时一个事件都不发）；而**模型调用报错、用户中途中断都不是 `Run` 的 `error`**，它们是对话历史里的一条正常产物（`StopReason` 为 `error` / `aborted` 的 `AssistantMessage`），照常走完 `turn_end` / `agent_end` 事件序列。

### 2.3 为什么要把 `agent.Agent` 和 `coding.AgentSession` 拆成两层？

- **`agent.Agent` 是通用循环引擎**：只负责单次运行锁、维护内存消息切片、在 `runLoop` 中执行“请求模型 ↔ 执行工具 ↔ 检查插话/追加队列”。它不知道什么是 JSONL 会话树、什么是 Skills、什么是 429 指数退避重试或上下文压缩。
- **`coding.AgentSession` 是编码场景的长任务外壳**：它在 `agent.Agent` 外面再包一层，把“持久化（`message_end` 落盘）、自愈（自动重试 + 溢出压缩重跑）、提示词扩展（System Prompt + Skills + 图片缩放）、编码审批策略（`NeedsApproval`）”全部收拢在这一层。

拆开的好处是：`agent` 核心代码只有几百行、非常纯净；而长任务的各种恢复循环留在 `AgentSession`，互不污染。

### 2.4 为什么 `ai.Provider.Stream` 约定“永不返回 `nil`，错误也装进 `EventStream`”？

如果“配置错了 / 找不到协议”返回 `nil, err`，而“流读到一半断网”在流里面发 `EventError`，调用方 `streamAssistantResponse` 就必须写两套截然不同的错误处理分支。

所以 `ai.Provider` 统一约定：**任何失败（哪怕请求根本没发出去）都要立刻返回一个可读完的 `*ai.EventStream`**，内部通过 `ErrorStream` 发出 `EventError` 并产出一个 `StopReason == StopReasonError` 的 `AssistantMessage`。这样上层永远只有一条消费流水线。

---

## 三、逐一介绍源码

建立完上面的心智图后，我们按调用链从上到下精读下面 6 处核心代码。

> **本课阅读清单**：
> - `protocol/protocol.go` 的 `RunRequest`、`RunIO`、`Runner`
> - `coding/agent_session.go` 的 `Run`
> - `agent/agent.go` 的 `Run`、`runPromptMessages`
> - `ai/retry.go` 的 `Header` 与 `agent/deps_test.go` 的 `TestNoHTTPDependency`
> - `ai/provider.go` 的 `Provider`、`Registry.Stream`、`ErrorStream`

### 3.1 契约边界：`protocol.Runner`、`RunRequest` 与 `RunIO`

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

- `RunRequest` 只带本次新发的 `Prompt`，历史消息由实现者（`AgentSession` / `Agent`）自己维护，防止调用方误传或篡改历史。
- `RunIO.Emit` 要求同步返回，且并发执行工具时可能从多个 goroutine 调用；`RunIO.Approve` 在危险工具执行前阻塞等待决定，`ctx` 取消时必须立刻返回 `ctx.Err()`。
- 除了 `Runner`，`protocol/protocol.go` 还定义了一系列小接口（如 `Compactor`、`Brancher`、`Queuer`、`Forker`），让上层按需检测可选能力，而无需把主接口做胖。

### 3.2 长任务工程外壳：`coding.AgentSession.Run`

看 `coding/agent_session.go` 的 `Run`（第 156–233 行），它是如何把持久化、输入预处理、压缩和重试“套”在 `agent.Run` 外面的：

```go
// coding/agent_session.go
func (s *AgentSession) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if !s.begin() {
		return agent.ErrAlreadyRunning
	}
	defer s.end()
	s.mu.Lock()
	s.lastAssistant, s.persistErr = nil, nil
	s.mu.Unlock()
	for len(s.unsaved) > 0 {
		if _, err := s.session.AppendMessage(s.unsaved[0]); err != nil {
			return fmt.Errorf("上次的会话记录仍无法保存，请检查目录权限或重新打开会话：%w", err)
		}
		s.unsaved = s.unsaved[1:]
	}
	if err := s.recordSettings(); err != nil {
		return err
	}
	// 展开 /skill:名字 和 /模板名、缩放图片（pi 的 _preparePrompt）。会话文件里记的是展开之后的消息。
	if req.Prompt != nil {
		req.Prompt = s.prepareUserMessage(req.Prompt)
	}
```

前半段做足了防御与准备：
1. **`s.begin()` / `defer s.end()`**：独占锁，保证同一会话不会同时跑两个 `Run` 或边 `Compact` 边 `Run`。
2. **补写 `s.unsaved`**：如果上一次运行途中磁盘写失败，先把残留消息补写进 JSONL 树再继续；`recordSettings()` 把模型/思考强度变更写进会话文件。
3. **`prepareUserMessage`**：在消息进入 `agent` 和写入会话文件**之前**，就完成 `/skill:name`、`/template` 展开与图片缩放。

接着看 `Run` 的后半段（拦截输出 + 驱动 `agent` + 运行后循环）：

```go
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	output := io.Emit
	io.Emit = func(ev any) {
		if end, ok := ev.(agent.MessageEnd); ok {
			if s.persistErr != nil {
				s.unsaved = append(s.unsaved, end.Message)
			} else {
				if _, err := s.session.AppendMessage(end.Message); err != nil {
					s.persistErr = err
					s.unsaved = append(s.unsaved, end.Message)
					cancel()
				}
			}
		}
		if output != nil {
			output(ev)
		}
	}

	unsubscribe := s.agent.Subscribe(func(ev agent.Event) { s.handleEvent(ev, io) })
	defer unsubscribe()
	s.openQueue(io)
	defer s.closeQueue(ctx, true)

	// 发新消息之前先看一眼：上下文已经超过阈值的话，先压缩再发。
	s.checkBeforePrompt(ctx, io)

	if err := s.agent.Run(ctx, req, io); err != nil {
		return err
	}
	for {
		for s.handlePostAgentRun(ctx, io) {
			if err := s.agent.Continue(ctx, io); err != nil {
				return err
			}
		}
		if s.closeQueue(ctx, false) {
			break
		}
		if err := s.agent.Continue(ctx, io); err != nil {
			return err
		}
	}
```

- **装饰 `io.Emit` 落盘**：只在 `agent.MessageEnd` 到来时才追加写入 JSONL 文件（流式中间态不写盘）；万一磁盘写入出错，立刻记入 `unsaved` 并 `cancel()` 中止后续生成。
- **先 `checkBeforePrompt`，再 `s.agent.Run`**：发送前就超过压缩阈值时先自动压缩；随后才启动核心循环。
- **`for` + `handlePostAgentRun` 外层自愈循环**：`agent.Run` 返回后，若遇到可重试错误（429/529）或上下文溢出/可恢复 `length` 截断，`handlePostAgentRun` 会等待/压缩并返回 `true`，通过 `s.agent.Continue` 重跑；全部完成后 `closeQueue(ctx, false)` 再兜底检查一次末尾抢跑到达的插话消息。

### 3.3 核心状态机入口：`agent.Agent.Run`

```go
// agent/agent.go
func (a *Agent) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if req.Prompt == nil {
		return errors.New("agent: RunRequest.Prompt is nil")
	}
	prompt := *req.Prompt // 复制，不改调用方的消息
	if prompt.Timestamp == 0 {
		prompt.Timestamp = time.Now().UnixMilli()
	}
	return a.runPromptMessages(ctx, io, []ai.Message{&prompt}, false)
}

func (a *Agent) runPromptMessages(ctx context.Context, io protocol.RunIO, msgs []ai.Message, skipInitialSteeringPoll bool) error {
	return a.runWithLifecycle(ctx, io, skipInitialSteeringPoll, func(ctx context.Context, c Context, cfg LoopConfig, emit EmitFunc) error {
		RunAgentLoop(ctx, msgs, c, cfg, emit)
		return nil
	})
}
```

- **值拷贝 `prompt := *req.Prompt`**：保护调用方的入参不被内部补全 `Timestamp` 的逻辑修改。
- **`runWithLifecycle`**：这是 `Agent` 自己的运行外壳（加 `a.running` 锁、拷贝 `a.state` 上下文、将 `io.Approve` 接入 `BeforeToolCall` 钩子、并在结束或 panic 时确保状态复位），再把纯净的副本交给无状态的 `RunAgentLoop`。

### 3.4 守护分层边界：`ai.Header` 与 `TestNoHTTPDependency`

光在文档里写“`agent` 不许依赖 `net/http`”很容易在后续改动中悄悄失效。2026-11-18 检查时就发现过：`ai/retry.go` 为了读取 `Retry-After` 响应头接收了 `http.Header`，结果导致 `net/http` 顺着 `agent → ai` 的导入链渗进了 `agent`！

修法体现了典型的 Go 接口哲学——**接口定义在使用方，而不是实现方**：

```go
// ai/retry.go
type Header interface {
	Get(key string) string
}

func RetryAfterHeader(headers Header) time.Duration { ... }
```

`ai` 只需要“按名字取一个请求头”，就自己声明只有 `Get` 方法的最小接口 `Header`。标准库的 `http.Header` 天然满足它，但 `ai` 彻底摆脱了对 `net/http` 的编译期依赖。

同时把文档规则变成自动化测试守门：

```go
// agent/deps_test.go
func TestNoHTTPDependency(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list 不可用：%v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if pkg == "net/http" || strings.HasPrefix(pkg, "net/http/") {
			t.Fatalf("agent 的依赖里出现了 %s；HTTP 只能出现在 ai/providers、server、cmd 里", pkg)
		}
	}
}
```

### 3.5 统一模型协议出口：`ai.Provider`、`ai.Registry` 与 `ErrorStream`

```go
// ai/provider.go
type Provider interface {
	Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream
}

type Registry map[string]Provider

func (r Registry) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	p, ok := r[model.API]
	if !ok {
		// 即使配置错了也遵守 Provider 的约定：返回一个以 error 消息结束的流，而不是 nil 或 panic。
		return ErrorStream(ctx, model, fmt.Errorf("no provider registered for API %q", model.API))
	}
	return p.Stream(ctx, model, conv, opts)
}
```

- `Registry` 本身也是 `Provider`，按 `model.API`（`anthropic-messages` / `openai-responses`）路由到对应客户端，是后续“会话中途切换模型与协议”的结构基础（第 15 课）。
- 当 `model.API` 未注册时，`ErrorStream` 直接在后台 goroutine 发出一条 `EventError` 并产出一个 `StopReasonError` 消息，履行“流永不为 `nil`”的契约。

---

## 四、先跳过

以下细节在后续对应课程中展开，本课先只把握它们在主干上的位置：
- `ai` 密封接口与按 `type`/`role` 分派的 JSON 编解码（第 2 课）
- `EventStream` 无缓冲通道 + `iter.Seq` 背压设计（第 3 课）
- `runLoop` 两层循环与 `executeToolCalls` 工具执行链（第 6、7 课）
- `AgentSession` 的队列同步、自动重试与压缩切点算法（第 8、13、14 课）

---

## 五、自己跑一跑 & 检验问题

```powershell
# 1. 验证 agent 包绝对没有直接或间接引入 net/http
go test ./agent -run TestNoHTTPDependency -v

# 2. 免 Key 用假模型跑通整条 Harness 核心并检查 30 条事件契约
go run ./cmd/gopi -demo -json -yes -p "hi" | go run ./cmd/eventcheck
```

### 检验问题

1. 为什么 `agent.Agent` 和 `coding.AgentSession` 要拆成两层，而不是直接把重试、压缩和 JSONL 写盘塞进 `runLoop`？
2. `protocol.Runner.Run` 返回的 `error` 和模型调用返回 529 / 用户点击中断有什么本质区别？分别体现在哪里？
3. 如果想给 `ai` 加一个“只读接口”对接外部对象（就像 `ai/retry.go` 里的 `Header`），为什么接口要写在 `ai` 包里而不是外部包里？`ErrorStream` 又帮上层调用方省掉了什么麻烦？

[目录](../gopi-tour.md) · 下一课：`ai` 的类型（待写）
