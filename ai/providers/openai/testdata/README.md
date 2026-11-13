# OpenAI provider 的离线测试数据

两种协议的数据都是 2026-11-13 用同一个 DeepSeek key 录的，场景一致（同样的提问、同样的 `read_file` 工具、同样的工具结果），方便对照。

## Chat Completions 协议（`completions-*`）

> 2026-11-13 决定暂不实现 Chat Completions。这些数据先保留，以后要加这个协议时直接用。

- 端点：`POST https://api.deepseek.com/chat/completions`，请求头 `Authorization: Bearer <key>`；模型 `deepseek-flash`
- 请求体按 pi 的 `buildParams` 对 DeepSeek 的兼容规则（`detectCompat` 里 `isDeepSeek` 的分支）构造：`stream: true`、`stream_options: {include_usage: true}`、**`max_tokens`**（不是 `max_completion_tokens`）、`thinking: {type: "enabled"}`、`reasoning_effort`，工具写成 `{type: "function", function: {name, description, parameters, strict}}`。

| 文件 | 内容 |
|---|---|
| `completions-text.sse` | 纯文本：先是一串 `delta.reasoning_content`，然后是一串 `delta.content`，最后一个 chunk 带 `finish_reason: "stop"` 和 usage，再是 `data: [DONE]` |
| `completions-tool.sse` | 两个并行工具调用：`delta.tool_calls[i]` 按 `index` 区分；每个调用的第一个片段带 `id`、`type`、`function.name`，后面只有 `function.arguments` 的片段；`finish_reason: "tool_calls"` |
| `completions-tool-result.sse` | **第二轮**。请求按 pi 的 `convertMessages` 回放：user → assistant（`content: null`、`reasoning_content` 是上一轮的思考文本、`tool_calls`，参数重新 `JSON.stringify`）→ 两条 `role: "tool"` 消息（带 `tool_call_id`）。模型根据工具结果作答 |
| `completions-error-401.json` | key 错误时的错误体（和 Responses 端点一样是 `{error: {message, type, param, code}}`） |

和 Anthropic、Responses 最大的不同：**没有任何块边界事件**，也没有 `event:` 行，每行都是 `data: {chunk}`。思考从什么时候结束、文本从什么时候开始、某个工具调用的参数是否已经完整，都要 provider 自己根据"换了字段 / 换了 index / 流结束"推断。流的结束标志是 `data: [DONE]`。

### 和官方 OpenAI API 的差异

- 思考在 `delta.reasoning_content` 里（官方 OpenAI 的 Chat Completions 不返回推理内容）。pi 依次检查 `reasoning_content`、`reasoning`、`reasoning_text` 三个字段名，把用到的字段名存进 `thinkingSignature`，回放时写回同名字段。
- **usage 和 `finish_reason` 在同一个 chunk 里**。官方 OpenAI 是在最后单独发一个 `choices: []` 的 chunk 带 usage，所以解析器不能假设"usage chunk 没有 choices"。
- usage 里除了标准的 `prompt_tokens_details.cached_tokens`，还有 DeepSeek 自己的 `prompt_cache_hit_tokens` / `prompt_cache_miss_tokens`。`prompt_tokens` 同样**包含**缓存命中：`completions-tool.sse` 里是 298 = 128 命中 + 170 未命中。
- pi 对 DeepSeek 设置了 `requiresReasoningContentOnAssistantMessages`（回放的 assistant 消息必须带 `reasoning_content`）。实测 `deepseek-flash` 不带也不报错，可能是别的 DeepSeek 模型需要，没有验证。
- 只带 `stream_options` 不带 `stream: true` 会返回 400（"stream_options should be set along with stream = true"）。

## Responses 协议（`responses-*`）

2026-11-13 录制。来源是 **DeepSeek 的 Responses 兼容端点**，不是 api.openai.com：

- 端点：`POST https://api.deepseek.com/responses`（`/v1/responses` 也可以），请求头 `Authorization: Bearer <key>`
- 模型：`deepseek-flash`
- 请求体在 `*.request.json`，字段和 pi 的 `buildParams` 一致：`stream: true`、`store: false`、`max_output_tokens`、`reasoning: {effort, summary: "auto"}`、`include: ["reasoning.encrypted_content"]`，工具写成 `{type: "function", name, description, parameters, strict: false}`。

| 文件 | 内容 |
|---|---|
| `responses-text.sse` | 纯文本回复：reasoning item → message item（`output_text`）→ `response.completed` |
| `responses-tool.sse` | 两个**并行**工具调用：reasoning item → 两个 function_call item（参数通过 `function_call_arguments.delta` 一段段到达）→ `response.completed` |
| `responses-tool-result.sse` | **第二轮**。请求（`responses-tool-result.request.json`）按 pi 的 `convertResponsesMessages` 回放历史：user → reasoning item（原样发回）→ 两个 function_call item → 两个 function_call_output item。模型根据工具结果作答 |
| `responses-error-401.json` | key 错误时的错误体（HTTP 401） |

事件顺序（`text`）：`response.created` → `response.in_progress` → `output_item.added(reasoning)` → `content_part.added(reasoning_text)` → 多个 `reasoning_text.delta` → `reasoning_text.done` → `content_part.done` → `output_item.done(reasoning)` → `output_item.added(message)` → `content_part.added(output_text)` → 多个 `output_text.delta` → `output_text.done` → `content_part.done` → `output_item.done(message)` → `response.completed`。每个事件都带 `output_index` 和递增的 `sequence_number`。

### 和官方 OpenAI API 的差异（写测试时别把这些当成通用规律）

- **推理文本是思考原文**（`response.reasoning_text.delta`，`content[].type = "reasoning_text"`）。即使设了 `summary: "auto"`，`summary` 也总是空的，不会出现 `reasoning_summary_text.delta`。官方 OpenAI 的推理模型正好相反，只返回摘要。pi 的 `processResponsesStream` 两种事件都处理。
- **`encrypted_content` 不是加密数据**，只是 `"<response id>-0"`。goPi 的处理方式和真的一样：保存整个 reasoning item，原样发回。
- **item id 是 UUID**，不是 `fc_…` / `rs_…` / `msg_…`。按 pi 的规则，不以 `fc_` 开头的 function_call id 回放时不发送，只发 `call_id`。DeepSeek 接受这样做。
- `call_id` 的格式是 `call_00_…`。
- 第二轮的 `reasoning_tokens` 是 0，说明拿到工具结果后模型没有再思考。
- 错误体是 `{"error": {"message", "type", "param", "code"}}`，外层没有 `"type": "error"`，和 Anthropic 的错误体不一样。

### Usage

只在 `response.completed` 里出现：

```json
"usage":{"input_tokens":298,"input_tokens_details":{"cached_tokens":128},"output_tokens":103,"output_tokens_details":{"reasoning_tokens":35},"total_tokens":401}
```

`input_tokens`（298）**包含**缓存命中的 128。要对齐 pi 的 `Usage`：`input = 298 - 128 = 170`，`cacheRead = 128`。`reasoning_tokens` 已经算在 `output_tokens` 里。

换行全是 `\n`。仓库的 `.gitattributes` 把 `testdata/` 标成 `-text`，这些文件不会被转成 CRLF。
