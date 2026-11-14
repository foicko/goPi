# goPi 学习任务清单

把 [roadmap.md](roadmap.md) 的阶段拆成一个个小任务。每个任务都写明：读什么、做什么、怎样算完成，以及做完后要能回答的问题。

用法：
- 按顺序做，做完一项就把 `[ ]` 改成 `[x]`。
- 每完成一项（或卡住了），告诉 Claude 任务编号，可以让它 review 代码、补测试、解释概念。
- 每个阶段结束时，在 `docs/notes/` 写一份阶段笔记（格式见 [notes/README.md](notes/README.md)）。
- 目前展开到阶段 3（阶段 3 应用户要求提前规划），做完一个阶段再展开下一个。
- 2026-11-13 调整了阶段顺序（审批提前到 2、3，上下文管理提前到 5，Inspector 和 Responses 放到最后），理由见 [roadmap.md](roadmap.md) 开头。
- 阶段 0、1 已完成（2026-11-13，用户要求后由 Claude 实现），实现说明见 [notes/01-anthropic-provider.md](notes/01-anthropic-provider.md)。
- 2026-11-13 起按 [harness-plan.md](harness-plan.md) 分工：**用户只写 Agent Loop、Event、Tool Use、Context 四块**，基础设施由 Claude 提供。下面标着"Claude 提供"的任务不用自己写，但"读"和"思考题"仍然值得看；它们的代码就是参考答案。
- **2026-11-14 起全部由 Claude 实现**（用户想直接学 Go 版，不读 TS）。阶段 2、3 的任务改为阅读材料：每个任务的"做完的标准"就是 Claude 的验收标准，"思考题"在 [awesome-learning/gopi-tour.md](../awesome-learning/gopi-tour.md) 对应的课里回答。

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
- **实际完成情况**（2026-11-13）：用的是 DeepSeek 的 Anthropic 兼容端点（`https://api.deepseek.com/anthropic`，模型 `deepseek-flash`），请求体存成了 `*.request.json`。和官方 API 的差异见 testdata 下的 README。另外用同一个 key 录了 Responses 协议的数据（含第二轮回放），放在 `ai/providers/openai/testdata/`，阶段 8 用；那里的 Chat Completions 数据暂时用不上（该协议暂不实现）。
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
- **提示**：这一层保持"愚蠢"——只切分事件，不解析 JSON、不认识 Anthropic。阶段 8 的 Responses 协议也会复用它。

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
- **做**：`POST {baseUrl}/v1/messages`，带 `x-api-key`、`anthropic-version`、`content-type` 三个请求头。所有错误都变成流里的 error 事件，不向调用方返回 error。同时把**原始请求体和原始 SSE 文本**保留下来（阶段 7 的 Inspector 要用）。
- **完成标准**：用 `httptest.Server` 回放 testdata 写三个测试——①正常流；②返回 401 + `error-401.json` 时，得到 `stopReason: error`，错误信息里带上服务端的 message；③流到一半取消 `ctx`，得到 `stopReason: aborted`，并保留已经收到的部分内容。

### [x] T1.7 打印模式 CLI（`cmd/gopi`）

- **做**：`go run ./cmd/gopi -p "你好"`，从环境变量读 key，流式打印文本，把 thinking 打印成灰色或带前缀；给模型一个假工具（例如 `get_time`），打印出解析到的工具名和参数。这一步还不执行工具，那是阶段 2 的事。
- **完成标准**：真实调用一次，能看到流式输出、一次工具调用，以及最后的 usage 和 stopReason。

### [x] T1.8 阶段 1 笔记

- **做**：写 `docs/notes/01-anthropic-provider.md`，内容包括：pi 是怎么做的（写函数名）、你在 Go 里怎么做的以及为什么、踩过的坑、还没想明白的问题。
- **完成标准**：把 [roadmap.md](roadmap.md) 阶段 1 的方框打勾。

---

## 阶段 2：agent 循环 + 工具 + system prompt + 命令行审批

总目标见 [roadmap.md](roadmap.md) 阶段 2：打印模式下 agent 能连续调用多次工具完成一个小改动，危险操作前在终端里确认；用假 provider 写的单元测试能通过。做完这一阶段，goPi 在命令行里就可以用了。

先只做**顺序执行**工具。并行执行和插话、追加留到阶段 6；Web 审批和中断在阶段 3。

**批次 1 已经提供**（直接用，不用自己写）：
- `ai.Provider` 接口（`ai/provider.go`）和假 provider `ai/providers/faux`；
- 工具参数校验 `ai.ValidateToolCall`（找工具 + JSON Schema 校验 + pi 的宽松类型转换，错误信息和 pi 相同）；
- 执行环境 `tools/env`（`Env` 接口、`Local`、测试用的 `Memory`）；命令执行 `tools/shell`（找 Git Bash / PowerShell、超时、杀进程树、GBK、去 ANSI）；diff `tools/diff`；
- 事件契约 [event-contract.md](event-contract.md) 和 `protocol` 包：`Runner` 接口、`Recorder`、`Check`。**你的 agent 的验收方式就是 `protocol.Check` 通过。**

### [x] T2.1 假 provider（Claude 提供）

- **代码**：`ai/providers/faux`。用法：`p := faux.New(faux.Reply(faux.Message(faux.Text("先看看"), faux.ToolCall("read", map[string]any{"path": "a.go"}))), faux.Reply(faux.Message(faux.Text("好了"))))`，每次 `Stream` 回放下一条；`p.Calls()` 返回每次收到的上下文，可以断言"第二次请求里带上了 toolResult"。
- **思考题**（仍然值得想）：agent 为什么依赖 `ai.Provider` 接口而不是 `*anthropic.Client`？接口为什么只有一个方法？对照 `study/03-agent-loop/faux.ts`。

### [ ] T2.2 agent 的类型和事件（`agent/`）

- **读**：`study/03-agent-loop/types.ts`（`AgentTool`、`AgentEvent`、`AgentContext`）；[event-contract.md](event-contract.md) 全文；`protocol/testdata/tools.jsonl`（一个正确的运行长什么样）。
- **做**：定义工具接口（名字、描述、参数 JSON Schema、`Execute(ctx, args, onUpdate)`）、工具结果（给模型的 content + 给 UI 的 details）、`AgentEvent` 的 Go 类型。Go 类型怎么设计由你决定，只要 `json.Marshal` 出来符合契约。
- **完成标准**：每种事件都能序列化成契约里的形状（可以拿 golden 文件里的行对照）。
- **思考题**：用一个扁平结构体还是每种事件一个类型？`ai.Event` 选了扁平结构体，理由对 agent 事件还成立吗？

### [ ] T2.3 runLoop（顺序执行）

- **读**：`agent-loop.ts` 的 `runLoop`、`streamAssistantResponse`、`executeToolCallsSequential`、`prepareToolCall`、`failToolCallsFromTruncatedMessage`。
- **做**：实现 `protocol.Runner`：流式拿 assistant 消息 → 有工具调用就逐个执行 → 追加 toolResult → 再来一轮，直到没有工具调用。找不到工具、参数不合法（用 `ai.ValidateToolCall`，它也处理 `ArgumentsError`）、工具返回错误，都变成 `IsError` 的 toolResult 交还给模型，而不是让循环失败。`stopReason: length` 时所有调用都不执行，直接返回错误结果。
- **完成标准**：用 `faux` + `protocol.Recorder` 测四种情况：两轮工具调用后正常结束、未知工具、参数错误、provider 返回 error 时循环结束。每个测试最后都 `protocol.Check(rec.Events())`。

### [ ] T2.4 read / write（`tools/`）

- **读**：`study/04-tools/read.ts`、`write.ts`、`path-utils.ts`；`tools/env/env.go` 的接口说明。
- **做**：两个工具都只通过 `env.Env` 访问文件。read：行号范围（offset / limit）、超长时截断（T2.6）、读图片可以先不做；write：自动创建目录（`Env.WriteFile` 已经做了 mkdir -p）。描述文字和错误信息尽量移植 pi 的原文。
- **完成标准**：工具测试全部跑在 `env.NewMemory` 上。

### [ ] T2.5 edit（精确字符串替换）

- **读**：`edit.ts`、`edit-diff.ts`；awesome-learning/windows-go-pitfalls.md 的"edit 工具要处理 CRLF"。
- **做**：oldText 必须唯一匹配；多处编辑（`edits[]`）；CRLF 文件改完还是 CRLF；BOM 保留。details 里的 diff 直接用 `diff.Display` 和 `diff.Unified`（Claude 提供，格式和 pi 一致）。
- **完成标准**：唯一匹配、不存在、多处匹配、CRLF、BOM 五种情况的测试。

### [ ] T2.6 输出截断

- **读**：`truncate.ts`。
- **做**：按行数和字节数截断（保留头部或尾部），完整输出写进临时文件，并在结果里告诉模型路径。
- **完成标准**：边界测试（恰好等于上限、多字节字符不会被截在中间）。

### [ ] T2.7 bash 工具

- **读**：`bash.ts`、`bash-executor.ts`、`powershell.ts`；`tools/shell/shell.go`（进程管理已经写好）。
- **做**：工具本身：参数（command、timeout）、描述文字（告诉模型是哪种 shell）、调用 `Env.Exec`、用 `OnOutput` 发 `tool_execution_update`、输出走 T2.6 的截断、退出码非 0 / 超时 / 中断时给模型的结果文字（对照 pi 的原文）。找 shell、杀进程树、GBK 这些 Claude 已经在 `tools/shell` 里做了。
- **完成标准**：在 `env.Memory` 上用脚本化的 `ExecFunc` 测：正常输出、退出码非 0、超时、中断、超长输出被截断；再加一个 `env.Local` 的真实 `echo` 测试。
- **思考题**：`shell.Result` 里的 `TimedOut`、`Cancelled`、`OutputCapped` 分别应该怎样告诉模型？

### [ ] T2.8 最简单的 system prompt

- **读**：`study/08-context-management/system-prompt.ts`，只看 pi 的基础指令怎么写（角色、工具使用准则、工作目录、日期）；AGENTS.md 和技能的部分留到阶段 5。
- **做**：一个函数，根据工作目录、操作系统和 shell（`shell.Default()` 告诉你是 Git Bash 还是 PowerShell）、日期、可用工具，拼出 system prompt。告诉模型：先读再改；改文件用 edit 而不是整个重写；命令在哪个 shell 里执行。
- **完成标准**：一个 golden 测试；真实调用时，模型会主动用工具，而不是让你自己去看文件。
- **思考题**：工具的说明应该写在 system prompt 里，还是写在工具定义的 description 里？两处的内容有什么分工？

### [ ] T2.9 工具审批（agent 一侧）

- **读**：`agent-loop.ts` 的 `prepareToolCall` 里 `beforeToolCall` 的调用；awesome-learning/agent-architecture.md 的"pi 没有内置沙盒"；[event-contract.md](event-contract.md) 的"审批"规则。
- **做**：在 `tool_execution_start` 之后、执行之前调用 `RunIO.Approve`（为 nil 时直接允许）。`deny` 时不执行，生成一条 `IsError` 的工具结果（"The user denied this tool call."）交还给模型，循环继续；`Approve` 返回 ctx 错误时，这个工具和本回合剩下的工具都以中断结果结束。哪些工具需要审批（read 不需要）由你的 agent 决定还是交给运行时决定，自己选并写下理由。终端里的 y/n 确认由 Claude 在 CLI（批次 2）里实现。
- **完成标准**：假 provider 测试：拒绝后模型收到错误结果、循环照常继续；等待审批时取消 ctx，运行以完整的事件序列结束（`protocol.Check` 通过，对照 `abort.jsonl`）。
- **思考题**：为什么审批事件（`tool_approval_request` / `resolved`）由运行时发，而不是 agent 发？

### [ ] T2.10 真实跑通 + 阶段 2 笔记

- **做**：CLI 接上 agent 由 Claude 在批次 2 完成。你用 `gopi -p "把 README 的标题改成 goPi"` 真实跑一次多步改动，中间至少确认一次。写 `docs/notes/02-agent-loop.md`，在路线图上打勾。
- **完成标准**：真实跑通一次多步改动。

---

## 阶段 3：HTTP + SSE + 聊天页面 + Web 审批与中断

总目标见 [roadmap.md](roadmap.md) 阶段 3：浏览器里能对话，能看到工具执行的事件，审批弹窗能让 agent 暂停和继续，能中断；agent 核心不引用任何 HTTP 代码。

**分工**：这一阶段大部分是服务端和前端，**由 Claude 在批次 2 提供**（T3.2–T3.5、T3.6 的服务端部分、T3.7、T3.8）。你要写的只有 T3.1（agent 一侧的中断），其余任务当作阅读材料：读代码、想思考题，或者让 Claude 讲。

**范围**：会话只放在内存里；命令只做 prompt、abort、approve；SSE 只做实时推送。断线后补发漏掉的事件、重启后恢复会话、重试是阶段 4 的事；插话和追加是阶段 6 的事。

**和 pi 的对应**：pi 没有 Web 服务，它给非终端前端的是 RPC 模式（stdin 收 JSONL 命令，stdout 输出 JSONL 事件，一个进程一个客户端）。所以分两类：
- **对齐 pi 的**：事件的种类、顺序和线上格式（`study/05-event-protocol/json.md`）；命令的语义（prompt 不等运行结束、运行中没指明插话还是追加的 prompt 报错、abort 等中断完成再返回）；agent 核心不认识任何前端。
- **审批**：pi 的核心只有 `beforeToolCall` 钩子，弹窗由扩展（`permission-gate.ts`）通过 RPC 的扩展 UI 协议实现：发一个 `extension_ui_request`，挂起等同一个 id 的 `extension_ui_response`。goPi 的 `tool_approval_request` 事件 + `POST /approve` 是同一个模式，只是做成了内置功能。
- **goPi 自己的**：传输层换成 HTTP POST + SSE；一个进程多个会话、一个会话多个订阅者（扇出、慢订阅者）；事件外面的 `{id, at}` 和断线补发；token、Origin/Host 校验（stdio 不需要这些）；嵌入的网页前端。这些没有 pi 的代码可以对照，设计依据见 [awesome-learning/webui-design.md](../awesome-learning/webui-design.md)。

**要学的东西**：服务端怎么写 SSE（`Flush`、心跳、客户端断开）；Go 1.22 的 ServeMux 路由（`"POST /api/sessions/{id}/prompt"`、`r.PathValue`）；一个事件发给多个订阅者（扇出），以及慢订阅者不能拖慢 agent；agent 的生命周期和 HTTP 请求分开；本地 Web 服务的安全问题（DNS rebinding、CSRF、启动 token）；`go:embed`；浏览器的 `EventSource`。

**阅读**：
- `study/05-event-protocol/json.md`：事件顺序、`message_update` 怎么去掉 partial、工具执行事件。
- `study/05-event-protocol/json-event.ts`：事件上线前的瘦身。
- `study/05-event-protocol/rpc.md` 和 `rpc-types.ts`：命令和事件分开的思路，`prompt` 为什么不等运行结束就返回。goPi 把命令换成 POST。
- `study/05-event-protocol/rpc-mode.ts`：只看带【注】的命令分派部分。
- [docs/webui-prototype.md](webui-prototype.md) 的"事件契约"，[awesome-learning/webui-design.md](../awesome-learning/webui-design.md) 前四条。
- `web/prototype/mock-agent.js` 的 `MockAgent` 类：真实后端要提供同样的接口。

### [ ] T3.1 中断（agent 一侧）

- **读**：`agent-loop.ts` 里 `signal` 的所有用法；[event-contract.md](event-contract.md) 的"中断"一节；`protocol/testdata/abort.jsonl`。线上格式和 `{id, at, event}` 外层已经由 `protocol` 定好，不用再写。
- **做**：取消 ctx 时，三个位置都要正确收尾：模型输出到一半（provider 返回 `stopReason: aborted`，照常发 `message_end` / `turn_end`）、等待审批时、工具执行中（bash 的 ctx 被取消会杀掉进程树）。每个工具调用都要有 toolResult，最后发 `agent_end`。
- **完成标准**：三种中断位置各一个测试，`protocol.Check` 全部通过；中断后再 `Run` 一次，`faux` 收到的上下文里没有缺结果的 tool_use（`ai.TransformMessages` 会处理被中断的 assistant 消息，这里验证它确实生效了，否则真实 API 会返回 400）。
- **思考题**：浏览器拿到 `message_start` 和一串 delta 后，怎么拼出完整的消息？`message_end` 为什么还要发完整消息？

### [ ] T3.2 会话运行时：agent 和 HTTP 解耦（`server/` 或单独的包）

> **Claude 提供（批次 2）**。下面保留原来的任务描述，作为读代码时的导读。

- **做**：一个 `Session`，包含：agent、消息历史、事件日志（内存切片）、订阅者列表，以及"是否在运行"的状态。`Prompt(text)` 在**新的 goroutine** 里跑 agent，用会话自己的 context，而不是 HTTP 请求的 context，所以请求结束了 agent 照样跑。事件写进日志后，再扇出给所有订阅者。
- **完成标准**（全部 `-race`）：①两个订阅者收到完全相同的事件序列；②订阅者中途退订，agent 照样跑完；③一个订阅者完全不读，agent 和其他订阅者都不会被卡住（给订阅者 channel 加缓冲，满了就断开这个订阅者）；④运行中再次 `Prompt` 返回错误；⑤`Abort` 让运行以 aborted 结束；⑥中断一次带工具调用的运行后再发一条消息，发给模型的请求里没有缺结果的 tool_use（阶段 1 的 `ai.TransformMessages` 已经处理，这里验证它确实生效了，否则真实 API 会返回 400）。
- **思考题**：慢订阅者满了的时候，丢事件和断开连接，哪个对 UI 更安全？（提示：丢了一个 delta，浏览器拼出来的消息就错了；断开后 `EventSource` 会自动重连。）

### [ ] T3.3 HTTP API（`server/`）

> **Claude 提供（批次 2）**。下面保留原来的任务描述，作为读代码时的导读。

- **做**：用 `net/http` 的 ServeMux 实现：
  - `POST /api/sessions`：新建会话，返回 id；
  - `GET /api/sessions/{id}`：会话状态（是否在运行、消息数）；
  - `POST /api/sessions/{id}/prompt`：请求体 `{"message": "..."}`。先做检查（消息非空、没在运行），通过后立即返回 202 和 `{"disposition": "started"}`，不等运行结束。对应 pi 的 RPC：先过"预检"再应答，`disposition` 也是 pi 的字段。运行中返回 409，对应 pi 的 "Agent is already processing. Specify streamingBehavior..."（阶段 6 再支持 `streamingBehavior: steer | followUp`）；
  - `POST /api/sessions/{id}/abort`：**等这次运行真正结束后再返回**（pi 的 abort 也是等中断完成），这样前端收到 200 时可以确定 agent 已经停了。

  错误统一返回 `{"error": "..."}`。
- **完成标准**：`httptest` 测试覆盖：正常流程、会话不存在（404）、运行中再 prompt（409）、请求体不是 JSON（400）、方法不对（405，ServeMux 自动处理）。
- **思考题**：为什么 prompt 不等 agent 跑完才返回？如果等，浏览器那边会遇到什么问题？

### [ ] T3.4 SSE 端点

> **Claude 提供（批次 2）**。下面保留原来的任务描述，作为读代码时的导读。

- **做**：`GET /api/sessions/{id}/events`：设置 `Content-Type: text/event-stream` 和 `Cache-Control: no-cache`；每个事件写成 `id: N`、`data: {...}` 再加一个空行，然后 `Flush`；每 15 秒发一行 `: ping` 注释作为心跳；`r.Context().Done()` 时退订并返回。`Last-Event-ID` 先不处理（阶段 4）。
- **完成标准**：一个测试，用 `httptest.NewServer` 起服务，用**阶段 1 的 `ai/sse.Parse`** 读事件流，验证收到的事件和 T3.1 的 golden 一致；客户端断开后，订阅者数量回到 0。
- **坑**：`http.Server` 的 `WriteTimeout` 会把长连接的 SSE 切断，所以要么不设，要么用 `http.NewResponseController(w).SetWriteDeadline` 按连接放开；gzip 之类的中间件会缓冲输出，SSE 就不实时了；HTTP/1.1 下浏览器对同一个源最多同时 6 个连接，每个打开的标签页都占一个 SSE 连接。

### [ ] T3.5 安全：127.0.0.1 + 启动 token + Origin/Host 校验

> **Claude 提供（批次 2）**。下面保留原来的任务描述，作为读代码时的导读。

- **读**：[awesome-learning/webui-design.md](../awesome-learning/webui-design.md) 的"本地 Web 服务 + bash 工具 = 必须做安全防护"。
- **做**：
  - 只监听 `127.0.0.1`；
  - 启动时用 `crypto/rand` 生成 token，打印 `http://127.0.0.1:PORT/?token=...`；
  - 所有 `/api/` 请求都要验证 token；
  - `Host` 必须是 `127.0.0.1:PORT` 或 `localhost:PORT`（防 DNS rebinding）；
  - 有 `Origin` 头时，必须和 Host 同源（防别的网页跨站 POST）。

  写成一个包住 mux 的中间件。
- **完成标准**：测试覆盖：没带 token 返回 401；token 错误返回 401；`Host: evil.example` 返回 403；`Origin: https://evil.example` 返回 403；全部正确返回 200。
- **思考题**：`EventSource` 不能自定义请求头，token 怎么带上？比较两种办法：①URL 查询参数（会出现在日志和浏览器历史里）；②第一次访问 `/?token=` 时由服务端设置一个 `HttpOnly; SameSite=Strict` 的 cookie。选一种，并写下理由。

### [ ] T3.6 Web 审批

> **服务端部分 Claude 提供（批次 2）**：`Approve` 的 Web 实现（发事件、等 POST）和弹窗。agent 一侧在 T2.9 已经做完，这里不用改 agent。

- **读**：[docs/webui-prototype.md](webui-prototype.md) 的事件契约里 `tool_approval_request` / `tool_approval_resolved`；`web/prototype/mock-agent.js` 的 `approve`。
- **做**：T2.9 钩子的 Web 实现：发出 `tool_approval_request { toolCallId, toolName, args }` 事件，然后阻塞，等 `POST /api/sessions/{id}/approve { toolCallId, decision }`。`decision` 取 `once`、`always`（这个会话里这个工具以后都不再问）、`deny`；等待期间中断，则以 `aborted` 结束。无论哪种结果，都发出 `tool_approval_resolved`。
- **完成标准**（`-race`）：允许、拒绝、always 之后同一工具不再询问、等待时 abort、approve 的 toolCallId 不存在（404）或已经处理过（409）。
- **思考题**：浏览器在等审批时刷新了页面，弹窗还能恢复吗？（阶段 3 不能，因为请求事件丢了；阶段 4 有了事件补发就能。这也是"运行时状态要能从事件重建"的一个例子。）

### [ ] T3.7 前端接上真实后端（`web/`）

> **Claude 提供（批次 2）**，改用 React + TypeScript + Vite（2026-11-13 决定），reducer 测试回放 `protocol/testdata`。下面保留原来的任务描述，作为读代码时的导读。

- **做**：
  - 把 `web/prototype/` 复制成正式的静态目录，用 `go:embed` 打包，由服务器在 `/` 提供；
  - 写一个 `remote-agent.js`，接口和 `MockAgent` 一样：`prompt` 和 `abort` 发 POST，构造函数里用 `EventSource` 订阅事件并调用同一个 `handle`；
  - 后端还不支持的功能（插话、追加、切换模型、工作区……）先隐藏或禁用；审批弹窗接上 T3.6。`mock-agent.js` 保留，用 `?mock` 参数切回假后端，方便单独调界面。
- **完成标准**：浏览器里能对话；工具卡片会随 `tool_execution_*` 展开和收起；bash 执行前弹出审批，确认后继续；按 Esc 能中断。
- **思考题**：原型里"界面 = reduce(事件)"的结构，换成真实后端时改了几行？如果改得很多，说明原型哪里偷偷读了 `MockAgent` 的内部状态。

### [ ] T3.8 `gopi` 启动 Web 服务

> **Claude 提供（批次 2）**。下面保留原来的任务描述，作为读代码时的导读。

- **做**：不带 `-p` 时启动服务，地址默认 `127.0.0.1:5180`，可以用参数修改；启动后打印带 token 的 URL；Ctrl+C 时 `http.Server.Shutdown`，同时取消所有正在运行的 agent。
- **完成标准**：
  - 在真实浏览器里完成一次带工具调用的对话；
  - 刷新页面后 agent 不受影响（这时会丢失之前的事件，阶段 4 解决）；
  - 一个测试证明 agent 包不依赖 HTTP：`go list -deps ./agent` 的输出里没有 `net/http`。

### [ ] T3.9 阶段 3 笔记

- **做**：写 `docs/notes/03-web.md`，在路线图上打勾。重点记录：扇出和慢订阅者的处理、token 方案的选择、SSE 的坑。
- **完成标准**：路线图阶段 3 打勾。

---

## 阶段 4 及以后

做完阶段 3 再展开。阶段 4 除了会话持久化和断线重连，还要给 provider 加上重试（429 / 529 / 网络错误按退避重试，pi 的 `retryProviderRequest`）。阶段 4 的核心问题已经能看到：浏览器重连时，怎么同时拿到"当前正在流式输出的消息的完整状态"和"之后的增量"（见 [open-questions.md](../awesome-learning/open-questions.md) 的"Web 层"）。
