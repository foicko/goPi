# 对接 LLM API 的坑

## 中断后，每个 tool_use 都必须有对应的 tool_result

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

用户在工具执行期间中断，或者 assistant 消息被截断时，如果历史里有 `tool_use` 却没有对应的 `tool_result`，下一次请求会直接返回 **400**。处理办法：为每个没有结果的工具调用补上一条错误结果，比如 "Tool execution was aborted."。

相关：`study/03-agent-loop/agent-loop.ts` 里的 `failToolCallsFromTruncatedMessage`；Web 原型 `web/prototype/mock-agent.js` 的 catch 分支

## thinking 块要原样发回；换模型时降级成普通文本

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

Anthropic 要求 thinking 块和它的签名原样回传。如果中途换到别家模型，对方无法验证这个签名，就要把 thinking 转成普通文本（或者丢弃）。

相关：`study/07-openai-provider/transform-messages.ts`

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
