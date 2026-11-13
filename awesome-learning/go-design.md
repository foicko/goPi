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
