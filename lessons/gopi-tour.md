# goPi 源码带读（Go 版）

goPi 的全部 Go 代码按 pi 的结构和行为移植，本系列通过逐课阅读真实 Go 源码来学习 **Agent Harness 核心架构**。

> **带读范围约定**：只讲 **Agent Harness 核心**（Agent Loop、Tool Use、Context Engineering、Skills / 提示词模板、Session 会话树与重试、LLM 协议层、`protocol` 核心契约与审批门控），**不讲 Web UI 设计（`web/`）、HTTP/SSE 传输层（`server/`）及 CLI/设置接线（`cmd/gopi`、`config/`）等与 Harness 核心无关的代码**。

- 每个 Go 文件开头写明它对应 pi 的哪个文件，并列出函数对照；每个函数的注释先说对应 pi 的哪个函数，再讲做了什么、为什么这么写。
- 讲解只引用 Go 代码。和 pi 的对应只写 pi 的文件名和函数名，不贴 TS。
- 每课一个文件，放在 [gopi-tour/](gopi-tour/)。
- 想边读边跑：`go test ./agent -run TestAbort -v`、`go test ./coding/... -v`、`go test ./tools/... -v` 可以直接离线跑通对应的核心场景。

每课的结构固定按这个顺序展开：**整体结构与调用链（配图）→ 为什么这样设计 → 逐一介绍源码（阅读清单 + 逐段精读）→ 先跳过什么 → 自己跑一跑 & 检验问题**。图放在 [images/](images/)，文件名是 `gopi-lessonN-<topic>.svg`。

| 课 | 内容 | 状态 |
|---|---|---|
| 1 | [全景：Harness 核心结构、一条消息的调用链与分层设计动机](gopi-tour/lesson1-overview.md) | 已写（2026-11-24 重写） |
| 2 | `ai` 的类型：密封接口、按 `type` / `role` 分派的 JSON（`ai/content.go`、`ai/message.go`、`ai/model.go`） | 待写 |
| 3 | `EventStream`、SSE 解析与严格工具参数解析（`ai/stream.go`、`ai/sse/sse.go`、`ai/arguments.go`） | 待写 |
| 4 | Anthropic provider：请求体、Prompt Caching 断点与流式翻译（`ai/providers/anthropic/`） | 待写 |
| 5 | `agent` 的类型、事件与 `protocol` 核心契约 / `ApprovalGate`（`agent/types.go`、`agent/events.go`、`protocol/`） | 待写 |
| 6 | `runLoop` 和 `streamAssistantResponse`：两层循环、三个退出条件、`length` 截断保护（`agent/loop.go`） | 待写 |
| 7 | 工具执行链：`prepare` / `execute` / `finalize`，参数校验、审批钩子、中断补全与并行（`agent/tool_execution.go`） | 待写 |
| 8 | `Agent` 状态机与排队：`Steer` / `FollowUp` 队列、`Continue` 分支与 `AgentSession` 队列同步（`agent/agent.go`、`coding/agent_session_queue.go`） | 待写 |
| 9 | 核心文件工具与安全边界：`truncate`、`read`（含图片缩放 `ProcessImage`）、`write`、按文件互斥排队（`tools/`） | 待写 |
| 10 | `edit` 与只读搜索工具：精确/宽松匹配、CRLF/BOM、Myers Diff 与 `grep` / `find` / `ls`（`tools/`、`tools/diff/`） | 待写 |
| 11 | `bash` 和执行环境抽象：`tools/env`（Local / Memory）与 `tools/shell`（进程树清理、超时、GBK） | 待写 |
| 12 | System Prompt 组装、Skills、提示词模板与输入展开（`coding/system_prompt.go`、`skills.go`、`prompt_templates.go`、`frontmatter.go`、`agent_session_input.go`） | 待写 |
| 13 | 会话树与长任务韧性：只追加 JSONL v3 树、恢复上下文与 429/529 自动重试（`session/`、`coding/agent_session.go`、`ai/retry.go`） | 待写 |
| 14 | 上下文管理与跨协议迁移：`AGENTS.md`、压缩（估算、切点、摘要、溢出重跑）、分支与 `TransformMessages`（`coding/resource_loader.go`、`coding/compaction/`、`coding/agent_session_context.go`、`ai/overflow.go`、`ai/transform.go`） | 待写 |
| 15 | OpenAI Responses provider：item 化历史、`call_id|item_id`、加密 reasoning 回放与会话中途切换协议（`ai/providers/openai/`、`ai/transform.go`） | 待写 |
