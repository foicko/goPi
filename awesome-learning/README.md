# awesome-learning

这里收集对话里出现的、值得学习的内容：概念讲解、提问和解答、设计决策和理由、踩过的坑、与 pi 的对比，以及还没解决的问题。

和其他目录的分工：
- `docs/notes/` 是你自己写的阶段笔记；
- `docs/` 下其他文件是项目文档；
- `study/README.md` 是 pi 源码的阅读指南。

这里只链接它们，不重复它们的内容。

## 索引

| 文件 | 主题 |
|---|---|
| [agent-architecture.md](agent-architecture.md) | Agent 的整体架构：核心和适配器分离、一轮的定义、插话/追加/中断、事件契约 |
| [pi-message-model.md](pi-message-model.md) | pi 的消息模型：三层消息类型、内容块、stopReason、Usage |
| [pi-codebase-map.md](pi-codebase-map.md) | pi-mono 的包结构，以及 goPi 要移植哪些、不移植哪些 |
| [llm-provider-pitfalls.md](llm-provider-pitfalls.md) | 对接各家 LLM API 时容易出错的地方，以及思考强度 |
| [context-management.md](context-management.md) | 上下文统计的算法、压缩阈值、上下文由哪些部分组成 |
| [go-design.md](go-design.md) | pi 的概念在 Go 里怎么写：联合类型、事件流、goroutine 泄漏、Runner 接口、Myers diff、代码注释索引 |
| [windows-go-pitfalls.md](windows-go-pitfalls.md) | 在 Windows 上用 Go 写编码工具会遇到的坑 |
| [webui-design.md](webui-design.md) | Web UI 的设计原则：事件驱动、SSE + POST、本地服务的安全问题、工作区、设置页面和多个模型服务商 |
| [sessions-and-retry.md](sessions-and-retry.md) | 会话文件（只追加的 JSONL 树）、重启后恢复、自动重试的判断和事件顺序，以及和 pi 的差别 |
| [gopi-tour.md](gopi-tour.md) | goPi 源码带读（Go 版）的目录：2026-11-14 起全部代码由 Claude 按 pi 移植，用户读 Go 代码学习；每课一个文件，在 [gopi-tour/](gopi-tour/) |
| [pi-source-tour.md](pi-source-tour.md) | pi 源码带读（TS 版，已暂停）的目录：一课一课读 `study/` 里的代码，配图；每课一个文件，在 [pi-source-tour/](pi-source-tour/) |
| [open-questions.md](open-questions.md) | 还没解决的问题 |

## 条目格式

```markdown
## 标题（一句话说清这条知识）

> 2026-11-13 · 来源：用户问"……"（或：阅读 study/xx 时 / 实现阶段 N 时）

正文：先给结论，再讲原因；能用对比表或代码片段的就用。

相关：`study/03-agent-loop/agent-loop.ts` 的 `runLoop`、[docs/roadmap.md](../docs/roadmap.md)
```

规则：
- 按主题追加到已有文件；放不进任何已有主题时才新建文件，并更新上面的索引。
- 内容要提炼，不要整段粘贴对话。
- 未解决的问题写进 `open-questions.md`；解决后，把答案移到对应的主题文件里，并在原问题旁标注"已解决"和指向答案的链接。
