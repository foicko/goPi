# OpenAI provider 的离线测试数据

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
