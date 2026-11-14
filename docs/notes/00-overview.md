# 阶段 0：全局概念与两个 Go 设计决定

> 2026-11-13。用户要求后由 Claude 完成初稿（T0.1–T0.4），请通读一遍，不同意的地方直接改。
> 实验代码在 [_experiments/](_experiments/)，用 `go test -v ./docs/notes/_experiments/union ./docs/notes/_experiments/stream` 运行（目录名以 `_` 开头，`go test ./...` 会跳过它们）。

## T0.1 自测题

### 1. 用户在 agent 执行工具时发了一条消息，插话和追加有什么区别？

两者都只是**进队列**，不会打断正在执行的工具。区别在于什么时候被取出来：

- **插话**：当前这一轮结束（assistant 回复 + 它的所有工具结果都已记录）后，`runLoop` 内层循环的末尾调用 `getSteeringMessages`。取到消息就把它们作为 user 消息注入，**马上**再调用一次模型。即使模型这一轮没有调用工具、本来要结束了，也会因为 `pendingMessages.length > 0` 继续。
- **追加**：只有内层循环彻底结束（模型不再调用工具，也没有插话）、agent 本来要停的时候，外层循环才调用 `getFollowUpMessages`。所以追加的消息要等模型把"当前任务"全部做完。
- 例子：agent 要连续改 5 个文件，正在改第 2 个时用户输入"别改 test 文件"。作为插话，模型在改完第 2 个后就能看到；作为追加，要等 5 个都改完才看到。

依据：`study/03-agent-loop/agent-loop.ts` 的 `runLoop`（内层 while 末尾的 `getSteeringMessages`，外层的 `getFollowUpMessages`）；`study/00-overview/how-pi-works.md` "Agent 循环"一节。

### 2. 为什么 `convertToLlm` 每一轮都要调用一次，而不是在保存消息时就转换好？

因为**存储格式和发送格式不是一一对应的**，发送格式取决于发送那一刻的情况：

- 会话里存的是 `AgentMessage`，有 `bashExecution`、`custom`、`compactionSummary`、`branchSummary` 这些模型不认识的角色，要在发送时转成 user 文本；`excludeFromContext` 的 bash 消息要被跳过。
- 压缩、切换分支之后，"哪些消息要发"变了，但存储里的条目一条都没删。
- 换模型后，同一条 assistant 消息的回放方式也会变（例如别的模型产生的 thinking 要丢掉，这是 ai 层 `transformMessages` 做的同类工作）。
- 原始记录要保留完整信息（比如工具结果的 `details`、`CustomMessage.display`），这些不发给模型。如果保存时就转换，信息就丢了，以后也无法换一种方式转换。

依据：`study/00-overview/message-types.md` 的 BashExecutionMessage、CustomMessage 两节；`study/03-agent-loop/agent-loop.ts` 的 `streamAssistantResponse`；[awesome-learning/agent-architecture.md](../../awesome-learning/agent-architecture.md) "存下来的 ≠ 发给模型的"。

### 3. 网络在流式输出到一半时断了，最后会得到一条什么样的 AssistantMessage？

- 一条**正常的、带着部分内容的** `AssistantMessage`：`content` 里是已经收到的文本、thinking（可能还没有签名）、工具调用（参数可能是半截的）；`usage.input` 已经有值（来自 `message_start`）。
- `stopReason` 是 `"error"`，`errorMessage` 是网络错误的描述。如果断开是因为用户中断（signal 已 aborted），则是 `"aborted"`。
- 它通过 `error` 事件交给调用方，**不会抛异常**。agent 循环照常把它记入历史，然后结束这次运行（不执行里面的工具调用）。
- 下一次请求时，`transformMessages` 会**整条跳过** `error` / `aborted` 的 assistant 消息，所以里面没有结果的 tool_use 不会导致 400。

依据：`study/02-anthropic-provider/anthropic-messages.ts` 的 `stream` 末尾的 catch（`output.stopReason = options?.signal?.aborted ? "aborted" : "error"`）；`study/03-agent-loop/agent-loop.ts` 的 `runLoop`（`stopReason === "error" || "aborted"` 时直接 `agent_end`）；`study/07-openai-provider/transform-messages.ts` 的第二遍处理。

### 4. 如果 ToolResultMessage 没有 `details` 字段，Web UI 要显示 diff 会遇到什么麻烦？

- 发给模型的 `content` 是为模型写的，以 edit 工具为例只有一句 `Successfully replaced N block(s) in path.`，**根本没有 diff**。
- UI 只能自己去算：要么重新读文件（但文件可能已经又被改过了），要么从 toolCall 的 `oldText` / `newText` 拼一个近似的 diff（拿不到行号和上下文）。会话重放、刷新页面时更是无从恢复。
- 所以 pi 把"给模型看的"（`content`，要简短、省 token）和"给 UI 看的"（`details`，edit 工具是 `EditToolDetails` 的 `diff`、`patch`、`firstChangedLine`）分开，并且 `details` 和消息一起持久化，但不发给模型。

依据：`study/04-tools/edit.ts` 的 `EditToolDetails` 和 execute 的返回值；`study/00-overview/message-types.md` ToolResultMessage 一节。

## T0.2 消息的联合类型怎么表示

### 比较的方案

| 方案 | 做法 | 优点 | 缺点 |
|---|---|---|---|
| A. 封闭接口 | `type Content interface{ isContent() }`，每种块是一个结构体；按 `type` 字段分发的解码函数 | 每种块只有自己的字段；type switch 后自动得到具体类型 | 要手写 `UnmarshalJSON` / `MarshalJSON` |
| B. 大结构体 | 一个 `Content` 结构体，`Type string` 加上所有块的字段（`Text`、`Thinking`、`ID`、`Arguments`…）都放进去 | 直接用 `encoding/json`，零样板代码 | 字段含义依赖 `Type`，很容易读错字段；加新块类型会让结构体越来越大 |
| C. `Kind()` 方法 | 接口带 `Kind() ContentKind`，按常量 switch 后再类型断言 | switch 的值是常量 | 要 switch 再断言，写两遍 |

**选 A**。它最接近 TS 的可辨识联合，块的字段不会互相污染。实验见 [_experiments/union/union_test.go](_experiments/union/union_test.go)。

### 要回答的三件事

1. **`"type": "text"` 怎么变成 Go 的具体类型**：`decodeContent` 先只解出 `type` 字段，再 `switch` 到对应的结构体做第二次 `json.Unmarshal`。`AssistantMessage.UnmarshalJSON` 先把 `content` 解成 `[]json.RawMessage`，再逐个调用 `decodeContent`。未知的 `type` 返回错误，不静默丢弃。反方向（序列化）每个块类型写一个 `MarshalJSON`，把 `"type"` 字段加上。
2. **混合内容怎么遍历**：`for _, c := range m.Content { switch c := c.(type) { case TextContent: … case ThinkingContent: … case ToolCall: … default: … } }`。
3. **加新的块类型改哪里**：①定义结构体并实现 `isContent()`；②在 `decodeContent` 加一个 case；③写它的 `MarshalJSON`；④检查所有 type switch（靠 linter 或 `default` 分支发现遗漏）。

### 消息（角色）层面

同样的做法再用一次：`type Message interface{ isMessage() }`，`UserMessage`、`AssistantMessage`、`ToolResultMessage` 按 `role` 字段分发。pi 允许应用通过声明合并加入自定义角色（`AgentMessage`），goPi 的对应办法：agent 层定义一个**导出的**接口（例如 `AgentMessage interface{ Role() string }`），自定义消息自己实现它，`convertToLlm` 负责把它们转成 ai 层的三种消息；读会话时遇到不认识的 role，保留成 `json.RawMessage` 包装的 `UnknownMessage`，而不是报错（pi 的文档要求"容忍未知的自定义角色"）。所以：**ai 层对未知类型报错，agent/会话层对未知角色容忍**。

### 思考题：type switch 还是 `Kind()`？漏处理时哪个更容易发现？

**两者编译器都不会报错**，Go 没有穷尽性检查。区别在工具：
- `Kind()` 返回常量枚举时，可以用 `exhaustive` linter 检查 switch 是否覆盖了所有常量。
- 封闭接口的 type switch 可以用 `go-check-sumtype` linter（在接口上加 `//sumtype:decl` 注释）检查。
- 不用 linter 的话，最实用的是 `default:` 分支里报错或 panic，加上测试数据覆盖每种块类型。

所以选 A 并不比 C 更难发现遗漏，只要配合 `default` 分支和 linter。

## T0.3 流用 channel 还是 `iter.Seq`

### 选择：内部用 channel，对外暴露 `iter.Seq[Event]`，break 即取消

```go
type Stream struct { ch chan Event; cancel context.CancelFunc; final *AssistantMessage }

func Start(ctx, produce func(ctx, emit func(Event) bool) *AssistantMessage) *Stream // 同步返回，goroutine 里干活
func (s *Stream) All() iter.Seq[Event]       // for ev := range s.All()；break 时自动 cancel
func (s *Stream) Result() *AssistantMessage  // 等生产者结束，返回最终消息
```

实验见 [_experiments/stream/stream_test.go](_experiments/stream/stream_test.go)，`-race -count 200` 通过。

### 要回答的四件事

1. **生产者和消费者怎么解耦**：provider 函数同步返回 `*Stream`，后台 goroutine 发 HTTP、读 SSE，每个 delta 通过 `emit` 写进无缓冲 channel；消费者 `for ev := range s.All()`。和 pi 的 `stream()` 结构一样（同步返回流，后台干活）。
2. **消费者中途不读了，生产者会不会泄漏**：会，如果发送时只写 `ch <- e`。实验 `TestNaiveSendLeaks`：100 次"读一个就走"之后多出了 100 个卡死的 goroutine。办法是**每次发送都 `select` 同时等 `ctx.Done()`**，并且 `All()` 在 break 时 `defer cancel()`。`TestBreakDoesNotLeak` 验证 goroutine 数量不变。真实的 provider 里，`ctx` 同时传给了 `http.NewRequestWithContext`，取消会让读 body 立即返回错误。
3. **最终的 `AssistantMessage` 怎么拿**：**不能只靠最后一个 `done` / `error` 事件送达**。实验里第一版就是这么做的，`-count 200` 跑出了 nil panic：`ctx` 被取消后，发送 `error` 事件的 `select` 里 `ch <- e` 和 `<-ctx.Done()` 同时就绪，Go 随机选一个，事件就丢了。修正后，`produce` 直接**返回**最终消息，goroutine 在 `close(ch)` 之前写进 `s.final`。`close` 先于消费者的 range 结束，所以消费者之后读 `s.final` 不需要锁。`done` / `error` 事件仍然带着消息，给 UI 用。
4. **错误走事件还是 `error` 返回值**：**走事件和消息**，和 pi 一样。网络错误、HTTP 4xx/5xx、中断都变成 `StopReason = error/aborted` 加 `ErrorMessage` 的最终消息，用 `ctx.Err() != nil` 区分中断和错误。理由：出错时已经收到的部分内容和 usage 也要记进历史和 Inspector；调用方只有一条处理路径。只有"请求根本构造不出来"这类编程错误（例如消息里有未知块类型）才考虑直接返回 `error`。

### 为什么不直接用纯 `iter.Seq`（在迭代函数里同步发 HTTP，不起 goroutine）

那样确实最简单：没有 goroutine，break 就是 return，不可能泄漏。但是：①迭代两次会发两次 HTTP 请求；②"只要最终结果"也必须写一个循环；③和 pi"同步返回、后台干活"的结构不一样，对照着读源码时要多转一道弯。现在的方案对外仍然是 `range`，内部多一个 goroutine，换来了"只能消费一次"和 `Result()`。

### agent 循环怎么消费（伪代码）

```go
func (a *Agent) streamAssistantResponse(ctx context.Context, llmMsgs []ai.Message) *ai.AssistantMessage {
    s := a.provider.Stream(ctx, ai.Request{System: a.system, Messages: llmMsgs, Tools: a.tools})
    a.emit(MessageStart{})
    for ev := range s.All() {
        a.emit(MessageUpdate{Event: ev}) // UI 实时显示；ev 里有增量和当前的 partial 消息
    }
    msg := s.Result()                    // 总是非 nil；出错时 StopReason 是 error/aborted
    a.emit(MessageEnd{Message: msg})     // 会话持久化、Agent 状态都在 message_end 时写入
    return msg
}

// runLoop 里：
msg := a.streamAssistantResponse(ctx, convertToLlm(history))
history = append(history, msg)
if msg.StopReason == ai.StopError || msg.StopReason == ai.StopAborted {
    a.emit(TurnEnd{}); a.emit(AgentEnd{}); return
}
// 否则执行 msg 里的工具调用……
```

## T0.4 录制的 SSE 数据

数据在 [ai/providers/anthropic/testdata/](../../ai/providers/anthropic/testdata/)。用的是 **DeepSeek 的 Anthropic 兼容端点**（`https://api.deepseek.com/anthropic`，模型 `deepseek-flash`），和官方 API 的差异写在那里的 README 里。

### 每种 `event:` 的作用（对照 `anthropic-messages.ts` 的 `stream` 里的 if/else 链）

| 事件 | 在录制数据里的样子 | pi 怎么处理 |
|---|---|---|
| `message_start` | `message.id`、`model`、`usage.input_tokens: 36` | 记下 `responseId`；`usage.input` / `cacheRead` / `cacheWrite` 从这里来。**中途断了也已经知道输入花了多少** |
| `content_block_start` | `index: 0`、`content_block: {type: "thinking", signature: ""}`；工具是 `{type: "tool_use", id, name, input: {}}` | 在 `output.content` 末尾新建块，`openBlocks` 记录"Anthropic 的 index → pi 的 contentIndex"；发 `*_start` |
| `ping` | `{"type":"ping"}` | 没有分支处理，直接忽略。**解析器要能跳过不认识的事件** |
| `content_block_delta` + `thinking_delta` | 每次一两个字的思考文本 | 追加到 `block.thinking`，发 `thinking_delta` |
| `content_block_delta` + `signature_delta` | thinking 块结束前一次性送来（DeepSeek 的值就是消息 id） | 写进 `thinkingSignature`；**下一轮必须原样回传** |
| `content_block_delta` + `text_delta` | 每次一个词 | 追加到 `block.text`，发 `text_delta` |
| `content_block_delta` + `input_json_delta` | `{"`、`path`、`"`、`: "`、`go`、`.mod`、`"`、`}`，八段才拼成一个 JSON | 追加到原始参数字符串，用 `streaming-json` 宽松解析出部分参数，发 `toolcall_delta` |
| `content_block_stop` | `{"index": 1}` | 关闭块；工具调用在这里**严格解析完整参数**；发 `*_end` |
| `message_delta` | `stop_reason: "end_turn"` / `"tool_use"`，`usage.output_tokens: 105`，`output_tokens_details.thinking_tokens: 69` | `mapStopReason`（`end_turn` → `stop`，`tool_use` → `toolUse`）；usage 是**累计值**，直接赋值；`thinking_tokens` → `usage.reasoning`（已包含在 output 里） |
| `message_stop` | `{"type":"message_stop"}` | 没有分支处理；读到流结束后做收尾检查，发 `done` |

### 观察到的细节

- `tool.sse` 里模型**一次回复调用了两个工具**（`index` 1 和 2，各自独立的 `input_json_delta` 序列），所以 agent 循环从第一天起就要处理"一条消息多个工具调用"。
- thinking 块的 `signature` 在 `content_block_start` 里是空字符串，直到 `signature_delta` 才有值。流在这之前断开，就是"没有签名的 thinking"，pi 回放时把它降级成 text 块。
- `error-401.json` 是 `{"type":"error","error":{"type":"authentication_error","message":"..."}}`。错误信息要从 `error.message` 里取，拼进 `errorMessage`。
- 在 Git Bash 里用 `-d '...中文...'` 发请求会被转成本地代码页，服务端报 invalid unicode。请求体写成 UTF-8 文件再 `--data-binary @file` 就好了。

### 补充：三种协议的测试数据对照（为阶段 8 准备）

同一个 DeepSeek key 也能用 OpenAI 的两种协议。数据在 [ai/providers/openai/testdata/](../../ai/providers/openai/testdata/)：Chat Completions（`completions-*`）和 Responses（`responses-*`）各有纯文本、两个并行工具调用、**按 pi 的规则回放历史的第二轮**、401 错误。三种协议用的是同样的提问和工具，可以直接对照（之后决定 Chat Completions 暂不实现，这一列只作对照）：

| | Anthropic Messages | OpenAI Chat Completions | OpenAI Responses |
|---|---|---|---|
| SSE 形式 | `event:` + `data:` | 只有 `data:`，以 `data: [DONE]` 结束 | `event:` + `data:`，带 `sequence_number` |
| 块的边界 | `content_block_start/stop`，按 `index` | **没有**，要根据换字段、换 `tool_calls[i].index`、流结束来推断 | `output_item.added/done`，按 `output_index`；里面还有一层 `content_part.added/done` |
| 思考 | `thinking_delta` + `signature_delta` | `delta.reasoning_content`（字段名各家不同） | `reasoning_text.delta`（DeepSeek）或 `reasoning_summary_text.delta`（官方）；整个 reasoning item 就是"签名" |
| 工具参数 | `input_json_delta` | `delta.tool_calls[i].function.arguments` | `function_call_arguments.delta`，`.done` 里给完整参数 |
| 工具 id | 一个 `id` | 一个 `id`（只在第一个片段里） | `call_id`（和结果配对）+ item 的 `id` |
| 工具结果怎么发回 | user 消息里的 `tool_result` 块（多个合并成一条） | 每个结果一条 `role: "tool"` 消息 | 每个结果一个 `function_call_output` item |
| usage | `message_start`（input）+ `message_delta`（output） | 最后一个 chunk（要设 `include_usage`）；`prompt_tokens` 含缓存 | 只在 `response.completed`；`input_tokens` 含缓存 |
| 停止原因 | `stop_reason: end_turn / tool_use / max_tokens` | `finish_reason: stop / tool_calls / length` | 只有 `status: completed / incomplete`，有 function_call 就当 toolUse |
| 错误体 | `{type: "error", error: {type, message}}` | `{error: {message, type, param, code}}` | 同 Chat Completions |

## 还没想明白的问题

- DeepSeek 的签名只是消息 id，下一轮回传时它会不会校验？换成官方 Anthropic 的模型时，这个"签名"会被拒绝吗（pi 会因为模型不同而丢弃它，所以应该不会发出去）？等 T1.4 做回放测试时验证。
- `display: "summarized"` 和 `eager_input_streaming` 在 DeepSeek 上是否生效，没有做对照录制。
