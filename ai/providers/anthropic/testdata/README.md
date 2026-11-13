# Anthropic provider 的离线测试数据

2026-11-13 录制（T0.4）。来源是 **DeepSeek 的 Anthropic 兼容端点**，不是 api.anthropic.com：

- 端点：`POST https://api.deepseek.com/anthropic/v1/messages`（注意 baseUrl 要带 `/anthropic`，`https://api.deepseek.com` 本身是 OpenAI 兼容接口）
- 模型：`deepseek-flash`，请求头 `anthropic-version: 2026-10-21`
- 请求体见 `*.request.json`（用 `curl --data-binary @text.request.json` 发送；Git Bash 里直接在 `-d` 参数写中文会被转成本地代码页，服务端报 "invalid unicode code point"）

| 文件 | 内容 |
|---|---|
| `text.sse` | 纯文本回复：thinking 块（带 `signature_delta`）→ text 块 → `stop_reason: end_turn` |
| `tool.sse` | 两个**并行**工具调用：thinking 块 → 两个 `tool_use` 块（`input_json_delta` 一小段一小段到达）→ `stop_reason: tool_use` |
| `error-401.json` | 错误的 key 返回的错误体（HTTP 401，`authentication_error`） |

## 和官方 Anthropic API 的差异（写测试时别把这些当成通用规律）

- **thinking 签名就是消息 id**（`signature_delta` 的值等于 `message_start` 里的 `message.id`），不是加密数据。官方 API 的签名是一长串不透明的 base64。对 goPi 来说两者处理方式一样：原样保存、原样回传。
- `display: "summarized"`：返回的思考文本看起来是原始的思考过程，不像摘要（没有做不带它的对照录制）。
- `eager_input_streaming`：参数按 token 一小段一小段到达；同样没有做不带它的对照录制，不确定 DeepSeek 是否识别这个字段。
- `message_delta.usage` 里除了 `output_tokens` 还重复给了 `input_tokens`，并多了 `output_tokens_details.thinking_tokens`（思考 token 已经算在 `output_tokens` 里）。
- 工具调用 id 是 `call_00_...` 格式（官方是 `toolu_...`）。代码不应假设 id 的格式。
- 有 `event: ping`，解析器要能忽略未知事件。
- 文件以 `\n\n` 结尾，换行全是 `\n`。仓库的 `.gitattributes` 把 `testdata/` 设成 `-text`，防止 Windows 检出时被转成 CRLF。
