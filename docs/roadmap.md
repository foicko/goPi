# goPi 现状与取舍

goPi 移植了 pi 的模型层（`packages/ai`）、agent 循环（`packages/agent`）和 coding-agent 的工具、会话、压缩、system prompt 与 RPC 模式，界面换成了原生桌面端。各目录对应的 pi 源码见 `CLAUDE.md` 的对照表。

## goPi 加的（pi 没有）

**审批与交互**
- 审批模式 `approvalMode`：`default`、`auto_edit`（工作区内的 write / edit 不问，命令和工作区外的写入照样问）、`turbo`（全部放行）；桌面端可以按会话临时覆盖。
- `ask_user` 工具：一个问题、最多 4 个选项，可以自由回答或跳过（事件 `user_question`，命令 `answer`）。
- 长命令转后台：bash 超过 30 秒先返回已有输出和编号 `bgN`，`process` 工具负责 `wait` / `stop` / `list`。在没有 tmux 的 Windows 上尤其有用。
- 会话标题：第一次运行后用当前模型生成短标题（`sessionTitles`，可以关闭）。

以上四项的思路借鉴自 [LiveAgent](https://github.com/Stack-Cairn/LiveAgent)，没有复用代码。

**会话与上下文**
- 系统提示词预设 `system-prompts/*.md`（`mode`: `preamble` / `replace` / `append`）。
- 会话存档（`session_info.archived`）、会话列表索引（`.gopi-index/`）、跨进程文件锁。
- 压缩：
  - 摘要请求复用上一次请求的前缀，能命中 prompt cache。
  - 压缩后保留当前运行的用户请求、插话，以及预算内较早的用户原文。
  - 工具输出裁剪时保留首尾，借鉴 deepseek-harness。
  - 文件修改列表只统计成功的工具结果。
- 摘要用 `[msg:ID]` 标出处，模型可以用 `read_session_message` 回读原文。
- OpenAI Responses 单次请求的图片超过 16 MiB 时丢掉最早的图片；HTTP 413 保留请求字节数，开启自动压缩且有可压缩历史时尝试压缩后重试一次。

## 故意不做

- pi 的 TUI、扩展系统、`chord` / `durable` / `telemetry` / `evals` / 远程 `env`。
- OpenAI Chat Completions（各厂商兼容差异大）、OpenAI 独占的扩展字段。
- 内置模型目录与价格表（所以不计算费用）、`branch_summary` 与会话树浏览器。
- 记忆系统、子 agent、MCP、Todo 工具、沙箱：保持极简，靠 `AGENTS.md`、skills 和命令行工具代替。
