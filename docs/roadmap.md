# goPi 路线图

每个阶段的流程都一样：先读 `study/` 里对应的材料，再动手实现，最后把心得写进 `docs/notes/`。拆成具体小任务的版本见 [learning-tasks.md](learning-tasks.md)。

**排序原则**（2026-11-13 调整）：先让它能用，再让它安全，再让它好用，最后补学习和扩展用的功能。
- 工具审批提前到工具和 Web 页面出现的同一阶段：bash 一能跑，就得先问用户。
- 上下文管理（AGENTS.md、压缩）提前到会话持久化之后：会话一能存下来，就会越来越长。
- Inspector 和第二种协议不影响能不能用，放到最后。

**分工**（2026-11-14 改，见 [harness-plan.md](harness-plan.md) 开头）：全部代码由 Claude 写，按 pi 的结构和行为一一移植；用户读 Go 代码学习，讲解在 [awesome-learning/gopi-tour.md](../awesome-learning/gopi-tour.md)。8 个阶段已经全部完成（2026-11-14），接下来是带读。下面各阶段里"用户写 / Claude 提供"的说法是 2026-11-13 的分工，留作记录。

| 阶段 | 做完后能干什么 |
|---|---|
| 1 ✅ | 能和模型对话、看到工具调用，但不会动手 |
| 2 ✅ | **命令行可用**：`gopi -p "..."` 能自己读文件、改代码、跑命令，危险操作前会问你 |
| 3 ✅ | **浏览器可用且安全**：Web 里对话、看工具卡片、审批、中断；刷新不丢事件（内存日志补发），但重启会丢会话 |
| 4 ✅ | **日常可用**：会话能保存、恢复，刷新不丢内容，遇到 429 / 529 会自动重试 |
| 5 ✅ | **长任务可用**：读项目的 AGENTS.md，上下文快满时自动压缩 |
| 6 ✅ | **好用**：运行中插话纠偏、排队追加，工具并行执行 |
| 7 ✅ | 能看到每轮实际发出的请求和用量（学习、调试用） |
| 8 ✅ | 能接 OpenAI Responses 协议的模型，并在会话中途切换 |

---

- [x] **阶段 1：ai 类型 + Anthropic provider**（`ai/`、`ai/providers/anthropic`）
  读：`study/00-overview`、`study/01-ai-types`、`study/02-anthropic-provider`。
  做完的标准：写一个小的 CLI 程序，能流式打印模型回复，也能解析出工具调用。
  完成情况（2026-11-13）：`go run ./cmd/gopi -p "..."`，笔记见 [notes/01-anthropic-provider.md](notes/01-anthropic-provider.md)。
- [x] **阶段 2：agent 循环 + 工具 + 最简单的 system prompt + 命令行审批**（`agent/`、`tools/`）
  读：`study/03-agent-loop`、`study/04-tools`；`study/08-context-management/system-prompt.ts` 只看基础指令部分。
  做完的标准：在 CLI 的打印模式下，agent 能连续调用多次工具，完成一个小改动；执行 write / edit / bash 前在终端里确认；用假 provider 写的单元测试能通过。
  完成情况（2026-11-14，Claude 实现）：`agent/`、`tools/`、`coding/`、`cmd/gopi` 的打印模式（终端审批、`-json`）。用 DeepSeek 真实跑过"新建文件 → edit 修改 → go run"，`-json` 的输出通过 `protocol.CheckStream`。
  用户写：agent 循环和事件（实现 `protocol.Runner`，通过 `protocol.Check`）、四个工具、截断、system prompt。Claude 提供（批次 1 ✅）：`ai.Provider`、`faux`、`ai.ValidateToolCall`、`tools/env`、`tools/shell`、`tools/diff`、`protocol` 和 [event-contract.md](event-contract.md)；（批次 2）CLI 接线和终端确认。
- [x] **阶段 3：HTTP + SSE + 聊天页面 + Web 审批与中断**（`server/`、`web/`）
  读：`study/05-event-protocol`。
  做完的标准：浏览器里能对话，能看到工具执行的事件；审批弹窗会让 agent 暂停，用户确认后继续；中断后再发下一条消息不会报 400；agent 核心不引用任何 HTTP 代码。
  完成情况（2026-11-14，Claude 实现）：`server/`、`web/`（React）、`gopi -web`（`-demo` 不需要 key）。浏览器面板里验证了审批、等审批时中断后再发消息、刷新后按事件补发还原对话；`go list -deps ./agent` 不含 `net/http`。会话还只在内存里（阶段 4 存盘）。
  用户写：agent 一侧的中断。Claude 提供（批次 2）：会话运行时、HTTP API、SSE、安全中间件、Web 审批、React 前端。
- [x] **阶段 4：JSONL 会话 + 断线重连 + 重试**（`session/`、`ai/`）
  读：`study/06-session`。
  完成情况（2026-11-14，Claude 实现）：`session/`（pi 的 v3 格式，树 + 只追加，第一条消息出现时才建文件）、`ai/retry.go`（可重试错误的判断、指数退避）、`coding.AgentSession`（message_end 时写文件；临时性错误自动重试，发 `auto_retry_*`）、server 的 `SessionStore`（列出、按需打开保存过的会话，第一个事件是 `session_loaded`；SSE id 带启动 epoch）、CLI 的 `-c` / `-no-session` / `-session-dir`。浏览器面板里验证了演示模式的模拟 529 → 自动重试成功、重启服务后会话恢复并能接着对话（恢复的流通过 `eventcheck`）。
  做完的标准：刷新浏览器后，用 Last-Event-ID 能把漏掉的事件补回来；重启服务后能恢复会话；provider 遇到 429 / 529 / 网络错误时按退避重试，重试过程在界面上可见。
  用户写：从会话树的路径拼出上下文（属于 Context）。Claude 提供：JSONL 存储、事件补发、重试。
- [x] **阶段 5：上下文管理**（AGENTS.md、system prompt、压缩、分支）
  读：`study/08-context-management`。
  做完的标准：启动时加载工作区的 AGENTS.md；上下文快满时会自动压缩，压缩后对话能继续进行；能从历史中某条消息开一个分支。
  完成情况（2026-11-14，Claude 实现）：`coding/resource_loader.go`（全局目录 + 从根到 cwd 的 AGENTS.md / CLAUDE.md，`-no-context-files` 关掉）；`coding/compaction/`（pi 的 compaction.ts + utils.ts：估算 token、找切点、拆开的回合单独总结、文件清单、摘要提示词原文）；`session` 的 `compaction` 条目和 `ContextEntries`；`coding.AgentSession` 的运行前 / 运行后检查、上下文超长时压缩后重跑一次、手动 `Compact` 和 `Branch`；`ai/overflow.go`（pi 的 `isContextOverflow`）；`POST …/compact`、`POST …/branch`；设置页的"上下文窗口"；界面上的"压缩"按钮、摘要提示和用户消息上的"重新编辑"。浏览器面板里验证了手动压缩、超过阈值自动压缩（12153 → 8254 token）、分支、重启后恢复出摘要，两段流都通过 `eventcheck`。没有移植：回合之间的检查、`branch_summary`（分支时总结被放弃的那条路线）、分支树的浏览界面。
  模型元数据：goPi 没有模型目录，上下文窗口由设置页填写（默认 200000）。
- [x] **阶段 6：插话、追加、并行执行工具**（`agent/`、`server/`）
  读：重读 `study/03-agent-loop` 里的 steering / follow-up 部分和 `executeToolCallsParallel`。
  做完的标准：运行中发的消息能作为插话（当前轮结束后马上生效）或追加（全部做完后再处理）；同一轮的多个只读工具调用并行执行，结果按原顺序记录。
  完成情况（2026-11-14，Claude 实现）：并行执行在阶段 2 就做了（`agent/tool_execution.go`，默认并行）。这一阶段补上：`agent.Agent.Continue` 的队列分支和 `ClearAllQueues`（pi 的 `continue` / `clearAllQueues`）；`coding/agent_session_queue.go`（`Steer` / `FollowUp`、`queue_update`、运行快结束时才到的消息用 `Continue` 再送一次、中断时清空并带回 `discarded`）；`protocol.Queuer` 和契约规则 30；`POST …/steer`、`POST …/follow_up`（没在运行时等于 prompt；运行刚好在结束时等它结束再发）；输入框上方的排队提示、运行中 Enter 插话 / Alt+Enter 追加、"放回输入框"。浏览器面板里验证了等审批时插话和追加、两条都按顺序送进对话、中断后放回输入框，流通过 `eventcheck`。
- [x] **阶段 7：Inspector 面板**（`web/`）
  做完的标准：能看到每一轮实际发出的请求、原始 SSE 数据，以及 token 和缓存用量。（数据从阶段 1 起就由 `StreamOptions.OnRequest` / `OnRawEvent` 保留着；在这之前可以用 `gopi -raw` 看请求体。）
  完成情况（2026-11-14，Claude 实现）：agent 的 `response_raw` 事件（`EmitResponseRaw`，和 `request_sent` 一样默认关闭，Web 模式打开）；faux 把自己的事件当作原始流交出；`web/src/components/Inspector.tsx`（原型的四个页签：事件筛选和 delta 折叠、请求体、原始响应、用量和缓存命中率），顶栏按钮和 Alt+I。（同一天按 UI Hub 原型重做前端后，Inspector 成了右栏的第三页，顶栏按钮和 Alt+I 直接跳过去。）没有费用：goPi 没有价格表。浏览器面板里用演示模式验证了四个页签，流通过 `eventcheck`。
- [x] **阶段 8：OpenAI Responses + 重构 ai 抽象**（`ai/providers/openai`）
  goPi 只支持两种线上协议：Anthropic Messages（阶段 1）和 OpenAI Responses。Chat Completions 暂不实现（没有块边界，各家兼容差异太多），以后需要再加。不做厂商目录，任何兼容端点都通过配置 baseUrl + key + 协议类型接入，但它必须支持这两种协议之一。
  读：`study/07-openai-provider` 的 `openai-responses.ts`、`openai-responses-shared.ts` 和 `transform-messages.ts`（`openai-completions.ts` 选读）。
  做完的标准：同一个会话中途在两种协议的模型之间来回切换后，还能继续正常对话。
  完成情况（2026-11-14，Claude 实现）：`ai/providers/openai`（request.go ← `buildParams` / `convertResponsesMessages`，stream.go ← `processResponsesStream`，client.go）；两个 provider 共用的 `ai.ParseToolArguments`；设置里的接口协议（`api`，`-api` 参数，设置页面可选，换协议时接口地址跟着换）；`settingsProvider` 按 `Model.API` 从 `ai.Registry` 里选 provider，所以会话中途换协议从下一条消息起生效。验收：离线测试 `TestSwitchProtocolsMidConversation`（Anthropic → Responses → Anthropic，两个本地服务回放录好的响应，并像真的服务端那样检查工具调用配对、id 格式、不带别的协议的签名）；第二轮请求的 input 和录制时 DeepSeek 接受的完全一致。真实端点的 `TestLiveSwitchProtocols` 写好了，但这次机器上没有 key，**没有跑过**（命令见 CLAUDE.md）。没有移植：OpenAI 自家后端才用的 grammar 工具、tool_search、configuration_update、prompt cache key、service tier。

- [x] **补齐：pi 有、八个阶段之外的功能**（2026-11-15，Claude 实现；起因是用户问"还差 pi 什么"，清单见 `awesome-learning/pi-codebase-map.md`）
  - 只读工具 grep / find / ls（`tools/grep.go`、`find.go`、`ls.go`、`glob.go`）：pi 调用 ripgrep 和 fd，goPi 自己遍历 `env.Env`、手写 glob 和 .gitignore；默认不启用，`-tools read,bash,edit,write,grep,find,ls` 打开，不需要审批。
  - 图片：read 读到的和用户贴进对话的图片都经过 `tools.ProcessImage`（缩到 2000×2000、4.5MB 以内，pi 的 processImage）；模型设置里的 `input`（pi 的默认 `["text"]`）决定图片发不发给模型，不能看图时 `ai.TransformMessages` 换成占位文字（pi 的 downgradeUnsupportedImages）。Web 里可以粘贴、拖放、点按钮附带图片。
  - 技能和提示词模板（`coding/skills.go`、`prompt_templates.go`、`frontmatter.go`）：system prompt 的 `<skills>` 段，消息开头的 `/skill:名字` 和 `/模板名 参数` 在 `AgentSession` 里展开；Web 输入框打 / 弹出命令菜单。
  - 会话管理（`coding/agent_session_manage.go`、`session.CreateBranchedSession`、server 的新接口）：起名字、fork（从某条用户消息分出新会话）和 clone、清空排队、取消重试、会话统计、导出 HTML、自动压缩和自动重试的开关（设置页面）。
  - 小问题：`contextWindow` 的默认值统一成 pi 的 128000（环境变量组成的模型不再写死 200000；迁移旧设置时仍写明 200000，压缩时机不变）。
  - 仍然没做：`TestLiveSwitchProtocols` 要真实的 key，还没跑过；单价（费用）仍没有来源。

## 阶段和 study/ 目录的对应

`study/` 的目录按主题编号，2026-11-13 调整顺序后，和阶段编号不再一一对应：

| study 目录 | 用在哪个阶段 |
|---|---|
| `00-overview`、`01-ai-types`、`02-anthropic-provider` | 1 |
| `03-agent-loop`、`04-tools` | 2（并行、插话部分在 6） |
| `05-event-protocol` | 3 |
| `06-session` | 4 |
| `08-context-management` | 5（`system-prompt.ts` 的基础部分在 2） |
| `07-openai-provider` | 8（`transform-messages.ts` 阶段 1 已经移植成 `ai.TransformMessages`） |
