# 阶段 1：ai 类型 + Anthropic provider

> 2026-11-13。用户要求后由 Claude 完成 T1.1–T1.8，请通读一遍，不同意的地方直接改。
> 代码约 1750 行（含注释），测试约 1150 行；`go test -race ./...` 通过。

## 怎么跑

```bash
go test ./ai/...                                   # 全部离线测试（用 T0.4 录的 testdata）
go test -race ./ai/...
go run ./cmd/gopi -p "你好"                        # 需要 ANTHROPIC_API_KEY
```

用 DeepSeek 的 Anthropic 兼容端点：

```bash
export ANTHROPIC_API_KEY=... ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic
go run ./cmd/gopi -model deepseek-flash -p "现在上海几点"      # 会看到一次 get_time 工具调用
GOPI_LIVE_TEST=1 GOPI_MODEL=deepseek-flash go test ./ai/providers/anthropic -run Live -v   # 真实的两轮对话
```

`-raw` 把实际发出的请求体打印到 stderr，`-effort off|low|medium|high|xhigh` 调思考强度，`-no-color` 关掉颜色。

## 代码地图

| 任务 | 文件 | pi 里对应的 |
|---|---|---|
| T1.1 | `ai/content.go`、`ai/message.go`、`ai/model.go` | `types.ts` 的内容块、消息、Usage、Tool、Context、Model |
| T1.2 | `ai/event.go`、`ai/stream.go` | `AssistantMessageEvent`、`event-stream.ts` |
| T1.3 | `ai/sse/sse.go` | `consumeLine`、`decodeSseLine`、`flushSseEvent`、`iterateSseMessages` |
| T1.4 | `ai/transform.go`、`ai/providers/anthropic/request.go` | `transformMessages`、`buildParams`、`convertMessages`、`normalizeToolCallId` |
| T1.5 | `ai/providers/anthropic/stream.go` | `stream` 里的 if/else 链、`mapStopReason`、`parseToolCallArguments` |
| T1.6 | `ai/providers/anthropic/client.go` | `stream` 的整体结构（同步返回、后台干活、错误进流） |
| T1.7 | `cmd/gopi/main.go` | coding-agent 的打印模式 |

## 和 pi 不一样的地方，以及为什么

1. **事件不带 `partial`**。pi 每个事件都带着"正在构建的完整消息"。在 Go 里那是生产者 goroutine 正在修改的对象，交给消费者读就是数据竞争（`-race` 会报）。所以 `ai.Event` 只带增量（`Delta`）、块结束时的完整内容（`Content`、`ToolCall`），以及 done/error 时的最终消息（此后不再修改，可以安全共享）。需要实时完整状态的一方（Web UI、agent）自己按事件累积，这和 Web 原型"UI = reduce(events)"的思路一致。
2. **事件是扁平结构体，不是封闭接口**。T0.2 给内容块和消息选了封闭接口；事件不一样：消费方总是 `switch ev.Type`，而且要原样序列化给浏览器，一个带 `omitempty` 的扁平结构体最省事。
3. **`ToolCall.Arguments` 是 `json.RawMessage`**，不是 `map[string]any`：保留模型给出的原文（Inspector 看到的就是它），回放给 Anthropic 时原样嵌进 `input`，阶段 2 的工具可以直接 `json.Unmarshal` 进自己的参数结构体。参数不合法时和 pi 一样：`Arguments` 为 `{}`，`ArgumentsError` 写明原因和原文。
4. **增量先进 `strings.Builder`，块结束时才写回 `Content`**。内容块是值类型，如果每个 delta 都 `Content[i] = TextContent{Text: old + delta}`，长回复是 O(n²) 的复制。代价：流中途断开时，要调用 `flushOpen` 把还没结束的块写回，部分内容才不会丢（`TestClientAbortMidStreamKeepsPartial` 覆盖了这一点）。
5. **思考只支持 adaptive + effort**。pi 还要兼容旧模型的 `budget_tokens`；goPi 只面向新模型。不开思考时干脆不写 `thinking` 字段（按当前的 API 规范，Claude Opus 5.5 总是会思考，`thinking` 只能是 adaptive 或者不写）。
6. **`TransformMessages` 放在 `ai` 包**而不是 provider 里：它和协议无关，阶段 7 的 Responses 直接复用。
7. **最终消息不经过 channel**（T0.3 实验发现的竞态），`EventStream` 还加了两道保险：生产者 panic 或返回 nil 时，变成一条 error 消息，而不是让程序崩溃或返回 nil。

## 踩过的坑

- **`select` 两边同时就绪时随机选**：ctx 取消后最后一个 error 事件可能发不出去。见 T0.3 笔记。
- **在一行 data 中间断开的流**：SSE 解析器在 EOF 时仍会把半个事件交出来（和 pi 一样），于是报的是"JSON 解析失败"而不是"缺少 message_stop"。两种都是 error，测试里分别覆盖。
- **测试里手写的期望值要从数据里数，不要估**：`text.sse` 里 `content_block_delta` 是 105 个，我第一次写成了 104。
- **`bufio.Scanner` 默认单行上限 64KB**：Responses 的 `response.completed` 会带完整输出，所以 `sse` 包把上限调到 16MB。
- **行结束符是单独的 `\r` 时要多读一个字节**才能判断后面是不是 `\n`；`iotest.OneByteReader` 能测出这种跨缓冲区边界的问题。

## 实测观察（DeepSeek 的 Anthropic 兼容端点）

- 两轮对话（`TestLiveTwoTurnToolUse`）：回放的 thinking 签名、tool_use、tool_result 都被接受；第二轮 `cacheRead=256`，说明缓存生效了。
- `effort=medium` 也被接受（`/models` 只列了 low/high/max）。
- 错误的 key：`HTTP 401 authentication_error: Authentication Fails, ...`，没有 start 事件，直接一个 error 事件。

## 思考题的答案

- **T1.1 为什么签名必须原样保存？** 服务端用签名校验 thinking 块没有被篡改；改一个字、丢掉签名，下一轮请求都会被拒绝。不同模型的签名互不认识，所以换模型时直接丢弃 thinking（`TransformMessages`）。
- **T1.4 被中断的 assistant 消息回放时怎么处理？** 整条不回放（`TransformMessages` 跳过 `error` / `aborted`），里面的 tool_use 也一起消失，所以不需要补 tool_result。见 `TestBuildRequestAbortedAssistantIsDropped`。
- **T1.5 `message_delta` 的 output tokens 是增量还是累计？** 累计值，所以直接赋值。如果当成增量累加，Inspector 会显示偏大的 output（录制的数据里每个流只有一个 `message_delta`，累加和赋值结果相同，所以离线测试测不出这个错；一旦某个流里出现多个，总数就会被重复累加）。

## 还没做 / 还没想明白

- 工具参数的边流边解析（pi 的 `streaming-json.ts`）：现在 `toolcall_delta` 只带原始片段，UI 只能显示原文。
- 重试：pi 有 `retryProviderRequest`（429、529、网络错误按退避重试）。goPi 还没有，阶段 6 前补上。
- `Usage.Cost` 总是 0：没有模型目录就没有单价（见 open-questions.md）。
- 图片输入只做了格式转换，没有真实测试过。
