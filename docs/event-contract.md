# 线上事件契约

> 2026-11-13 定稿第一版（批次 1）；2026-11-14 阶段 4 加了 `auto_retry_*`、`session_loaded` 和规则 24–27。代码：[`protocol/`](../protocol/)；样例：[`protocol/testdata/*.jsonl`](../protocol/testdata/)。
> 规则改动时，三处一起改：本文、`protocol/check.go`、golden 文件（`go test ./protocol -run Golden -update`）。

agent 和所有前端（Web 服务、CLI、评测）之间只通过两样东西交流：

1. **事件**：agent 通过 `RunIO.Emit` 交出的 JSON 对象，前端只认这里定义的格式；
2. **`protocol.Runner` 接口**：前端怎样驱动 agent。

agent 包怎样设计自己的 Go 事件类型不受限制，只要 `json.Marshal` 的结果满足本文。验收方式：

```go
var rec protocol.Recorder
err := myAgent.Run(ctx, protocol.RunRequest{Prompt: prompt}, protocol.RunIO{Emit: rec.Emit})
// err 为 nil，rec.Err() 为 nil，protocol.Check(rec.Events()) 为 nil
```

配合 `ai/providers/faux` 的脚本化回复，可以离线把下文每条规则都测到。

## 和 pi 的关系

事件名和含义与 pi 的 `AgentEvent`（[`study/03-agent-loop/types.ts`](../study/03-agent-loop/types.ts) 末尾）一致，发出顺序与 pi 的 `runLoop` / `streamAssistantResponse` / `executeToolCalls`（[`study/03-agent-loop/agent-loop.ts`](../study/03-agent-loop/agent-loop.ts)）一致。传输形状参照 pi 的 JSON 模式（`modes/json-event.ts` 的 `toJsonEvent`）：**`message_update` 不带完整的 partial 消息，只带增量**。

不同之处：

| | pi | goPi |
|---|---|---|
| `message_update` | 进程内带 `message`（partial 快照）；JSON 模式去掉它，加上 `usage` | 只有 `assistantMessageEvent`（goPi 的 `ai.Event` 本来就只带增量） |
| `toolcall_start` | JSON 模式在增量事件上补 `id`、`toolName` | `assistantMessageEvent.toolCall` 带 `{id, name}`（`ai.Event` 原样） |
| 审批 | 没有内置审批，靠扩展在 `beforeToolCall` 里实现 | `tool_approval_request` / `tool_approval_resolved`，由运行时发出 |
| 请求体 | 没有 | `request_sent`（Inspector 用，可选） |
| 原始响应 | 没有（`onProviderStreamEvent` 回调只在进程内） | `response_raw`（Inspector 用，可选）：一次请求收到的原始流，assistant 消息结束后一次发出 |
| 运行结束 | `agent_end` 后 `agent_settled` | 相同；goPi 的 `agent_settled` 多一个可选的 `errorMessage` |
| 自动重试 | `auto_retry_start` / `auto_retry_end`；被中断的回复（aborted）也算"重试成功" | 同名同字段，由 `coding.AgentSession` 发出；被中断的不算成功，发 `auto_retry_end {success: false, finalError: "Retry cancelled"}` |
| 压缩 | `compaction_start` / `compaction_end`；除了运行前后，回合之间也检查阈值（`prepareNextTurn`）；摘要是单独的 `compactionSummary` 消息角色 | 同名同字段，只在运行前和运行结束后检查；超长重跑已经试过一次又失败时，pi 只发一个 `compaction_end`，goPi 成对发 `compaction_start` / `compaction_end`（规则 28）；摘要是一条带固定前缀的 user 消息，会话文件里仍然是 pi 的 `compaction` 条目 |
| 插话和追加 | `queue_update {steering, followUp}`；按文字匹配哪条被送出了；运行结束后还留在队列里的消息等下一次 prompt；中断时由 TUI 把它们放回编辑器 | 同名同字段，按消息指针匹配；留在队列里的消息在 `Run` 返回前用一次新的运行送出（规则 30）；中断或出错时清空队列，`discarded` 带着文字，前端提供"放回输入框" |
| 恢复会话 | 没有这个事件（TUI 启动时直接读会话文件画出历史；RPC 客户端用 `get_messages` 命令取） | `session_loaded`：从磁盘打开的会话，事件日志的第一个事件，带着恢复出来的全部消息 |
| 中断后剩下的工具调用 | `executeToolCallsSequential` / `Parallel` 在中断后 `break`，剩下的调用没有任何事件和结果；下一轮请求立刻以 aborted 结束，缺的结果等下次请求时由 `transformMessages` 合成 "No result provided" | 当轮补齐：剩下的每个调用也发 `tool_execution_start` / `end`（`isError: true`）和 toolResult 消息（规则 15，见 `abort.jsonl`）。会话文件和界面上不会留下没有结局的调用，`TransformMessages` 只是最后一道保险 |

## 外层：Envelope

运行时（server）给每个事件编号、打时间戳，SSE 上传的是：

```json
{"id": 12, "at": 1763000000084, "event": { "type": "message_update", ... }}
```

- `id` 从 1 开始，每个事件加 1；重连时浏览器发 `Last-Event-ID`，服务器从下一个开始重放。
- SSE 的 `id:` 行写成 `<epoch>-<id>`，epoch 是服务这次启动的随机标识。事件日志只在内存里，服务重启后从 1 重新编号；
  `Last-Event-ID` 的 epoch 对不上时，服务器从第 1 个事件补发（对从磁盘恢复的会话，第一个事件是 `session_loaded`）。
- `at` 是 Unix 毫秒，不倒退。
- 一行一个 Envelope 写下来就是 golden 文件的格式（JSONL）。

## Runner 接口

```go
type Runner interface {
	Run(ctx context.Context, req RunRequest, io RunIO) error
}
type RunRequest struct{ Prompt *ai.UserMessage }
type RunIO struct {
	Emit    func(event any)
	Approve func(ctx context.Context, req ApprovalRequest) (Decision, error) // nil = 全部允许
}
```

- 一个 Runner 对应一个会话，自己保存消息历史；同一时刻最多一个 `Run`。
- **中断 = 取消 ctx**。`Run` 必须尽快返回，并且仍然发完整的事件序列（见下文"中断"）。
- 模型出错**不是** `Run` 的错误：它表现为 `stopReason: "error"` 的 assistant 消息，`Run` 返回 nil。`Run` 只在根本没法开始时返回 error，这时一个事件都不发。
- `Emit` 同步返回，顺序即调用顺序，可以并发调用（并行执行的工具、运行中到来的插话都会从别的 goroutine 发事件）。
- `agent_settled` 和审批事件由运行时发，agent 不发。
- 插话和追加不经过 `RunIO`：Runner 另外实现 `protocol.Queuer`（`Steer` / `FollowUp`），运行时在 `Run` 进行中调用它；不在运行时它返回 `ErrNotRunning`，运行时把消息当作新的 prompt。

## 事件

消息字段（`message`、`messages`、`toolResults`）都是 `ai` 包消息的 JSON（按 `role` 区分：`user`、`assistant`、`toolResult`）。

### agent 发出的

| 事件 | 字段 | 说明 |
|---|---|---|
| `agent_start` | — | 一次运行开始 |
| `agent_end` | `messages` | 本次运行新增的全部消息，按顺序；数量等于本次运行的 `message_end` 个数 |
| `turn_start` | — | 一个回合开始。回合 = 一条 assistant 回复 + 它的工具调用和结果 |
| `turn_end` | `message`, `toolResults` | `message` 是本回合 assistant 消息的最终版；`toolResults` 是本回合的 toolResult 消息，按发出顺序，没有时为 `[]` |
| `message_start` | `message` | 任何消息开始。assistant 消息此时只有消息头（`content: []`，`stopReason: ""`） |
| `message_update` | `assistantMessageEvent` | 只用于 assistant 消息，内容是一个 `ai.Event`，类型只能是块事件：`text_*`、`thinking_*`、`toolcall_*`（`start` / `done` / `error` 分别对应 `message_start` / `message_end`，不出现在这里） |
| `message_end` | `message` | 消息的**最终权威版本**。前端应该用它整个替换流式累积出来的内容 |
| `tool_execution_start` | `toolCallId`, `toolName`, `args` | 开始处理一个工具调用（审批也在这之后） |
| `tool_execution_update` | `toolCallId`, `toolName`, `args`, `partialResult` | 工具的流式进度，`partialResult` 是到目前为止的累积结果 `{content, details?}` |
| `tool_execution_end` | `toolCallId`, `toolName`, `result`, `isError`, `durationMs?` | `result` 是 `{content, details?}`；工具没真正执行（被拒绝、被中断、参数无效）时没有 `durationMs` |
| `request_sent` | `turn`, `provider`, `body` | 可选。每次请求模型之前，实际发出的请求体（经过 `convertToLlm` 和 provider 转换后） |
| `response_raw` | `turn`, `provider`, `events`, `truncated?` | 可选。这次请求收到的原始流：`events` 是 `[{event, data}]`（Anthropic 的 SSE 事件；HTTP 出错时是 `http_error` 和响应体；faux 是它发出的 `ai.Event` 的 JSON），超过 2 MiB 的部分丢掉并标 `truncated`。在 assistant 消息的 `message_end` 之后、工具执行之前发出，`turn` 和同一次请求的 `request_sent` 相同。provider 没交出任何原始事件时不发 |

`assistantMessageEvent` 的形状就是 `ai.Event`：

```json
{"type": "text_delta", "contentIndex": 1, "delta": "goPi 是"}
{"type": "text_end", "contentIndex": 1, "content": "goPi 是用 Go 重写的 pi 编码 agent。"}
{"type": "toolcall_start", "contentIndex": 2, "toolCall": {"type": "toolCall", "id": "toolu_02", "name": "bash", "arguments": {}}}
{"type": "toolcall_delta", "contentIndex": 2, "delta": "{\"command\":\"go t"}
{"type": "toolcall_end", "contentIndex": 2, "toolCall": {"type": "toolCall", "id": "toolu_02", "name": "bash", "arguments": {"command": "go test ./..."}}}
```

### 运行时发出的

| 事件 | 字段 | 说明 |
|---|---|---|
| `tool_approval_request` | `toolCallId`, `toolName`, `args` | 运行时的 `Approve` 开始等用户。已经"总是允许"的工具不发 |
| `tool_approval_resolved` | `toolCallId`, `toolName`, `decision` | `once`、`always`、`deny`，或 `aborted`（等待时被中断） |
| `agent_settled` | `aborted`, `errorMessage?` | `Run` 返回之后发。`aborted` 表示 ctx 被取消过。没有对应运行、只带 `errorMessage` 的 `agent_settled` 表示 `Run` 一开始就失败了 |
| `session_loaded` | `sessionId`, `messages` | server 从磁盘打开一个会话时发，是这个会话事件日志的第一个事件。`messages` 是恢复出来的上下文（会话树上从叶子到根的那条路径；压缩过的话是摘要消息加上保留下来的消息），前端用它重建界面；收到它时前端丢掉已有的状态（服务重启过）。分支（`POST …/branch`）之后也会发一次，带着分支点之前的消息。可选字段：`usage` / `compactionUsage`（整个会话的用量，Inspector 用），`taskDurations`（对象，键是开始一个任务的用户消息的 `timestamp`，值是这个任务的用时毫秒，按会话文件里条目的写入时间算；对话里"用时"用它） |

### 由 `coding.AgentSession` 发出的（自动重试，pi 的同名事件）

| 事件 | 字段 | 说明 |
|---|---|---|
| `auto_retry_start` | `attempt`, `maxAttempts`, `delayMs`, `errorMessage` | 最后一条回复是临时性错误（`ai.IsRetryableAssistantError`：过载、限流、5xx、网络断开……），等 `delayMs` 毫秒后第 `attempt` 次重试。重试的那次运行从现有历史继续，没有新的用户消息；失败的回复从 agent 的历史里去掉，会话文件里保留 |
| `auto_retry_end` | `success`, `attempt`, `finalError?` | 一轮重试结束。`success: true` 在重试拿到的第一条正常回复的 `message_end` 之后马上发；`false` 时 `finalError` 是最后一次的错误，或者 `"Retry cancelled"`（等待或重试时被中断） |

### 由 `coding.AgentSession` 发出的（压缩，pi 的同名事件）

| 事件 | 字段 | 说明 |
|---|---|---|
| `compaction_start` | `reason` | 开始压缩上下文。`reason` 是 `manual`（用户点了"压缩"，`POST …/compact`）、`threshold`（运行结束后上下文超过 `contextWindow - reserveTokens`）或 `overflow`（模型报上下文超长） |
| `compaction_end` | `reason`, `result`, `aborted`, `willRetry`, `errorMessage?` | `reason` 和 `compaction_start` 的相同。成功时 `result` 是 `{summary, firstKeptEntryId, tokensBefore, details}`，失败或被中断时为 `null`，`errorMessage` 说明原因（例如 `Nothing to compact (session too small)`）。`willRetry: true` 只在 `overflow` 压缩成功后出现：接下来重跑刚才失败的那一回合，没有新的用户消息 |

摘要在上下文里是一条 user 消息，文字以 `The conversation history before this point was compacted into the following summary:` 开头、摘要包在 `<summary>` 里（pi 的 `compactionSummary` 角色，goPi 没有新增消息角色，见 `session.SummaryOf`）。前端用同样的前缀认出它，显示成一条提示而不是用户消息。

### 由 `coding.AgentSession` 发出的（插话和追加，pi 的同名事件）

| 事件 | 字段 | 说明 |
|---|---|---|
| `queue_update` | `steering`, `followUp`, `discarded?` | 插话 / 追加队列变了：消息进队列、被送进对话（它的用户消息 `message_start` 之后）、或者被丢掉时各发一次，带着两个队列现在的全部文字。`discarded` 是 goPi 加的：运行被中断或出错结束时，还没送出的消息从队列里清掉，它们的文字放在这里，前端提供"放回输入框" |

插话（`POST …/steer`）在当前回合的工具执行完之后、下一次请求模型之前作为用户消息进入对话；追加（`POST …/follow_up`）在 agent 本来要停下时进入。两者在同一次运行里，所以通常不会多出 `agent_start`；只有消息到得太晚（循环已经过了最后一个检查点），`AgentSession` 才在 `agent_end` 之后直接开始下一次运行把它送进去（规则 30）。

### 保留了名字、没有实现的

`context_usage`、`model_change`、`thinking_level_change`。名字取自 pi 的 `AgentSessionEvent` 和 [`docs/webui-prototype.md`](webui-prototype.md) 的草案。8 个阶段做完后仍然没有用到：模型和思考强度的变化只作为条目写进会话文件（`coding.AgentSession` 在运行前记录），不作为线上事件发出；界面上也没有上下文用量的圆环。要加时先改本文和 `protocol`，`Check` 会拒绝未登记的事件类型。

## 顺序规则

`protocol.Check` 逐条检查下面这些规则（括号里是违反时错误信息的关键词）。

**运行**

1. 第一个事件是 `agent_start`，最后一个是 `agent_end`，各一次。（`first event must be agent_start`、`missing agent_end`）
2. 除了 `agent_start` / `agent_end`，所有事件都在某个 `turn_start` … `turn_end` 里面；回合不嵌套。（`must be inside a turn`）
3. `agent_end.messages` 的数量等于本次运行 `message_end` 的个数。

**回合内的顺序**

4. 用户消息（第一回合的 prompt、以后的插话）在 assistant 消息之前。pi 也是先 `turn_start` 再发 prompt 的 `message_start/end`。
5. 每个回合恰好一条 assistant 消息。`request_sent` 只能在它开始之前；`response_raw` 只能在它的 `message_end` 之后，每回合最多一个。
6. 消息不嵌套：`message_start` 和 `message_end` 成对，角色相同。
7. 工具相关的事件都在 assistant 消息的 `message_end` 之后。

**流式块**（`message_update`）

8. 只出现在 assistant 消息的 `message_start` 和 `message_end` 之间。
9. 块按 `contentIndex` 0、1、2… 依次开始，前一个块结束后才能开始下一个；`*_delta` 和 `*_end` 只能指向已开始、未结束、同类型的块。（`want N`、`still open`）
10. `toolcall_start` 带 `toolCall.id` 和 `toolCall.name`；`toolcall_end` 带完整的 `toolCall`。
11. 正常结束时（`stopReason` 不是 `error` / `aborted`），所有块都已 `*_end`，最终消息的 `content` 块数等于流式发出的块数。被中断或出错时允许最后一个块没有 `end`。

**工具**

12. `tool_execution_start` 的 `toolCallId` / `toolName` 必须是本回合 assistant 消息里的某个工具调用，每个最多开始一次。
13. `tool_execution_update` / `end` 只能针对已开始、未结束的工具。
14. 每个工具的 toolResult 消息在它的 `tool_execution_end` 之后，`toolName`、`isError` 与之一致，每个工具调用一条。
15. **assistant 消息的每个工具调用都必须有 toolResult 消息**（stopReason 为 `error` / `aborted` 的除外，那种消息在下次请求前会被 `ai.TransformMessages` 丢掉）。这是最容易破坏的不变量：漏掉一个，下一次请求就是 400。（`has no toolResult`）
16. stopReason 为 `error` / `aborted` 的回合不执行任何工具，`turn_end.toolResults` 为 `[]`。
17. stopReason 为 `length` 时工具调用的参数可能被截断：照常为每个调用发 `tool_execution_start` / `end`，但不执行，直接给错误结果（pi 的 `failToolCallsFromTruncatedMessage`），然后继续下一回合。
18. `turn_end.toolResults` 与本回合发出的 toolResult 消息一一对应、顺序相同。

**审批**

19. `tool_approval_request` 在该工具的 `tool_execution_start` 之后、`end` 之前；同一时刻最多一个待审批。
20. 待审批期间，这个工具不能有 `update` / `end`；`turn_end` 前必须已 `resolved`。
21. 决定是 `deny` 或 `aborted` 时，`tool_execution_end.isError` 必须为 true。

**整条流**（`protocol.CheckStream`，检查运行时写出的 Envelope）

22. `id` 从 1 开始连续，`at` 不倒退。
23. 每次运行（`agent_start` … `agent_end`）之后紧跟一个 `agent_settled`，除非紧跟的是 `auto_retry_start`（规则 25）；两次运行之间只能有 `agent_settled`。
24. `session_loaded` 带 `messages` 数组，只能是第一个事件（`id` 为 1），或者在两次操作之间（没有运行、没有压缩的时候；分支之后发）。（`must be the first event or come between operations`）

**自动重试**（一轮重试从第一个 `auto_retry_start` 开始，到 `auto_retry_end` 结束，中间可能有好几次运行）

25. `auto_retry_start` 紧跟在一次运行的 `agent_end` 之后，这次运行最后一个回合的 `stopReason` 是 `error`；`attempt` 从 1 开始逐次加 1，不超过 `maxAttempts`；`delayMs` 不为负。它后面只能是重试的那次运行的 `agent_start`，或者 `auto_retry_end {success: false}`（等待时被中断）。（`must directly follow an agent_end`、`stopReason error`、`attempt N, want M`）
26. `auto_retry_end` 的 `attempt` 等于最近一次 `auto_retry_start` 的。`success: true` 紧跟在一条正常结束（不是 `error` / `aborted`）的 assistant 消息的 `message_end` 之后；`success: false` 在运行的 `agent_end` 之后。（`directly follow the message_end`）
27. 一轮重试必须在 `agent_settled` 之前结束。（`auto_retry_end missing`）

**压缩**

28. `compaction_start` / `compaction_end` 成对、不嵌套，`reason` 是 `manual` / `threshold` / `overflow` 之一，两者相同；`compaction_end` 带 `aborted`。`compaction_start` 只能在一次运行的 `agent_end` 之后（不在一轮重试中间），或者两次操作之间（手动压缩是一次单独的操作，结束后同样发 `agent_settled`）。压缩必须在 `agent_settled` 之前结束。（`compactions do not nest`、`must come after agent_end or between runs`、`compaction_end missing`）
29. `willRetry: true` 要求压缩成功（`result` 不为 `null`）并且在 `agent_end` 之后；它后面紧跟重跑的那次运行的 `agent_start`。（`willRetry needs a successful compaction`、`expected agent_start after compaction_end with willRetry`）

**队列**

30. `queue_update` 可以出现在任何位置（运行中、压缩中、两次运行之间），必须带 `steering` 和 `followUp` 数组。一次运行（或它之后的压缩）结束后，如果最近一个 `queue_update` 里还有排队的消息，下一个事件可以直接是 `agent_start`（把它们送进去的那次运行），不必先 `agent_settled`。（`missing steering or followUp`、`expected agent_settled`）

## 中断

取消 ctx 之后：

- **模型输出到一半**：provider 返回 `stopReason: "aborted"` 的消息（带已收到的部分内容），agent 照常发 `message_end` 和 `turn_end`（`toolResults: []`），然后 `agent_end`。
- **等待审批时**：`Approve` 返回 `ctx.Err()`；运行时发 `tool_approval_resolved {decision: "aborted"}`；agent 发 `tool_execution_end {isError: true}` 和一条 toolResult 消息（例如 "Tool execution was aborted."），本回合其余未执行的工具调用同样处理；然后 `turn_end`、`agent_end`。
- **工具执行中**：工具的 ctx 被取消（bash 会杀掉整棵进程树），工具返回中断结果，之后同上。

不管哪种，事件序列都必须完整，并且满足规则 15。样例见 `abort.jsonl`。

## Golden 文件

| 文件 | 内容 |
|---|---|
| `text.jsonl` | 一个回合：thinking + 文本回答 |
| `tools.jsonl` | 两个回合：一条消息里调用 read 和 bash（bash 有流式输出），然后回答 |
| `approval.jsonl` | 三个回合：bash 允许一次；write 被拒绝；模型回应拒绝 |
| `abort.jsonl` | 两次运行：等待审批时中断；模型输出到一半时中断 |
| `errors.jsonl` | `length` 截断导致工具不执行、继续下一回合；模型请求 429 出错；`Run` 没开始就失败 |
| `retry.jsonl` | 两次 529 后第三次成功；失败后在等待重试时被中断 |
| `session.jsonl` | 从磁盘恢复的会话：`session_loaded`（带一次 read 工具调用的历史），然后接着对话 |
| `queue.jsonl` | 一次运行里先插话、再追加；插话到得太晚，`agent_end` 之后直接开始第二次运行；排着队时被中断，`discarded` 带回没送出的消息 |
| `compaction.jsonl` | 运行结束后超过阈值的压缩；上下文超长 → 压缩 → `willRetry` 重跑；手动压缩但已经压缩过（失败）；分支后的 `session_loaded` 和接着的对话 |

它们由 [`protocol/golden_test.go`](../protocol/golden_test.go) 生成，消息 JSON 直接来自 `ai` 包的序列化，所以和真实 agent 发出的一致。Web 前端的 reducer 测试也回放这些文件。
