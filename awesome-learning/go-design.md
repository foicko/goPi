# pi 的概念在 Go 里怎么写

TypeScript 写法到 Go 惯用法的对应：做了哪些选择，踩了哪些坑。完整的推导在 [阶段 0 笔记](../docs/notes/00-overview.md)，这里只记结论。

## 联合类型：封闭接口 + 按 `type` 字段分发解码

> 2026-11-13 · 来源：T0.2

- `type Content interface{ isContent() }`。接口带一个未导出的方法，包外的类型就无法实现它。每种块是一个独立的结构体。
- 解码：`decodeContent` 先只读 `type`，再 switch 到具体类型。**ai 层遇到未知的 `type` 报错**。编码：每种块的 `MarshalJSON` 把 `type` 字段加回去。
- 消息角色用同样的做法。**agent/会话层容忍未知角色**（保留成 `RawMessage`），因为应用可以加自定义角色。
- Go 不检查 type switch 或枚举 switch 是否穷尽。补救办法：`default` 分支报错、测试数据覆盖每种类型、用 linter（`go-check-sumtype` / `exhaustive`）。

实验：[docs/notes/_experiments/union](../docs/notes/_experiments/union/union_test.go)

## 事件流：内部 channel，对外 `iter.Seq`，break 即取消

> 2026-11-13 · 来源：T0.3

- provider 同步返回 `*Stream`，在后台 goroutine 里干活（和 pi 的结构一样）。消费者写 `for ev := range s.All()`。`All()` 里的 `defer cancel()` 让 break 出循环时取消生产者。
- **生产者每次发送都要同时 `select` 等 `ctx.Done()`。** 只写 `ch <- e` 的话，消费者不读了，生产者就永远卡住。实验里跑 100 次泄漏了 100 个 goroutine。
- **最终消息不能依赖最后一个事件送达。** `ctx` 取消后，`select` 里的 `ch <- e` 和 `<-ctx.Done()` 同时就绪，Go 随机选一个，`error` 事件可能丢掉。用 `-count 200` 跑测试复现出了 nil panic。修正：`produce` 返回最终消息，goroutine 在 `close(ch)` 之前把它写进 `s.final`。close 先于消费者的 range 结束，所以读它不需要锁。
- 错误进事件和消息（`StopReason` 为 error/aborted），不走 `error` 返回值。用 `ctx.Err() != nil` 区分中断和错误。

实验：[docs/notes/_experiments/stream](../docs/notes/_experiments/stream/stream_test.go)

相关：`study/01-ai-types/event-stream.ts` 开头的导读；[llm-provider-pitfalls.md](llm-provider-pitfalls.md) 的"provider 的统一结构"

## 阶段 1 实现里的几个决定：事件不带 partial、参数存原文、增量先进 Builder

> 2026-11-13 · 来源：实现 T1.1–T1.7（用户要求 Claude 完成阶段 1）

- **事件不带 `partial`。** pi 每个事件都带着"到目前为止的完整消息"。在 Go 里那是生产者 goroutine 正在修改的对象，交给消费者读就是数据竞争。所以 `ai.Event` 只带增量、块结束时的完整内容，以及 done/error 时的最终消息（此后不再修改）。需要实时完整状态的一方自己按事件累积，这和"UI = reduce(events)"是同一个思路。
- **事件用扁平结构体，内容块和消息用封闭接口。** 取决于怎么用：事件总是 `switch ev.Type` 消费，并原样序列化给浏览器，带 `omitempty` 的扁平结构体最省事；内容块各类型的字段差别很大，适合分成不同的类型。
- **`ToolCall.Arguments` 用 `json.RawMessage`。** 保留模型给出的原文：Inspector 显示的就是它，回放时原样嵌进 `input`，工具可以直接解码进参数结构体。不是合法 JSON 对象时变成 `{}` 加 `ArgumentsError`，和 pi 一样。
- **流式增量先累积在 `strings.Builder` 里。** 内容块是值类型，每个 delta 都写 `Content[i] = TextContent{Text: old+delta}` 的话，长回复是 O(n²) 的复制。块结束时才写回；流中途断开时，`flushOpen` 把没结束的块写回，部分内容不会丢。
- **`EventStream` 加了两道保险。** 生产者 panic 或返回 nil 时，变成一条 StopReason 为 error 的消息，而不是让进程崩溃或让 `Result()` 返回 nil。
- **SSE 解析器的细节。** `bufio.Scanner` 默认单行上限 64KB，Responses 的 `response.completed` 可能超过，所以上限调到 16MB。行以单独的 `\r` 结尾时，要多读一个字节才能判断后面是不是 `\n`；`iotest.OneByteReader` 能暴露这类缓冲区边界上的问题。

相关：[docs/notes/01-anthropic-provider.md](../docs/notes/01-anthropic-provider.md)、`ai/event.go`、`ai/stream.go`、`ai/providers/anthropic/stream.go`、`ai/sse/sse.go`

## Runner 接口：`Run(ctx, req, io)` 加回调，而不是 `Prompt` / `Abort` / `Approve` 三个方法

> 2026-11-13 · 来源：最初定义 agent 和前端之间的接口时（早期方案曾考虑 `Prompt` / `Abort` / `Approve` 三个方法）

```go
type Runner interface { Run(ctx context.Context, req RunRequest, io RunIO) error }
type RunIO struct { Emit func(event any); Approve ApproveFunc }
```

- **中断 = 取消 ctx**：Go 里取消本来就沿着 ctx 传（HTTP → agent → provider → 工具子进程），单独的 `Abort()` 方法还得自己维护"当前运行"的取消函数和锁。
- **审批 = 一个会阻塞的回调**：agent 写起来是普通的顺序代码（`d, err := io.Approve(ctx, req)`），不用在 agent 内部维护"等待中的审批表"让另一个 goroutine 的 `Approve()` 方法去查。等待和超时都由运行时负责。
- **agent 不需要是并发安全的**：所有交互都发生在 `Run` 的调用栈里，运行时保证同一时刻只有一个 `Run`。
- 这和 pi 的 `agentLoop(prompts, context, config, signal)` 是同一个形状：`config` 里的 `beforeToolCall`、`getSteeringMessages` 就是回调，`signal` 就是 ctx。pi 的 `Agent` 类再在外面包一层状态（队列、监听者），对应 goPi 的 server 会话运行时。
- 放在 `protocol` 包而不是 `server` 包：CLI 和评测也要驱动 agent，不应该为了一个接口去依赖 HTTP 服务端。

相关：[protocol/protocol.go](../protocol/protocol.go)、`study/03-agent-loop/agent-loop.ts` 的 `agentLoop`

## 手写 Myers diff 代替 jsdiff

> 2026-11-13 · 来源：实现 `tools/diff`（批次 1）时

pi 的 edit 工具用 npm 包 `diff`（jsdiff）生成展示用的 diff。goPi 手写了 Myers 1986 年的 O(ND) 算法（N 是两份文本的总行数，D 是编辑距离），约 100 行：

- 把两份文本看成网格上的路径：向右是删除一行，向下是插入一行，两行相同时可以免费走对角线（"蛇"）。
- 对每个编辑距离 d = 0, 1, 2…，记录每条对角线 k = x − y 上能走到的最远 x（数组 `v`）。第一次走到右下角时的 d 就是最少编辑数。
- 每轮的 `v` 都存一份快照，找到终点后倒着走回去，还原出具体的删除 / 插入。
- 实际编辑通常只改几行，所以先剥掉公共的头尾再跑算法；2 万行的文件改一行约 1.4ms。

两个和 jsdiff 对齐的细节：每行带着自己的 `"\n"` 比较（所以文件末尾有没有换行算不同的行）；一处修改里删除行总是排在插入行前面。测试用随机输入和动态规划求的 LCS 长度对比，验证结果是最短的。

相关：[tools/diff/diff.go](../tools/diff/diff.go)、`study/04-tools/edit-diff.ts` 的 `generateDiffString`

## agent 循环移植时和 pi 不一样的四处

> 2026-11-14 · 来源：Claude 按 pi 的 agent-loop.ts / agent.ts 写 `agent/` 包时

1. **钩子出错不让整个运行失败**。pi 的 transformContext 等钩子抛异常时，运行直接中止，由 Agent 的 `handleRunFailure` 补一串收尾事件。如果钩子是在回合中间失败的，补出来的序列可能不满足事件契约。Go 里钩子返回 error，循环就地把它变成一条 stopReason 为 error 的 assistant 消息，走正常的"出错退出"路径（`agent/loop.go` 的 `emitFailedResponse`）。`handleRunFailure` 只在 panic 时用。
2. **中断后不 break，剩下的工具调用当轮补齐结果**。`prepareToolCall` 一开头就检查 `ctx.Err()`，剩下的调用立刻得到 "Operation aborted"。工具执行期间被中断时，这一回合收尾后直接 `agent_end`，不再像 pi 那样多请求一次模型、拿回一条空的 aborted 消息（`runLoop` 的"退出条件 2"，契约规则 15）。
3. **并行工具的事件要加锁排队**。pi 是单线程，`await emit(...)` 天然有序。Go 里并行执行的工具会在多个 goroutine 里同时 emit，所以 `Agent.processEvent` 用 `emitMu` 串行化：状态更新和通知订阅者按同一个顺序发生。
4. **工具返回后的迟到 update 用一把锁挡住**。pi 用 `acceptingUpdates` 标志，再 `await` 已经发出的 update。Go 里 `executePreparedToolCall` 的 update 回调在锁里检查标志并发事件，Execute 返回后在锁里关掉标志，所以 `tool_execution_update` 不会排在 `tool_execution_end` 后面（测试：`TestUpdatesNeverFollowEnd`）。

另外两处小差别：`durationMs` 至少记 1 毫秒，因为 0 在契约里表示"没执行"；pi 的 finishTurn / prepareNextTurn / prepareRequest 三个钩子暂时没有移植，阶段 5 需要时再加。

相关：`agent/loop.go`、`agent/tool_execution.go`、`agent/agent.go`、[docs/event-contract.md](../docs/event-contract.md)

阶段 4（会话文件、自动重试）和 pi 不一样的地方记在 [sessions-and-retry.md](sessions-and-retry.md) 的最后一节。

## 一批健壮性修复：哪些照 pi 做，哪些是 goPi 多做的

> 2026-11-14 · 来源：用户问"项目还有很多问题，pi 有没有这些问题，能不能借鉴 pi 修"。审查对象是阶段 8 之后工作区里一批未提交的修复，逐条对照 `reference/pi-mono`，然后按 pi 改回或保留。

**原则**：pi 已经有答案的，照 pi 做；pi 没有、但不改变 pi 行为的保护，可以留下，在注释里写明"goPi 新增"。

改回 pi 的做法（这些"修复"在 pi 里都没有，而且会让行为变差）：

| 改动 | 为什么改回 | pi 的位置 |
|---|---|---|
| 一次运行最多 50 次模型请求 | 长任务会被截断，pi 没有上限 | agent-loop.ts 的 `runLoop` |
| `http.Client.Timeout` 5 分钟、读流 45 秒空闲超时 | `Client.Timeout` 包括读响应体，长回复会被切断；pi 只在调用方给 `timeoutMs` 时才设超时 | anthropic-messages.ts（`options.timeoutMs`） |
| bash 默认 120 秒超时 | pi 原文是 "no default timeout"，构建、安装类命令会被误杀 | tools/bash.ts 的 `resolveTimeoutMs` |
| 删掉"回复早于最新压缩就不检查" | 压缩前的旧用量会再触发一次压缩 | agent-session.ts 的 `assistantIsFromBeforeCompaction` |
| API key 绑定 base URL | `-base-url` 加环境变量 key 跑不通；pi 按 provider 取 key | — |
| 分支时写一条 `branch` 条目 | 文件里出现 pi 不认识的条目；pi 的 `branch` 只动内存里的叶子 | session-manager.ts 的 `branch` / `resetLeaf` |
| `ai.UserMessage.EntryID` | 会话层的概念漏进 ai 层；pi 用旁表 `_entryIdsByMessage`，goPi 按 timestamp 在会话路径上找 | agent-session.ts |
| write/edit/bash 改成顺序执行 | pi 默认并行，同一文件靠修改队列排队 | agent-loop.ts（`executionMode`） |
| 写完文件不再检查中断 | pi 写完检查 `signal.aborted` 报 "Operation aborted" | tools/write.ts |
| `WriteFile` 临时文件 + 改名、跟随符号链接 | 改变文件身份、Windows 上可能丢权限；pi 直接 `writeFile` | — |
| 中间有坏行的会话文件整个打不开 | pi 跳过坏行，能恢复多少恢复多少 | session-manager.ts 的 `parseSessionEntryLine` |
| 压缩参数按窗口钳制、摘要为空报错、标题不截断 | pi 都没有 | — |

保留的（和 pi 一致，或是 pi 没有、但不改变 pi 行为的保护）：`context_edit` 排除失败回复（`_omitRecoveryAttempt`）、用户消息开始时清 `overflowRecoveryAttempted`、read 流式选行（`selectLinesFromStream`）、bash 输出留尾部并溢出到临时文件（`OutputAccumulator`）、Retry-After（pi 在 provider 层的 `getRetryDelayMs`，goPi 的 provider 不自己重试，所以放在会话层）、`reasoning` 开关、手动重载 AGENTS.md（`/reload`）；goPi 新增的：会话文件跨进程锁和"文件被别人改过"检查（`session/manager.go` 的 `lockSession`）、写会话失败时暂存消息下次补写（`coding/agent_session.go` 的 `unsaved`）、事件日志的内存上限（`server/session.go`）、Git Bash 起不来时退回 PowerShell（`tools/shell/shell.go` 的 `canStartShell`）。

还没对齐的一处：输出超过内存上限时 bash 的提示文字 "Earlier command output was truncated." 不是 pi 的原文（pi 统计全部行数，仍然用 `[Showing lines …]`），见 `tools/bash.go` 的 `formatShellOutput`。

## 补齐 pi 的外围功能时的几个决定

> 2026-11-15 · 来源：用户要求补上 pi 有、goPi 还没有的功能（grep/find/ls、图片、技能和模板、会话管理）

- **grep / find 不调用 ripgrep 和 fd，自己遍历。** pi 找不到这两个程序时会去下载（`ensureTool`）；goPi 的约定是手写、不引入外部程序，而且工具只通过 `env.Env` 碰文件系统（测试跑在 `env.Memory` 上）。pi 的 find 本来就留了"自定义 glob 函数"这条路（`FindOperations.glob`，远程执行用），goPi 走的就是这条路。代价：正则是 Go 的 RE2（和 rg 一样没有回溯引用，差别很小）；.gitignore 只实现常用的子集（[tools/glob.go](../tools/glob.go) 开头列了）；单线程，大仓库比 rg 慢。输出格式、限额、截断提示和 pi 逐字一致。
- **glob 的 `**` 用"按段回溯"实现。** 把模式和路径都按 `/` 切成段，`**` 试着吃掉 0、1、2……段；段内的 `*` 用经典的"记住上一个星号的位置，失配就让它多吃一个字符"。`{a,b}` 先展开成几个模式。这样代码短，也容易验证（[tools/search_test.go](../tools/search_test.go) 的 `TestMatchGlob`）。
- **图片缩放用标准库 + 手写的面积平均。** pi 用 Photon（Rust 编译的 WASM）的 Lanczos3。缩小时"每个目标像素取它覆盖的源像素的平均值"效果接近，几十行就写完（[tools/image.go](../tools/image.go) 的 `resizeArea`）。标准库不能解码 WebP 和 BMP：WebP 不超限就原样发出，BMP 省略并说明。
- **模型的 `input` 没写时，`ai.Model` 和 `config.Model` 的意思不一样。** `config.Model` 和 pi 一样默认只收文字；但 `ai.Model.Input` 为 nil 时 goPi 不降级图片，因为测试和演示里手写的 Model 常常不填。真实运行的模型都来自设置，`modelFor` 总会填上 `InputTypes()`，所以行为和 pi 一致。
- **图片缩放放在 `coding.AgentSession`，不放在 server。** server 只认识 `protocol.Runner`，不该知道图片要缩到多大；pi 也是在 agent-session 这一层处理用户输入（展开技能、模板）。所以 prompt 和插话的文字展开、图片缩放都在 `prepareUserMessage` 里，会话文件记下的是处理之后的消息（和 pi 一样）。
- **fork 之后原会话还开着。** pi 一个进程只有一个会话，fork 就是"换成新会话"；Web 界面同时开着很多会话，所以 `session.Manager.CreateBranchedSession` 返回一个新的 Manager、原来的不动，`AgentSession.Fork` 用同样的 `Options` 再建一个 `AgentSession`，server 把它登记成新会话，事件日志从 `session_loaded` 开始（和打开保存过的会话同一条路）。
- **会话名字、fork、统计都是可选接口。** 和 `Compactor`、`Brancher` 一样，server 用类型断言检查 runner 支不支持（`protocol.SessionNamer`、`Forker`……），不支持时 501。agent 包本身不用改，测试里的假 runner 也不用实现它们。
- **导出 HTML 不带脚本。** pi 的导出页是一个小应用；goPi 用 html/template 生成静态页面，所有文字自动转义，图片只接受 `image/*` 的 base64（`template.URL` 不再被检查，所以自己把关），响应头再加一条只允许内联样式和 data: 图片的 CSP。

## 代码注释里讲到的 Go 细节（读代码时的索引）

> 2026-11-13 · 来源：用户要求"更新代码注释，没有注释的添加易懂的讲解性注释"

给全部非学习代码补了讲解性注释后，下面这些点最值得在代码里看一眼（按"容易踩坑"排序）：

| 知识点 | 一句话 | 位置 |
|---|---|---|
| defer 的执行顺序 + channel 关闭的可见性 | 后注册的先执行：recover 先写 `final`，close 最后执行；close 之前的写对"收到关闭"之后的读可见，所以读 `final` 不用加锁 | `ai/stream.go` 的 `NewEventStream` |
| `exec.CommandContext` 只杀 shell 本身 | 取消时它的子进程会变成孤儿，所以 goPi 用 `exec.Command` + 自己监听 ctx + 杀整棵树 | `tools/shell/shell.go` 的 `Run` |
| JSON 字段用指针区分"缺失"和"零值" | Anthropic 的 `message_delta` 只带 output_tokens，用 int 会把 input_tokens 覆盖成 0 | `ai/providers/anthropic/stream.go` 的 `wireUsage` |
| 值接收者 vs 指针接收者 | MarshalJSON 用值（T 和 *T 都能用），UnmarshalJSON 必须用指针（要改接收者） | `ai/message.go` |
| 未导出方法实现"封闭接口" | `isContent()` 小写，别的包无法实现 Content，type switch 就能穷举 | `ai/content.go` |
| `io.Writer` 必须返回 `len(p)` | 丢弃内容时也要返回全长，否则 exec 认为写入失败 | `tools/shell/shell.go` 的 `collector.Write` |
| `bufio.SplitFunc` 的三种返回 | 产出一行 / 数据不够再读 / atEOF 时收尾 | `ai/sse/sse.go` 的 `scanLines` |
| 变异测试 | 只有正向测试的话，"什么都接受"的检查器也能通过 | `protocol/check_test.go` |
| 与 LCS 对照的随机测试 | 固定随机种子，用动态规划的结果当标准答案验证 Myers 是最短的 | `tools/diff/diff_test.go` |

注释只改了注释：用 `go/scanner` 对比改动前后去掉注释的 token 序列，全部一致。

## ai 不依赖 net/http：接口写在使用方

> 2026-11-18 · 来源：写第 1 课时发现 `go list -deps ./agent` 里有 `net/http`，用户说"现在修"

- **问题**：`agent` 只 import `ai` 和 `protocol`，但 `ai` 为了读 `Retry-After` 收了 `http.Header`、为了拼模型列表的错误收了 `*http.Response`，于是 `net/http` 被间接带进 `agent`，违反了 CLAUDE.md 的规则。两个函数都只被 `ai/providers/*` 调用。
- **修法**（[ai/retry.go](../ai/retry.go)、[ai/model_list.go](../ai/model_list.go)）：在 `ai` 里声明 `type Header interface{ Get(key string) string }`。`http.Header` 天然满足它，调用方不用改。`http.ParseTime` 换成按三种布局 `time.Parse` 的 `parseHTTPDate`。`ModelListError` 改收 `(statusCode int, status string, body io.Reader)`。
- **为什么不把函数挪到 providers 的共用包**：也可以，但会多一个包，而且 `RetryAfterHeader` 的逻辑（先 `Retry-After-Ms` 再 `Retry-After`）属于"重试策略"，和 `RetryDelay` 放在一起更好读。用小接口切断依赖，改动最小。
- **Go 的习惯**：接口由**使用方**定义，只包含它真正要用的方法（这里只有一个 `Get`）；实现方（`net/http`）完全不知道这个接口存在。这和 Java 那种"实现方声明 implements"正好相反。
- **教训**：架构规则只写在文档里，坏了也没人发现；加了 [agent/deps_test.go](../agent/deps_test.go) 的 `TestNoHTTPDependency`，用 `go list -deps .` 检查。测试文件 import `net/http` 不影响，`_test.go` 不算进包的依赖。

## 安全与权限边界的有意取舍

> 2026-12-08 · 来源：代码审查时确认 goPi 当前的安全与权限边界属于有意设计，暂不收紧

goPi 定位为本机个人使用与学习项目，以下两处权限边界是有意保留的设计（不做改动）：

1. **直接加载工作目录的提示词与技能，不做项目信任校验**：`coding/system_prompt_files.go`（`.gopi/SYSTEM.md`、`APPEND_SYSTEM.md`）、`coding/resource_loader.go`（`AGENTS.md` / `CLAUDE.md`）和 `coding/skills.go`（`.gopi/skills/`）直接读取当前工作目录的文件，不引入 pi 的 `isProjectTrusted` 信任列表。
2. **只读工具免审批且不设工作区路径沙箱**：`coding.NeedsApproval` 对 `read`、`grep`、`find`、`ls` 一律免审批，且 `tools/env/local.go` 的 `Local.Abs` 允许按绝对路径或相对路径访问工作目录之外的文件（与 pi 一致，方便跨目录查阅代码或配置）；只对会修改文件或执行命令的 `write`、`edit`、`bash`、`powershell` 要求审批。

若未来将 goPi 用于多租户、远程托管或频繁打开不可信外部仓库的场景，可按上述两点再补上项目信任白名单和工作区外路径审批。

相关：[coding/system_prompt_files.go](../coding/system_prompt_files.go)、[coding/skills.go](../coding/skills.go)、[coding/coding.go](../coding/coding.go)、[tools/env/local.go](../tools/env/local.go)
