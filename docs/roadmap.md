# goPi 路线图

每个阶段的流程都一样：先读 `study/` 里对应的材料，再动手实现，最后把心得写进 `docs/notes/`。拆成具体小任务的版本见 [learning-tasks.md](learning-tasks.md)。

- [x] **阶段 1：ai 类型 + Anthropic provider**（`ai/`、`ai/providers/anthropic`）
  读：`study/00-overview`、`study/01-ai-types`、`study/02-anthropic-provider`。
  做完的标准：写一个小的 CLI 程序，能流式打印模型回复，也能解析出工具调用。
  完成情况（2026-11-13）：`go run ./cmd/gopi -p "..."`，笔记见 [notes/01-anthropic-provider.md](notes/01-anthropic-provider.md)。
- [ ] **阶段 2：agent 循环 + read/write/edit/bash**（`agent/`、`tools/`）
  读：`study/03-agent-loop`、`study/04-tools`。
  做完的标准：在 CLI 的打印模式下，agent 能连续调用多次工具，完成一个小改动；用假 provider 写的单元测试能通过。
- [ ] **阶段 3：HTTP + SSE + 最简单的聊天页面**（`server/`、`web/`）
  读：`study/05-event-protocol`。
  做完的标准：浏览器里能对话，并且能看到工具执行的事件；agent 核心不引用任何 HTTP 代码。
- [ ] **阶段 4：JSONL 会话 + 断线重连**（`session/`）
  读：`study/06-session`。
  做完的标准：刷新浏览器后，用 Last-Event-ID 能把漏掉的事件补回来；重启服务后能恢复会话。
- [ ] **阶段 5：Inspector 面板**（`web/`）
  做完的标准：能看到每一轮实际发出的请求、原始 SSE 数据，以及 token 和缓存用量。
- [ ] **阶段 6：中断、插话、工具审批**（`agent/`、`server/`）
  读：重读 `study/03-agent-loop` 里的 steering 部分和 `beforeToolCall`。
  做完的标准：中断后再发下一条消息不会报 400；审批弹窗会让 agent 暂停，用户确认后继续。
- [ ] **阶段 7：OpenAI Responses + 重构 ai 抽象**（`ai/providers/openai`）
  goPi 只支持两种线上协议：Anthropic Messages（阶段 1）和 OpenAI Responses。Chat Completions 暂不实现（没有块边界，各家兼容差异太多），以后需要再加。不做厂商目录，任何兼容端点都通过配置 baseUrl + key + 协议类型接入，但它必须支持这两种协议之一。
  读：`study/07-openai-provider` 的 `openai-responses.ts`、`openai-responses-shared.ts` 和 `transform-messages.ts`（`openai-completions.ts` 选读）。
  做完的标准：同一个会话中途在两种协议的模型之间来回切换后，还能继续正常对话。
- [ ] **阶段 8：上下文管理**（system prompt、AGENTS.md、压缩、分支）
  读：`study/08-context-management`。
  做完的标准：上下文快满时会自动压缩，压缩后对话能继续进行。
