# goPi 源码带读（Go 版）

2026-11-14 用户说"JS 的代码我实在看不太懂，我想直接学习 Go 版本的"。从这天起，goPi 的全部代码由 Claude 按 pi 的结构和行为移植成 Go，用户读 Go 代码学习。约定：

- 每个 Go 文件开头写明它对应 pi 的哪个文件，并列出函数对照；每个函数的注释先说对应 pi 的哪个函数，再讲做了什么、为什么这么写。
- 讲解只引用 Go 代码。和 pi 的对应只写 pi 的文件名和函数名，不贴 TS。
- 先把阶段 2、3 做完，命令行和浏览器都能用之后再开始讲（2026-11-14 已做完，可以开始第 1 课；同一天做完了全部 8 个阶段，课程里加了第 13、14、19 课，第 7、8 课加上了插话和追加，第 18 课加上了 Inspector）。每课一个文件，放在 [gopi-tour/](gopi-tour/)。
- 想边读边跑：`go run ./cmd/gopi -web -demo` 不需要 API key，用假模型走一遍完整流程；`go test ./agent -run TestAbort -v` 之类可以单独跑某个场景。

每课的结构是：读什么 → 图 → 关键代码逐段讲解 → 先跳过什么 → 检验问题。图放在 [images/](images/)，文件名是 `gopi-lessonN-<topic>.svg`。

| 课 | 内容 | 状态 |
|---|---|---|
| 1 | [全景：一条消息从 CLI / 浏览器到模型再回来，包的依赖关系](gopi-tour/lesson1-overview.md) | 已写（2026-11-18） |
| 2 | `ai` 的类型：密封接口、按 `type` / `role` 分派的 JSON | 待写 |
| 3 | `EventStream` 和 SSE 解析 | 待写 |
| 4 | Anthropic provider：请求体和流式翻译 | 待写 |
| 5 | `agent` 的类型和事件 | 待写 |
| 6 | `runLoop` 和 `streamAssistantResponse` | 待写 |
| 7 | 工具执行链：prepare / execute / finalize，审批、中断、并行 | 待写 |
| 8 | `Agent`：状态、一次只跑一个、实现 `protocol.Runner`；插话和追加的两个队列、`Continue` 的队列分支，`AgentSession` 的 `queue_update`（`coding/agent_session_queue.go`） | 待写 |
| 9 | truncate、read、write、按文件排队 | 待写 |
| 10 | edit：精确匹配、宽松匹配、CRLF 和 BOM | 待写 |
| 11 | bash 和执行环境（`tools/env`、`tools/shell`） | 待写 |
| 12 | system prompt 和组装（`coding/`） | 待写 |
| 13 | 会话文件和 `AgentSession`：只追加的树、恢复上下文、自动重试（`session/`、`coding/agent_session.go`、`ai/retry.go`） | 待写 |
| 14 | 上下文管理：AGENTS.md、压缩（估算、切点、摘要、什么时候触发、超长后重跑）、分支（`coding/resource_loader.go`、`coding/compaction/`、`coding/agent_session_context.go`、`ai/overflow.go`） | 待写 |
| 15 | CLI：打印模式、终端审批、JSON 模式、`-c`；设置（`config`、每次运行前读设置的 `settingsRunner`） | 待写 |
| 16 | 会话运行时：事件日志、扇出、审批转发、从磁盘打开会话（`SessionStore`、`session_loaded`）、压缩和分支两种操作 | 待写 |
| 17 | HTTP、SSE（带 epoch 的事件 id）、本地服务的安全 | 待写 |
| 18 | 前端：界面 = reduce(事件)（只讲思路）；Inspector 怎么从同一条事件流里取出请求、原始响应和用量 | 待写 |
| 19 | OpenAI Responses provider：item 化的历史、两个 id、推理 item 原样回放；会话中途换协议靠 `TransformMessages`（`ai/providers/openai`） | 待写 |

TS 版的带读（[pi-source-tour.md](pi-source-tour.md)，第 1–6 课）保留，已暂停。
