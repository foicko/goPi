# goPi 现状

goPi 是 pi 的 Go 移植，界面是 `desktop/` 的原生桌面端（GPUI），通过 `gopi -rpc` 驱动 agent。

> 2026-12-11：Web UI（`web/`、`server/`、`-web`）、交互教程（`tutorial/`）、源码带读（`lessons/`）、`study/`、`awesome-learning/`、`docs/notes/` 和 `cmd/eventcheck`、`-json` 已从主线移除，完整保留在标签 `archive/web-and-tutorials`（`git checkout archive/web-and-tutorials` 查看）。

## 已完成

| 部分 | 内容 |
|---|---|
| `ai/` | Anthropic Messages、OpenAI Responses（会话中途可切换协议）、`faux` 假模型、`TransformMessages`、重试与上下文溢出识别 |
| `agent/` | 主循环、串行 / 并行工具执行、插话与追加队列、中断后补齐工具结果、回合之间的 `PrepareNextTurn` |
| `tools/` | read / write / edit / bash（PowerShell 兜底），可选 grep / find / ls，截断，图片缩放 |
| `coding/` | system prompt、`AGENTS.md` / `CLAUDE.md`、skills、提示词模板、系统提示词预设、压缩（含前缀复用）、`AgentSession` |
| `session/` | pi v3 JSONL 会话树、分支、fork / clone、存档、列表索引、跨进程文件锁 |
| `rpc/` | pi 的 `--mode rpc` + goPi 的 approve / branch / reload_context / list_sessions / manage_session / set_approval_mode / set_session_approval / 设置命令，见 [rpc.md](rpc.md) |
| `desktop/` | 多工作区、流式对话、内嵌审批、模型 / 审批模式 / 上下文菜单、设置页与草稿恢复，见 [desktop.md](desktop.md) |

## goPi 自己加的（pi 没有）

- 系统提示词预设 `system-prompts/*.md`（`mode`: `preamble` / `replace` / `append`），设置里的 `systemPrompt` 选择。
- 审批模式 `approvalMode`：`turbo` 时 RPC 模式下全部工具自动放行；`auto_edit` 时工作区内的 write / edit 自动放行，命令和工作区外的写入仍询问（借鉴 LiveAgent）。
- 长命令让出到后台：bash 超过让出时间先返回已有输出和 `bgN`，`process` 工具 `wait` / `stop` / `list`（借鉴 LiveAgent 的 ProcessWait / ProcessStop，Windows 上没有 tmux 时尤其有用）。
- `ask_user` 工具：一个问题、最多 4 个选项、可自由回答或跳过，RPC 事件 `user_question` / 命令 `answer`（借鉴 LiveAgent 的 AskUserQuestion，去掉超时自动选择）。
- 会话标题生成：第一次运行结束后用当前模型生成短标题（`sessionTitles`，可关闭），事件 `session_renamed`。
- 会话存档（`session_info.archived`）、会话列表索引（`.gopi-index/`）。
- 压缩摘要请求复用上一次请求的前缀（`coding/compaction/prefix.go`），命中 prompt cache。
- 压缩后保留当前运行的用户请求和插话，以及预算内的较早用户原文。纯文本摘要借鉴 dsh 的工具输出裁剪，保留首尾。文件修改列表以成功的工具结果为准。
- 摘要以 `[msg:ID]` 标注决定、待办与错误的出处。模型可通过 `read_session_message` 按 ID 分页读取当前分支的原始文本和工具结果。
- OpenAI Responses 单次请求图片超过 16 MiB 时丢掉最早的图片；HTTP 413 给出可读错误。

## 故意不做

- pi 的 TUI、扩展系统、`chord` / `durable` / `telemetry` / `evals` / 远程 `env`。
- OpenAI Chat Completions（各厂商兼容差异大）、OpenAI 独占扩展字段。
- 内置模型目录与价格表（因此不算费用）、`branch_summary` 与会话树浏览器。

## 桌面端现状

一体化标题栏、设置页、活动折叠、草稿恢复、会话归档、Markdown 导出、后台异步进程启动与流式增量渲染均已实现。详见 [桌面端说明](desktop.md)。
