# goPi 学习任务清单

把 [roadmap.md](roadmap.md) 的阶段拆成一个个小任务。每个任务都写明：读什么、做什么、怎样算完成，以及做完后要能回答的问题。

用法：
- 按顺序做，做完一项就把 `[ ]` 改成 `[x]`。
- 每完成一项（或卡住了），告诉 Claude 任务编号，可以让它 review 代码、补测试、解释概念。
- 每个阶段结束时，在 `docs/notes/` 写一份阶段笔记（格式见 [notes/README.md](notes/README.md)）。
- 目前展开到阶段 2，做完一个阶段再展开下一个。
- 阶段 0、1 已完成（2026-11-13，用户要求后由 Claude 实现），实现说明见 [notes/01-anthropic-provider.md](notes/01-anthropic-provider.md)。

---

## 阶段 0：开工前（约半天）

### [x] T0.1 建立全局概念

- **读**：`study/00-overview/how-pi-works.md`、`study/00-overview/message-types.md`。
- **做**：回答 [awesome-learning/open-questions.md](../awesome-learning/open-questions.md) 里"读完 00-overview 后的自测题"的 4 道题，写进 `docs/notes/00-overview.md`。
- **完成标准**：4 道题都有答案，并且每个答案都指出依据（文件名 + 段落或函数名）。答不上来的，记下卡在哪里。

### [x] T0.2 Go 设计决定一：消息的联合类型怎么表示

- **读**：`study/01-ai-types/types.ts` 里 `Message`、`UserMessage`、`AssistantMessage`、`ToolResultMessage` 和各种 content 块的定义；`study/00-overview/message-types.md`。
- **做**：在 `docs/notes/00-overview.md` 里比较至少两种方案，选定一种并写明理由。可以先写一个 30 行左右的小实验验证，例如一个 `Content` 接口加上几个具体类型，再加一个按 `type` 字段分发的 `UnmarshalJSON`。
- **完成标准**：写清楚三件事：①JSON 里的 `"type": "text"` 怎么变成 Go 里的具体类型；②`AssistantMessage.Content` 里混着 text / thinking / toolCall 时怎么遍历；③以后要加新的块类型时改哪里。
- **思考题**：pi 用 TypeScript 的联合类型，`switch (block.type)` 就能自动收窄类型。在 Go 里，你用 type switch 还是 `Kind()` 方法？两者在"漏处理某个类型"时，哪个更容易发现？

### [x] T0.3 Go 设计决定二：流用 channel 还是 `iter.Seq2`

- **读**：`study/01-ai-types/event-stream.ts`（先读开头的导读）。
- **做**：在笔记里写下你的选择。要回答：①生产者（provider 的 goroutine）和消费者（agent 循环）怎么解耦；②消费者中途不读了，生产者会不会泄漏；③最终的 `AssistantMessage` 怎么拿到（对应 pi 的 `result()`）；④错误走事件还是走 `error` 返回值。
- **完成标准**：笔记里有一段伪代码，展示 agent 循环怎么消费这个流。

### [x] T0.4 录制真实的 SSE 响应，作为离线测试数据

后面所有的解析测试都用这些文件，这样跑测试不需要联网，也不花钱。需要一个 Anthropic API key（每个请求只花不到一分钱）。

- **做**：在 `ai/providers/anthropic/testdata/` 下录 3 个文件。先在 Git Bash 里 `export ANTHROPIC_API_KEY=...`。

  纯文本回复：
  ```bash
  curl -sN https://api.anthropic.com/v1/messages \
    -H "x-api-key: $ANTHROPIC_API_KEY" \
    -H "anthropic-version: 2026-10-21" \
    -H "content-type: application/json" \
    -d '{"model":"claude-opus-5-5","max_tokens":2048,"stream":true,
         "thinking":{"type":"adaptive","display":"summarized"},
         "output_config":{"effort":"low"},
         "messages":[{"role":"user","content":"用一句话介绍 Go 语言"}]}' \
    > ai/providers/anthropic/testdata/text.sse
  ```

  带工具调用（看 `input_json_delta` 怎么一段段到达）：
  ```bash
  curl -sN https://api.anthropic.com/v1/messages \
    -H "x-api-key: $ANTHROPIC_API_KEY" \
    -H "anthropic-version: 2026-10-21" \
    -H "content-type: application/json" \
    -d '{"model":"claude-opus-5-5","max_tokens":2048,"stream":true,
         "thinking":{"type":"adaptive","display":"summarized"},
         "output_config":{"effort":"low"},
         "tools":[{"name":"read_file","description":"Read a text file","eager_input_streaming":true,
                   "input_schema":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}}],
         "messages":[{"role":"user","content":"读一下 go.mod 和 README.md 这两个文件"}]}' \
    > ai/providers/anthropic/testdata/tool.sse
  ```

  错误响应（故意用错的 key，看错误体长什么样）：
  ```bash
  curl -s https://api.anthropic.com/v1/messages \
    -H "x-api-key: invalid" -H "anthropic-version: 2026-10-21" -H "content-type: application/json" \
    -d '{"model":"claude-opus-5-5","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}' \
    > ai/providers/anthropic/testdata/error-401.json
  ```
- **完成标准**：打开 `text.sse` 和 `tool.sse`，能对照 `study/02-anthropic-provider/anthropic-messages.ts` 里 `stream` 函数的 switch，说出每种 `event:` 的作用。特别找出 `thinking_delta`、`signature_delta`、`input_json_delta`、`message_delta` 里的 `usage` 和 `stop_reason`。
- **实际完成情况**（2026-11-13）：用的是 DeepSeek 的 Anthropic 兼容端点（`https://api.deepseek.com/anthropic`，模型 `deepseek-flash`），请求体存成了 `*.request.json`。和官方 API 的差异见 testdata 下的 README。另外用同一个 key 录了 Responses 协议的数据（含第二轮回放），放在 `ai/providers/openai/testdata/`，阶段 7 用；那里的 Chat Completions 数据暂时用不上（该协议暂不实现）。
- **注意**：Claude Opus 5.5 总是会思考，所以纯文本回复里也会有 thinking 块和签名，这正好是要学的内容。`display: "summarized"` 让思考摘要可见，否则 thinking 的文本是空的。

---

## 阶段 1：ai 类型 + Anthropic provider

总目标见 [roadmap.md](roadmap.md) 阶段 1：写一个小 CLI，能流式打印模型的回复，也能解析出工具调用。每个任务都以 `go test ./ai/...` 通过为完成标准。

### [x] T1.1 消息与内容块类型（`ai/`）

- **读**：`study/01-ai-types/types.ts` 里消息、内容块、`Usage`、`StopReason`、`Tool` 这几部分（导读里标了范围）。
- **做**：按 T0.2 的决定定义 `UserMessage`、`AssistantMessage`、`ToolResultMessage`，`TextContent`、`ThinkingContent`（含 signature）、`ImageContent`、`ToolCall`，以及 `Usage`、`StopReason`、`Tool`（name、description、JSON Schema 形式的 parameters）。system 消息可以先不做。
- **完成标准**：一个 JSON 往返测试——拿 `message-types.md` 里的结构手写几条消息，`Marshal` 再 `Unmarshal` 回来后完全相等；未知的 `type` 要报错，不能静默丢掉。
- **思考题**：为什么 `ThinkingContent` 的签名必须原样保存？（见 `awesome-learning/llm-provider-pitfalls.md`）

### [x] T1.2 流式事件与事件流（`ai/`）

- **读**：`types.ts` 里的 `AssistantMessageEvent`；`event-stream.ts`。
- **做**：定义事件类型（start、text_start/delta/end、thinking_*、toolcall_*、done、error），按 T0.3 的决定实现事件流。
- **完成标准**：一个测试——起一个 goroutine 推入一串事件后结束，消费方能按顺序读到全部事件，并拿到最终的 `AssistantMessage`；`ctx` 取消后生产方能退出（可以用 `-race` 跑一遍）。

### [x] T1.3 SSE 解析器（`ai/providers/anthropic` 或公共的 `ai/sse`）

- **读**：`anthropic-messages.ts` 里的 `decodeSseLine`、`flushSseEvent`、`consumeLine`（看它怎么处理 `event:`、`data:` 和空行）。
- **做**：写一个只依赖 `io.Reader` 的解析函数，产出 `{Event, Data}`。要处理：多行 `data:`、`\r\n` 换行、以 `:` 开头的注释行、最后一个事件后面没有空行。
- **完成标准**：用 T0.4 的 `text.sse` 做测试，事件数量和类型序列都对；另写几个手工构造的小用例覆盖上面的边界情况。
- **提示**：这一层保持"愚蠢"——只切分事件，不解析 JSON、不认识 Anthropic。阶段 7 的 Responses 协议也会复用它。

### [x] T1.4 构造请求体（`ai/providers/anthropic`）

- **读**：`anthropic-messages.ts` 里的 `convertMessages`、`convertTools`、`buildParams`（只看主流程）。
- **做**：把统一的上下文（system prompt + 消息 + 工具）转换成 Anthropic 的请求体：`model`、`max_tokens`、`system`、`messages`、`tools`、`stream: true`，以及 thinking 和 effort。
- **完成标准**：一个 golden 测试——上下文为"user → assistant（带 thinking + toolCall）→ 两条 toolResult"时，生成的 JSON 要满足：两条 tool_result 合并在同一条 user 消息里；thinking 块和签名原样回传；工具的 `input` 是对象而不是字符串。
- **思考题**：如果 assistant 消息是被中断的（`stopReason: "aborted"`），回放时该怎么处理？（提示：`study/07-openai-provider/transform-messages.ts`，以及 `awesome-learning/llm-provider-pitfalls.md` 第一条）

### [x] T1.5 把 SSE 事件翻译成统一事件（`ai/providers/anthropic`）

- **读**：`anthropic-messages.ts` 里 `stream` 函数中处理 `message_start`、`content_block_start`、`content_block_delta`、`content_block_stop`、`message_delta` 的部分；`mapStopReason`。
- **做**：维护一个正在构建的 `AssistantMessage`，每收到一个 SSE 事件就更新它，并发出对应的统一事件。工具参数先**累积成原始字符串，到 `content_block_stop` 时再整体 `json.Unmarshal`**；边流边解析残缺 JSON（`streaming-json.ts`）以后再补。
- **完成标准**：分别用 `text.sse` 和 `tool.sse` 驱动，断言：①事件类型序列；②最终消息的 content（文本、thinking 文本和签名、工具调用的 name 和解析后的参数）；③usage（input 来自 `message_start`，output 来自 `message_delta`）；④stopReason（`tool_use` → `toolUse`）。
- **思考题**：`message_delta` 里的 output token 数是增量还是累计值？如果用错了，Inspector 会显示什么？

### [x] T1.6 发起 HTTP 请求（`ai/providers/anthropic`）

- **读**：`anthropic-messages.ts` 的 `stream` 函数整体结构（同步返回流、后台干活、错误进流）；`awesome-learning/llm-provider-pitfalls.md` 的"provider 的统一结构"。
- **做**：`POST {baseUrl}/v1/messages`，带 `x-api-key`、`anthropic-version`、`content-type` 三个请求头。所有错误都变成流里的 error 事件，不向调用方返回 error。同时把**原始请求体和原始 SSE 文本**保留下来（阶段 5 的 Inspector 要用）。
- **完成标准**：用 `httptest.Server` 回放 testdata 写三个测试——①正常流；②返回 401 + `error-401.json` 时，得到 `stopReason: error`，错误信息里带上服务端的 message；③流到一半取消 `ctx`，得到 `stopReason: aborted`，并保留已经收到的部分内容。

### [x] T1.7 打印模式 CLI（`cmd/gopi`）

- **做**：`go run ./cmd/gopi -p "你好"`，从环境变量读 key，流式打印文本，把 thinking 打印成灰色或带前缀；给模型一个假工具（例如 `get_time`），打印出解析到的工具名和参数。这一步还不执行工具，那是阶段 2 的事。
- **完成标准**：真实调用一次，能看到流式输出、一次工具调用，以及最后的 usage 和 stopReason。

### [x] T1.8 阶段 1 笔记

- **做**：写 `docs/notes/01-anthropic-provider.md`，内容包括：pi 是怎么做的（写函数名）、你在 Go 里怎么做的以及为什么、踩过的坑、还没想明白的问题。
- **完成标准**：把 [roadmap.md](roadmap.md) 阶段 1 的方框打勾。

---

## 阶段 2：agent 循环 + read/write/edit/bash

总目标见 [roadmap.md](roadmap.md) 阶段 2：打印模式下 agent 能连续调用多次工具完成一个小改动；用假 provider 写的单元测试能通过。先只做**顺序执行**工具，并行执行、插话、中断、审批都留到阶段 6。

### [ ] T2.1 假 provider

- **读**：`study/03-agent-loop/faux.ts`。
- **做**：一个按脚本回放的 provider：给它一串预先写好的 `AssistantMessage`（文本、工具调用），每次 Stream 按顺序吐出一条，并把文本拆成几个 delta 发事件。方法签名和 `anthropic.Client.Stream` 一样。
- **完成标准**：测试里能用它模拟"先调用工具、再根据结果回答"的两轮对话，不联网。
- **思考题**：agent 应该依赖具体的 `*anthropic.Client`，还是一个接口？这是第一次需要在 ai 层之外抽出一个 `StreamFunc` / `Provider` 接口的地方，它最少需要哪些方法？

### [ ] T2.2 agent 的类型和事件（`agent/`）

- **读**：`study/03-agent-loop/types.ts`（`AgentTool`、`AgentEvent`、`AgentContext`）；`study/05-event-protocol/json.md` 里事件的样子。
- **做**：定义工具接口（定义 + `Execute(ctx, args)`）、工具结果（给模型的 content + 给 UI 的 details）、`AgentEvent`（agent_start/end、turn_start/end、message_start/update/end、tool_execution_start/update/end）。
- **完成标准**：类型能编译，事件能序列化成和 pi 相近的 JSON。

### [ ] T2.3 runLoop（顺序执行）

- **读**：`agent-loop.ts` 的 `runLoop`、`streamAssistantResponse`、`executeToolCallsSequential`、`prepareToolCall`、`failToolCallsFromTruncatedMessage`。
- **做**：流式拿 assistant 消息 → 有工具调用就逐个执行 → 追加 toolResult → 再来一轮，直到没有工具调用。找不到工具、参数不合法（`ArgumentsError`）、工具返回错误，都变成 `IsError` 的 toolResult 交还给模型，而不是让循环失败。`stopReason: length` 时所有调用都不执行，直接返回错误结果。
- **完成标准**：用 T2.1 的假 provider 测四种情况：两轮工具调用后正常结束、未知工具、参数错误、provider 返回 error 时循环结束。

### [ ] T2.4 执行环境接口 + read / write（`tools/`）

- **读**：`study/04-tools/read.ts`、`write.ts`、`path-utils.ts`；awesome-learning/agent-architecture.md 的"pi 没有内置沙盒"。
- **做**：一个小接口（读文件、写文件、执行命令……），本地实现 + 测试用的内存实现；read（支持行号范围，读图片可以先不做）、write（自动创建目录）。
- **完成标准**：工具测试全部跑在内存实现上。

### [ ] T2.5 edit（精确字符串替换）

- **读**：`edit.ts`、`edit-diff.ts`；awesome-learning/windows-go-pitfalls.md 的"edit 工具要处理 CRLF"。
- **做**：oldText 必须唯一匹配；CRLF 文件改完还是 CRLF；details 里给出 diff。
- **完成标准**：唯一匹配、不存在、多处匹配、CRLF、BOM 五种情况的测试。

### [ ] T2.6 输出截断

- **读**：`truncate.ts`。
- **做**：按行数和字节数截断（保留头部或尾部），完整输出写进临时文件，并在结果里告诉模型路径。
- **完成标准**：边界测试（恰好等于上限、多字节字符不会被截在中间）。

### [ ] T2.7 bash

- **读**：`bash.ts`、`bash-executor.ts`、`powershell.ts`；windows-go-pitfalls.md 的前三条。
- **做**：优先 Git Bash，找不到退回 PowerShell；超时和 ctx 取消时杀掉整棵进程树（Windows 用 Job Object）；GBK 输出转 UTF-8；输出走 T2.6 的截断。
- **完成标准**：`echo`、退出码非 0、超时、取消后子进程确实被杀掉（例如 `sleep 100`）、中文输出，五种情况的测试。

### [ ] T2.8 打印模式接上 agent + 阶段 2 笔记

- **做**：`gopi -p "把 README 的标题改成 goPi"` 真的调用工具去改文件，每个工具调用和结果都打印出来。写 `docs/notes/02-agent-loop.md`，在路线图上打勾。
- **完成标准**：真实跑通一次多步改动。

---

## 阶段 3 及以后

做完阶段 2 再展开。
