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
