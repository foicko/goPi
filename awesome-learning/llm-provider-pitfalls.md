# 对接 LLM API 的坑

## 中断后，每个 tool_use 都必须有对应的 tool_result

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

用户在工具执行期间中断，或者 assistant 消息被截断时，如果历史里有 `tool_use` 却没有对应的 `tool_result`，下一次请求会直接返回 **400**。处理办法：为每个没有结果的工具调用补上一条错误结果，比如 "Tool execution was aborted."。

**pi 实际是怎么做的**（2026-11-13 补充，来源：给 study 加注释时读 `transformMessages`）：不在中断那一刻补结果，而是在**每次发请求前**清洗历史。
- 被中断（`aborted`）或出错（`error`）的 assistant 消息**整条不回放**，它里面的工具调用也一起消失，不需要补结果。
- 其余"孤儿"工具调用（有 toolCall 但后面没有对应 toolResult）补一条 `"No result provided"` 的错误结果。
- `failToolCallsFromTruncatedMessage` 处理的是另一种情况：`stopReason = length`（输出被 max_tokens 截断）。这时参数可能是半截的，所以每个调用都不执行，直接返回错误结果。

相关：`study/07-openai-provider/transform-messages.ts` 的第二遍处理；`study/03-agent-loop/agent-loop.ts` 的 `failToolCallsFromTruncatedMessage`；[`protocol/testdata/abort.jsonl`](../protocol/testdata/abort.jsonl)

## thinking 块要原样发回；换模型时丢弃

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议（2026-11-13 按 pi 当前代码修正）

Anthropic 要求 thinking 块和它的签名原样回传。如果中途换了模型，新模型无法验证这个签名。
- **pi 当前的做法是丢弃别的模型生成的 thinking**，不转成文本。原因：可读的思考内容如果以普通文本发过去，新模型会把它当成可见回复的一部分。
- 同一模型但没有签名的 thinking（例如流在签名到达之前被中断了）：Anthropic provider 会把它降级成普通 text 块发送。
- 早先记录的"降级成普通文本"是旧版本的行为。

相关：`study/07-openai-provider/transform-messages.ts` 第一遍处理里的 thinking 分支；`study/02-anthropic-provider/anthropic-messages.ts` 的 `convertMessages`

## Prompt caching 能省很多钱

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

给 system 和最近几条消息加上 `cache_control`，从第 2 轮开始，大部分输入都会变成 cacheRead，价格大约是普通 input 的十分之一。在 Web UI Inspector 的"用量"页可以直观看到这一点。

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

**用官方 SDK 会不会更好？**（2026-11-13 补充，来源：用户问"我也用官方 sdk 会不会更好"）
- SDK 能省的只是"线路层"：HTTP、重试、SSE 解析、线上格式的结构体，每种协议大约 400–600 行。省不掉的是"翻译层"：统一消息 → 协议格式（`convertMessages`）、协议事件 → 统一事件（`stream` 里的翻译循环）、跨模型清洗（`transformMessages`），这些用不用 SDK 都得自己写，而且是 provider 代码的大头。pi 用了 SDK，Anthropic 文件照样近 2000 行。
- 对 goPi 的代价：①要学的东西（`content_block_delta`、签名、`input_json_delta` 的拼接）被 SDK 的累加器藏起来了；②Inspector 要原始请求体和原始 SSE，得另外包一层 `http.Client` 的 Transport 去抓；③两个 SDK（anthropic-sdk-go、openai-go）各有一套类型系统，统一层要对接两套；④兼容端点的非标准字段（DeepSeek 的 `thinking_tokens`、`reasoning_text`）在强类型结构体里要额外取原始 JSON。
- 结论：做产品时官方 SDK 是正常选择；goPi 以学习为目的，继续手写。折中做法：手写之后，可以拿 SDK 的源码或行为当参照，核对自己的解析和请求体。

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

## goPi 只适配两种协议：Anthropic Messages、Responses（Chat Completions 暂缓）

> 2026-11-13 · 来源：用户决定"不用适配更多的 Provider，只需要适配 Anthropic/Chat Completion/Response 这三种"

**决定**：goPi 只实现三种线上协议（pi 里叫 API 实现），不移植 pi-ai 的厂商目录、自动鉴权解析、OAuth、按 baseUrl 自动检测 compat 等内容。
- Anthropic Messages：阶段 1，`ai/providers/anthropic`。
- OpenAI Chat Completions 和 OpenAI Responses：阶段 7（2026-11-13 调整顺序后是阶段 8），同在 `ai/providers/openai`，分两个文件，共用鉴权和 SSE 读取。
- 其他厂商（Ollama、vLLM、OpenRouter、DeepSeek……）都按"协议类型 + baseUrl + key"配置接入，不为每家写代码。

**pi 里对应的概念**：pi 区分 provider（厂商，负责模型目录和鉴权）和 API（线上协议），三十多个 provider 共用不到十种 API，大部分走 `openai-completions`。goPi 相当于只保留了 API 这一层，provider 退化成一条配置。

**为什么还要单独做 Responses**：它和 Chat Completions 是两套不同的协议。输入输出都以 item 为单位（message、function_call、function_call_output、reasoning）；推理内容以加密的 reasoning item 返回，回放时必须原样带回（类似 Anthropic 的 thinking 签名）；流式事件按 item 和 content part 划分边界（`response.output_item.added`、`response.output_text.delta` 等）。所以它更接近 Anthropic 的"有块边界"，而不像 Chat Completions 那样要惰性建块。三种协议放在一起，正好检验 goPi 的统一抽象设计得对不对。

**更新（2026-11-13，来源：用户决定"Chat Completions 额外做的适配太多，先不实现了"）**：Chat Completions 暂缓，只做 Anthropic Messages 和 Responses。
- 为什么它适配多：协议本身没有块边界，要惰性建块、靠换字段或换 index 推断块结束；而且各家的方言很多。pi 光是 `detectCompat` 就要区分思考字段名（`reasoning_content` / `reasoning` / `reasoning_text`）、思考开关的格式（`thinkingFormat` 有十来种）、`max_tokens` 还是 `max_completion_tokens`、是否支持 `store` 和 developer 角色、回放时是否必须带 `reasoning_content`。录制 DeepSeek 数据时还碰到了 usage 和 `finish_reason` 在同一个 chunk 里。
- 两种协议都有块边界，统一抽象更干净；Responses 也足以检验"换模型时消息怎么转换"（两种 id、加密推理、item 化）。
- 代价：**只支持 Chat Completions 的兼容端点暂时接不进来**，接入前要确认端点有 `/responses`（DeepSeek 有）。
- 已保留的东西：`study/07-openai-provider/openai-completions.ts`（带注释）、`ai/providers/openai/testdata/completions-*`（含第二轮回放）、本文件里"Anthropic 和 OpenAI Chat Completions 的流式差异"这一条。以后要加，放在 `ai/providers/openai/completions.go`。

**代价**：没有模型目录，就没有上下文窗口、最大输出、单价、是否支持推理这些元数据，但压缩和费用统计都要用到它们（见 [open-questions.md](open-questions.md)）。

相关：[docs/roadmap.md](../docs/roadmap.md) 阶段 8；`study/07-openai-provider/openai-responses.ts`、`openai-responses-shared.ts`

## Responses 协议要点：item、两个 id、加密推理、store:false

> 2026-11-13 · 来源：把 openai-responses.ts / openai-responses-shared.ts 加入 study/07 并加注释时

- **一条 assistant 消息拆成多个 item**：thinking → `reasoning` item，text → `message` item（`output_text`），toolCall → `function_call` item；工具结果是独立的 `function_call_output` item。按原顺序放进 `input`。
- **工具调用有两个 id**：`call_id` 用来和 `function_call_output` 配对；item 的 `id` 是 function_call 这个 item 自己的 id（必须 `fc_` 开头、最长 64 字符）。pi 把两者拼成 `"call_id|item_id"` 存进 `ToolCall.id`；回放给不同模型时去掉 item id，来自别家的 id 哈希成 `fc_xxx`。goPi 也要决定怎么存这两个 id。
- **推理**：`reasoning.summary: "auto"` 只能拿到可读的摘要；`include: ["reasoning.encrypted_content"]` 拿到加密的完整推理。pi 把整个 reasoning item 的 JSON 存进 `thinkingSignature`，下一轮原样放回 input；没有签名的 thinking 直接丢弃。这和 Anthropic 的 thinking 签名是同一种思路：不透明，原样回传。
- **`store: false`**：不在服务端保存回复，所以不用 `previous_response_id`，每次都发完整历史。三种协议都按"无状态、每次发全量"使用，切换模型才简单。
- **流事件带 `output_index`**：`output_item.added` 建块，各种 `*.delta` 追加，`output_item.done` 用权威内容覆盖并结束块；usage 和最终状态只在 `response.completed` / `response.incomplete` 里。没有专门的"要调用工具"状态：有工具调用且 completed 就当 toolUse；`incomplete` 且原因为 `max_output_tokens` 才是 length。
- **usage 口径**和 Chat Completions 一样：`input_tokens` 含缓存命中，要减去 `cached_tokens`。

相关：`study/07-openai-provider/openai-responses-shared.ts` 的 `convertResponsesMessages`、`processResponsesStream`、`mapStopReason`；`openai-responses.ts` 的 `buildParams`

## DeepSeek 一个 key 能测三种协议；但它的怪癖不要当成通用规律

> 2026-11-13 · 来源：用户提供 DeepSeek 的 key，要求完成阶段 0（T0.4），随后又要求"也做一下 Response 协议的"

| 协议 | 端点 | 鉴权头 |
|---|---|---|
| Anthropic Messages | `https://api.deepseek.com/anthropic/v1/messages`（baseUrl 要带 `/anthropic`） | `x-api-key` |
| OpenAI Chat Completions | `https://api.deepseek.com/chat/completions` | `Authorization: Bearer` |
| OpenAI Responses | `https://api.deepseek.com/responses`（`/v1/responses` 也行） | `Authorization: Bearer` |

所以阶段 8（Responses）不用另外申请 OpenAI 的 key。录制时观察到：
- Anthropic 端点接受 `anthropic-version: 2026-10-21`、`thinking: adaptive`、`output_config.effort`，事件序列和官方一致（中间夹着 `ping`）。
- **"签名"都是假的**：Anthropic 端点的 thinking 签名就是消息 id；Responses 端点的 `encrypted_content` 是 `"<response id>-0"`。处理方式不变：原样保存、原样回传。
- **id 格式不同**：工具调用 id 是 `call_00_…`；Responses 的 item id 是 UUID，不是 `fc_` / `rs_` 开头。代码不能假设 id 格式。
- **Responses 返回推理原文**（`reasoning_text.delta`），`summary` 永远为空；官方 OpenAI 反过来只给摘要（`reasoning_summary_text.delta`）。两种事件都要处理（pi 的 `processResponsesStream` 就是这样）。
- 一次回复里可以有**多个并行工具调用**，两种协议都录到了。
- **Responses 回放验证通过**：第二轮按 pi 的 `convertResponsesMessages` 拼 input：user → reasoning item（原样）→ function_call ×2（item id 不是 `fc_` 开头，按 pi 的规则不带，只带 `call_id`）→ function_call_output ×2。服务端接受，并根据工具结果作答。
- **Chat Completions 也录了并验证了回放**（2026-11-13 补充，来源：用户说"也录一下" Chat Completions）：pi 对 DeepSeek 用 `max_tokens` 而不是 `max_completion_tokens`，用 `thinking: {type: "enabled"}` 加 `reasoning_effort` 开启思考，思考在 `delta.reasoning_content` 里。**usage 和 `finish_reason` 在同一个 chunk**（官方 OpenAI 是单独一个 `choices: []` 的 chunk），解析器不能假设 usage chunk 里没有 choices。pi 要求回放的 assistant 消息带 `reasoning_content`，但实测 `deepseek-flash` 不带也不报错。只带 `stream_options` 不带 `stream: true` 会 400。
- **用 goPi 自己的客户端实测**（2026-11-13，来源：阶段 1 的 `TestLiveTwoTurnToolUse`）：Anthropic 端点接受回放的 thinking 签名、tool_use 和 tool_result；第二轮 `cache_read_input_tokens=256`，说明 `cache_control` 生效了；`output_config.effort: "medium"` 也被接受，虽然 `/models` 只列了 low/high/max。
- 错误体不同：Anthropic 是 `{type: "error", error: {type, message}}`，Responses 是 `{error: {message, type, param, code}}`。

相关：[ai/providers/anthropic/testdata/README.md](../ai/providers/anthropic/testdata/README.md)、[ai/providers/openai/testdata/README.md](../ai/providers/openai/testdata/README.md)、[docs/notes/00-overview.md](../docs/notes/00-overview.md) 的 T0.4

## 实现 Responses provider 时的几个细节，以及"会话中途换协议"为什么能成立

> 2026-11-14 · 来源：实现阶段 8（pi 的 openai-responses.ts、openai-responses-shared.ts）

- **以 `output_item.done` 为准**：增量（`*.delta`）只是为了界面上能流式显示；item 结束时服务端把完整内容再给一遍，pi 用它覆盖拼出来的结果。工具参数也一样：`function_call_arguments.done` 和 `output_item.done` 都带完整参数。goPi 在拼出来的正好是完整参数的前缀时，把缺的那段补发成最后一个增量，否则直接替换。
- **签名就是整个 item**：thinking 的 `ThinkingSignature` 存整个 reasoning item 的 JSON，文本的 `TextSignature` 存 `{"v":1,"id":<message item id>,"phase":…}`。回放时 reasoning item 原样放回 `input`，message item 带上原来的 id。和 Anthropic 一样，签名对我们是不透明的。
- **`msg_pi_N` 的 N 不是消息下标**：pi 在跳过的消息（例如内容为空）上 `continue`，也就跳过了计数；照着 `range` 的下标写就会和 pi 不一致。
- **usage 要减缓存**：`input_tokens` 包含 `cached_tokens`（和 `cache_write_tokens`），减掉以后和 Anthropic 的 `input` 口径一样，Inspector 的缓存命中率才可比。
- **错误信息以 "HTTP <状态码>" 开头**：重试判断（`ai.IsRetryableAssistantError`）和上下文超长判断（`ai.IsContextOverflow`）都看错误文字，所以两个 provider 用同一种格式。
- **`shortHash` 要逐位等于 pi**：它用来把别家的 item id 变成 `fc_xxx`。JS 的 `charCodeAt` 按 UTF-16 码元遍历、`Math.imul` 是 32 位乘法，Go 里用 `uint32` 乘法加 UTF-16 展开就逐位相同（测试里的期望值是在 Node 里用 pi 的函数算的）。

**为什么能中途换协议**：每次请求前，`ai.TransformMessages` 先按"是不是同一个模型"清洗历史，判断依据是 Provider、API、Model 三个都相同。换了协议，API 就不同，旧回复全部按"别的模型"处理：思考整块丢掉（它的签名只有原来的协议认）、文本去掉签名、工具调用的 id 交给目标 provider 的改写函数（Anthropic 只接受 `[a-zA-Z0-9_-]`，`call_id|item_id` 里的 `|` 变成 `_`；Responses 只认 `call_id`，别家的 item id 不发或者哈希成 `fc_`），工具结果的 id 跟着改，配对不会断。离线验收测试 `TestSwitchProtocolsMidConversation` 用两个本地服务模拟两个端点，检查的就是这几条。

**一个 key 两种协议**：设置里只有一个 API key，所以在 DeepSeek 的两个端点之间切换不用改 key；换到别家的端点时要在设置页面里换 key。

相关：[ai/providers/openai/](../ai/providers/openai/)、[ai/transform.go](../ai/transform.go)、[ai/providers/openai/switch_test.go](../ai/providers/openai/switch_test.go)

## 坑：DeepSeek 报 "unsupported image"，原因是 PNG 的 IEND 块 CRC 坏了

> 2026-11-15 · 来源：用户给 `deepseek-flash` 打开"看图"后发图，得到 `HTTP 400 … input[129].content[1]: You have uploaded an unsupported image`

- `deepseek-flash` **确实支持图片**（[官方 Vision 文档](https://api-docs.deepseek.com/guides/vision/)：JPEG/PNG/GIF/WebP，格式按文件内容识别；Responses 用 `input_image` + data URL，和 goPi 的 `convertUserContent` 一致；assistant 消息里放图片会 400）。我一开始误判成"DeepSeek 不收图片"，查了文档才纠正：**先查文档或抓请求，再下结论**。
- 真正的原因：那张 PNG（带 SillyTavern 角色卡的 `chara`/`ccv3` 文本块）结尾的 `IEND` 块 CRC 写错了。看图软件大多忽略，严格的解码器拒收。图片只有 720×1098，`tools.ProcessImage` 不需要缩放，按 pi 的做法原样发出。
- `input[129].content[1]` 的读法：请求里第 130 个 input item 的第 2 个内容块，用来在请求体里找到出错的那张图。
- 坏图留在历史里，"看图"开着时之后每次请求都会 400：用"重新编辑"从那条消息之前分支，或把图重新保存（画图另存、截图）再发。
- 未做的改进（用户暂时不要）：发送前把 PNG 解码再重新编码，清掉损坏的块和元数据。这和 pi 不同，做的话要在注释里写明。
