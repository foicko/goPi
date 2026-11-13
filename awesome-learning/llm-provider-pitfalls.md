# 对接 LLM API 的坑

## 中断后，每个 tool_use 都必须有对应的 tool_result

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

用户在工具执行期间中断，或者 assistant 消息被截断时，如果历史里有 `tool_use` 却没有对应的 `tool_result`，下一次请求会直接返回 **400**。处理办法：为每个没有结果的工具调用补上一条错误结果，比如 "Tool execution was aborted."。

**pi 实际是怎么做的**（2026-11-13 补充，来源：给 study 加注释时读 `transformMessages`）：不在中断那一刻补结果，而是在**每次发请求前**清洗历史。
- 被中断（`aborted`）或出错（`error`）的 assistant 消息**整条不回放**，它里面的工具调用也一起消失，不需要补结果。
- 其余"孤儿"工具调用（有 toolCall 但后面没有对应 toolResult）补一条 `"No result provided"` 的错误结果。
- `failToolCallsFromTruncatedMessage` 处理的是另一种情况：`stopReason = length`（输出被 max_tokens 截断）。这时参数可能是半截的，所以每个调用都不执行，直接返回错误结果。

相关：`study/07-openai-provider/transform-messages.ts` 的第二遍处理；`study/03-agent-loop/agent-loop.ts` 的 `failToolCallsFromTruncatedMessage`；Web 原型 `web/prototype/mock-agent.js` 的 catch 分支

## thinking 块要原样发回；换模型时丢弃

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议（2026-11-13 按 pi 当前代码修正）

Anthropic 要求 thinking 块和它的签名原样回传。如果中途换了模型，新模型无法验证这个签名。
- **pi 当前的做法是丢弃别的模型生成的 thinking**，不转成文本。原因：可读的思考内容如果以普通文本发过去，新模型会把它当成可见回复的一部分。
- 同一模型但没有签名的 thinking（例如流在签名到达之前被中断了）：Anthropic provider 会把它降级成普通 text 块发送。
- 早先记录的"降级成普通文本"是旧版本的行为。

相关：`study/07-openai-provider/transform-messages.ts` 第一遍处理里的 thinking 分支；`study/02-anthropic-provider/anthropic-messages.ts` 的 `convertMessages`

## Prompt caching 能省很多钱

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

给 system 和最近几条消息加上 `cache_control`，从第 2 轮开始，大部分输入都会变成 cacheRead，价格大约是普通 input 的十分之一。在 Web 原型 Inspector 的"用量"页可以直观看到这一点。

## 工具参数是流式到达的残缺 JSON

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

`input_json_delta` 每次只送来一小段 JSON。界面上想实时预览参数，需要一个宽松的解析器（pi 用的是 `streaming-json.ts`）；第一版可以先显示原始文本，等 `toolcall_end` 之后再解析。

相关：`study/02-anthropic-provider/streaming-json.ts`

## 输出要截断，并告诉模型完整内容在哪里

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

bash 和 read 的输出要按头尾、行数、字节数截断，完整输出存到临时文件里，并在结果中告诉模型文件路径，否则一次大输出就能把上下文撑爆。

相关：`study/04-tools/truncate.ts`

## 思考强度：7 档，要受模型能力限制

> 2026-11-13 · 来源：设计 Web UI 的思考强度选择器时

pi 的档位：`off`、`minimal`、`low`、`medium`、`high`、`xhigh`、`max`，默认 `medium`。
- **会被限制在模型能力范围内**：不支持推理的模型一律按 `off` 处理。切回支持推理的模型后，恢复用户原来选的档位。
- 对按 token 预算计费的 provider（比如 Anthropic），档位会映射成 `thinking.budget_tokens`，`max_tokens` 也要跟着加大，否则预算放不下。
- 修改会作为 `thinking_level_change` 记进会话，恢复会话时一并恢复；它不会改变新会话的默认值。
- 快捷键：pi 用 Shift+Tab 循环切换（`app.thinking.cycle`），Ctrl+T 折叠或展开 thinking 块。
- **goPi 的取舍**（2026-11-13，用户决定）：界面只开放 低 / 中 / 高 / 超高 4 档（`low` / `medium` / `high` / `xhigh`），不放图标。`off` 不作为可选档位，只用来表示"模型不支持推理"。档位少一些，用户更容易判断该选哪个；id 沿用 pi 的命名，以后要扩展也不用迁移数据。

相关：`reference/pi-mono/packages/coding-agent/docs/settings.md`（`defaultThinkingLevel`），`study/06-session/session-format.md`（`ThinkingLevelChangeEntry`）

## Provider 要手写，不用 SDK（学习目的）

> 2026-11-12 · 来源：确定学习路线时

用 `net/http` 加自己解析 SSE 来调用 Anthropic，能真正理解 `content_block_delta`、`input_json_delta`、`stop_reason` 这些概念。**统一的抽象要等第二个 provider 写出来以后再提炼**，只有一个实现的时候是设计不出好抽象的。

## Anthropic 和 OpenAI Chat Completions 的流式差异

> 2026-11-13 · 来源：给 study/07-openai-provider 加注释时对比两个 provider

| 方面 | Anthropic Messages | OpenAI Chat Completions |
|---|---|---|
| system | 顶层 `system` 字段 | messages 里的 `system` / `developer` 消息 |
| 工具结果 | user 消息里的 `tool_result` 块，连续多个合并成一条 | 每个结果一条 `role: "tool"` 消息，带 `tool_call_id` |
| 块边界 | 有 `content_block_start` / `content_block_stop` | **没有**，块要惰性创建，流结束时统一收尾 |
| 工具参数流 | `input_json_delta`，按块 index 区分 | `delta.tool_calls[i].function.arguments`，按 `tool_calls[i].index` 区分 |
| usage | `message_start`（input）+ `message_delta`（output，累计值） | 只在最后一个 chunk，并且必须设 `stream_options.include_usage` |
| input 的口径 | `input_tokens` 不含缓存 | `prompt_tokens` 含缓存命中，要减去 `cached_tokens` 才能对齐 |

goPi 的统一抽象要能同时容纳两边：事件层用 `*_start / *_delta / *_end`，由 provider 负责补齐 OpenAI 缺少的边界事件。

相关：`study/07-openai-provider/openai-completions.ts` 的文件开头导读、`stream`、`parseChunkUsage`；`study/02-anthropic-provider/anthropic-messages.ts` 的 `stream`

## provider 的统一结构：同步返回流，后台干活，错误进流

> 2026-11-13 · 来源：给 study/02、07 加注释时

两个 provider 的 `stream()` 结构完全一样：
1. 同步创建并返回 `AssistantMessageEventStream`；
2. 在后台的 async 函数里发请求、读 SSE，就地修改一个 `output` 消息，每个 delta 发一个事件；
3. 所有异常都由同一个 catch 处理：设置 `stopReason`（`signal.aborted` 时为 `aborted`，否则为 `error`）和 `errorMessage`，然后发出 `error` 事件。**不向调用方抛异常。**

在 Go 里：函数创建 channel，起一个 goroutine 去干活，立刻返回 channel。用 `ctx.Err() != nil` 区分是中断还是错误。

相关：`study/01-ai-types/types.ts` 中 `StreamFunction` 的 Contract 注释
