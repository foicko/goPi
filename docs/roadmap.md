# goPi 路线图

goPi 围绕"先能用、再安全、再好用、最后补学习调试与多协议扩展"的顺序完成全部 8 个阶段，并补齐了 pi 的外围常用功能；学习材料分为交互式原理教程（[tutorial/](../tutorial/README.md)）与持续更新的 Go 源码逐课带读（[lessons/gopi-tour.md](../lessons/gopi-tour.md)）。

| 阶段 | 状态 | 能力里程碑 |
|---|---|---|
| 1 | ✅ | 模型对话与流式工具调用解析（`ai/`、`ai/providers/anthropic`） |
| 2 | ✅ | **命令行可用**：`gopi -p "..."` 读写改文件、跑命令，危险操作前终端审批 |
| 3 | ✅ | **浏览器可用且安全**：Web UI 对话、工具卡片、审批、中断与断线补发 |
| 4 | ✅ | **日常可用**：JSONL v3 会话持久化、服务重启恢复、429 / 529 自动重试 |
| 5 | ✅ | **长任务可用**：`AGENTS.md` / `CLAUDE.md` 加载、自动与手动压缩、会话分支 |
| 6 | ✅ | **运行交互完善**：运行中插话纠偏（steer）、排队追加（follow-up）、工具并行执行 |
| 7 | ✅ | **学习与调试视图**：Inspector 面板（事件流、请求体、原始响应、Token 用量） |
| 8 | ✅ | **多协议支持**：OpenAI Responses 协议与会话中途切换协议 |
| 补齐 | ✅ | pi 外围常用能力（只读搜索工具、图片输入、skills/模板、会话管理） |

---

## 各阶段实现详情

- [x] **阶段 1：ai 类型 + Anthropic provider**（`ai/`、`ai/providers/anthropic`）
  - 阅读材料：`study/00-overview`、`study/01-ai-types`、`study/02-anthropic-provider`。
  - 实现：`ai` 统一消息与内容块类型、`EventStream`、通用 `ai/sse` 切分器、Anthropic Messages 请求构造与流式解析；记录笔记 [notes/01-anthropic-provider.md](notes/01-anthropic-provider.md)。
- [x] **阶段 2：agent 循环 + 工具 + 命令行审批**（`agent/`、`tools/`、`coding/`、`cmd/gopi`）
  - 阅读材料：`study/03-agent-loop`、`study/04-tools`、`study/08-context-management/system-prompt.ts`。
  - 实现：`runLoop`、工具执行链与 `Agent` 状态机（不依赖 `net/http`），`read` / `write` / `edit` / `bash`、输出截断、基础 system prompt、`faux` 假 provider、`protocol` 契约校验（[event-contract.md](event-contract.md)）及 CLI 打印模式（终端审批、`-json`）。
- [x] **阶段 3：HTTP + SSE + Web UI 与审批中断**（`server/`、`web/`）
  - 阅读材料：`study/05-event-protocol`。
  - 实现：事件日志与 SSE 扇出、HTTP 命令 API、本地安全防护（仅回环监听、启动 token 换 cookie、Origin/Host 校验）、React 前端（状态 = `reduce(events)`，内嵌审批与中断后历史补齐）。
- [x] **阶段 4：JSONL 会话 + 断线重连 + 自动重试**（`session/`、`ai/`、`coding/`）
  - 阅读材料：`study/06-session`。
  - 实现：pi v3 只追加会话树（首次写入消息时创建文件，带跨进程文件锁）、`ai/retry.go` 指数退避与 `retry-after` 解析、`AgentSession` 的 `auto_retry_*` 事件、`SessionStore` 按需恢复会话（`session_loaded`）与带启动 epoch 的 SSE 重连补发、CLI `-c` / `-no-session` / `-session-dir`。
- [x] **阶段 5：上下文管理**（`coding/`、`coding/compaction/`、`ai/overflow.go`）
  - 阅读材料：`study/08-context-management`。
  - 实现：`LoadProjectContextFiles`（全局目录与工作目录向上查找 `AGENTS.md` / `CLAUDE.md`，`-no-context-files` 关闭）、token 估算与切点查找、`Summarizer.Compact`、运行前/后自动阈值压缩与溢出重跑、手动 `Compact` 与按用户消息 `Branch`。
- [x] **阶段 6：插话、追加、并行执行工具**（`agent/`、`coding/`、`server/`）
  - 阅读材料：`study/03-agent-loop`（steering / follow-up 与 `executeToolCallsParallel`）。
  - 实现：默认并行执行工具、运行中 `Steer` / `FollowUp` 队列与 `queue_update` 事件、运行末尾补发窗口期到达的消息、中断或失败后清空队列并由前端"放回输入框"。
- [x] **阶段 7：Inspector 面板**（`agent/`、`web/`）
  - 实现：`EmitRequestSent` / `EmitResponseRaw` 可选事件（Web 模式开启）、右栏 Inspector（事件筛选与搜索、按调用聚合请求体 JSON 树与原始响应流、Token 与缓存命中用量图）。（后来右栏改成"文件 / 活动"，Inspector 组件暂时没有挂载，见下文。）
- [x] **阶段 8：OpenAI Responses + 协议切换**（`ai/providers/openai`、`config/`）
  - 阅读材料：`study/07-openai-provider`。
  - 实现：OpenAI Responses 请求与流式解析、共享工具参数宽松解析 `ai.ParseToolArguments`、多服务商设置页（`config/`，支持 `$ENV_VAR` 引用与接口模型发现）、会话内切换模型与协议（靠 `ai.TransformMessages` 清洗跨模型历史）。离线测试 `TestSwitchProtocolsMidConversation` 验证了 Anthropic → Responses → Anthropic 来回切换的工具调用配对与签名隔离；真实端点的 `TestLiveSwitchProtocols` 需手工配置 key 运行（见 [CLAUDE.md](../CLAUDE.md)）。
- [x] **补齐：pi 常用外围功能**
  - 只读搜索工具 `grep` / `find` / `ls`（`tools/grep.go`、`find.go`、`ls.go`、`glob.go`，通过 `-tools` 启用，免审批）。
  - 图片输入与缩放：`tools.ProcessImage`（限制在 2000×2000 与 4.5MB 以内）、模型 `input` 能力标记（默认 `["text"]`，不支持图片时由 `ai.TransformMessages` 替换为占位文本）、Web 端粘贴/拖放/按钮附图。
  - Skills 与提示词模板（`coding/skills.go`、`prompt_templates.go`、`frontmatter.go`）：system prompt 的 `<skills>` 段、消息开头 `/skill:name` 与 `/template args` 展开、Web 输入框 `/` 菜单，以及 `-system-prompt` / `-append-system-prompt` 与 `SYSTEM.md` / `APPEND_SYSTEM.md` 支持。
  - 会话管理与统计：`SetSessionName`、`Fork` / `Clone`、`ClearQueue`、`AbortRetry`、`SessionStats`、无脚本 HTML 导出、`compaction.enabled` / `retry.enabled` 开关；`contextWindow` 默认值统一为 pi 的 128000（旧版配置迁移仍保留原 200000 语义）。
  - 回合之间的压缩检查（pi 的 `prepareNextTurn`）：`agent.Config.PrepareNextTurn` / `protocol.RunIO.PrepareNextTurn` 钩子，`AgentSession.compactBeforeNextTurn` 在工具结果写入后、下一个 `turn_start` 前按阈值压缩并替换 agent 的上下文（契约规则 28 已相应放宽）。

## goPi 自己加的（pi 没有）

这些是为了 Web 端日常使用加的，不是移植；代码注释里都标了"goPi 扩展"。

- **系统提示词预设**：`system-prompts/*.md`（项目根、`.gopi/system-prompts`、`<UserConfigDir>/gopi/system-prompts`），frontmatter 的 `mode` 是 `preamble`（默认，只换开场白，保留工具和规则）/ `replace` / `append`；设置页选择后存为 `systemPrompt`，下一条消息生效（`coding/system_prompt_files.go`、`GET /api/system-prompts`）。仓库自带 `default`、`architect`、`code-review`、`concise-cn` 四个。
- **审批模式**：`approvalMode` 为 `turbo` 时 Web 模式下所有工具自动放行；输入框上有切换按钮。打印模式不受影响（仍用 `-yes`）。
- **会话存档与删除**：存档状态以 `session_info` 条目追加写入（`archived`），侧栏单独分组；删除在文件锁下删除 `.jsonl`（`DELETE /api/sessions/{id}`，运行中返回 409）。
- **大会话性能**：会话列表索引（`<会话目录>/.gopi-index/`，按大小和修改时间失效）、服务端最多缓存 64 个打开的会话（LRU 卸载空闲的）、每个会话一个 `sessionGate` 串行化加载/修改/删除；SSE 的 `?view=window` 只发历史尾页，更早的按 50 条一页通过 `GET …/history` 拉取，图片按需加载。
- **压缩复用请求前缀**：摘要请求在条件满足时直接复用上一次普通请求的消息前缀（`coding/compaction/prefix.go`），让服务端的 prompt cache 命中。
- 压缩后保留当前运行的用户请求和插话，以及预算内的较早用户原文。纯文本摘要借鉴 dsh 的工具输出裁剪，保留首尾。文件修改列表以成功的工具结果为准。
- 摘要以 `[msg:ID]` 标注决定、待办与错误的出处。模型可通过 `read_session_message` 按 ID 分页读取当前分支的原始文本和工具结果。
- **OpenAI Responses 图片预算**：单次请求图片总量超过 16 MiB 时，按 4 MiB 一批丢掉最早的图片（只影响请求，不影响会话文件）；HTTP 413 给出可读的错误。
- **右栏文件树**：右栏改为"文件 / 活动"两页，文件页浏览工作目录（`GET /api/files`），点击文件把 `@路径` 插入输入框。Inspector 组件（`web/src/components/Inspector.tsx`）目前**没有挂载**到界面上，代码保留。

## 【RPC 模式】`gopi -rpc`（2026-12-10）

> 开发分支 `rpc-mode`，回退点是标签 `pre-rpc-mode`。

- 移植 pi 的 `modes/rpc/`（`jsonl.ts`、`rpc-types.ts`、`rpc-mode.ts`）到新包 [`rpc/`](../rpc/)，CLI 接线在 `cmd/gopi/rpc.go`。协议、命令表和与 pi 的差别见 [rpc.md](rpc.md)。
- 实现了 pi 的 25 个命令（prompt / steer / follow_up / abort / clear_queue / new_session / get_state / 模型和思考强度 / compact / 自动压缩与重试开关 / 会话统计 / switch_session / fork / clone / get_fork_messages / get_last_assistant_text / set_session_name / get_messages / get_commands），加上 goPi 的 `approve`、`branch`、`reload_context`、`list_sessions`；没有实现 `cycle_model`、`set_*_mode`、`bash`、`export_html`、`get_entries`、`get_tree` 和扩展 UI。
- 验收：`rpc/mode_test.go`（分帧、流式运行、运行中 prompt、审批往返、等审批时中断、空闲插话、压缩失败、fork、关闭 stdin 时中断，事件流都过 `protocol.CheckStream`，`-race` 通过）；用真实二进制 `gopi -rpc -demo` 跑过提示、审批挂起、关闭 stdin、`list_sessions`、`switch_session` 恢复已保存的会话，事件流过 `cmd/eventcheck`。

## 故意未移植的范围

- pi 的 TUI、扩展系统、`chord` / `durable` / `telemetry` / `evals` / 远程 `env`。
- OpenAI Chat Completions 协议（不同厂商兼容差异大，仅保留 study 材料与 testdata 备查）、OpenAI 独占扩展字段（`grammar`、`tool_search`、`configuration_update`、`prompt_cache_key`、`service_tier`）。
- pi 内置模型目录与价格表（因此不计算费用）、`branch_summary` 与会话树可视化浏览器。

## 下一步：桌面端

目标：把现有的 Web UI 做成桌面应用。

> 2026-12-11：第一版已经写出来（分支 `desktop-gpui`，代码在 [`desktop/`](../desktop/)）：GPUI 界面 + 每个工作区一个 `gopi -rpc` 子进程，完成了原型的 M0–M3（设置页除外）。现状、实测数据和缺口见 [desktop-prototype.md 第 0 节](desktop-prototype.md#0-现状2026-12-11)。下面是动手前整理的起点和问题，留作记录。

### 现在已经具备的

- **前后端已经解耦**：`server/` 只认识 `protocol.Runner`，前端只通过 HTTP + SSE 和它交流；`agent/` 不依赖 `net/http`（`agent/deps_test.go` 保证）。桌面壳不需要改 Harness 核心。
- **单个二进制**：前端由 `go:embed` 打进 `gopi.exe`，`server.Handler` 就是完整的应用。
- **本地安全模型可直接沿用**：只监听回环地址、启动 token 换 HttpOnly cookie、校验 `Origin` / `Host`。
- **Windows 子进程不弹黑窗**：`tools/shell/proc_windows.go` 已经用 `CREATE_NO_WINDOW` + Job Object，GUI 进程里跑 bash 工具不会闪控制台。
- **数据都在用户目录**：设置在 `<UserConfigDir>/gopi/settings.json`，会话在 `<UserConfigDir>/gopi/sessions/`，跨进程追加有文件锁，CLI 和桌面端可以共用。

> 2026-12-10 更新：用户把"秒启动、低内存"列为第一要求，倾向原生界面（例如 Rust 的 GPUI）+ Go 后端子进程。为此先做了 [RPC 模式](rpc.md)：桌面界面通过 stdin / stdout 驱动 `gopi -rpc`，不需要端口和 token。下面的 WebView 路线仍然是备选。原型设计见 [desktop-prototype.md](desktop-prototype.md)（GPUI + `gopi -rpc`，M0–M4 里程碑）。

### 最小可行路线（WebView 备选）

Go 写的壳进程：在 `127.0.0.1:0`（随机端口）启动现有的 `server`，再开一个原生 WebView 窗口，直接导航到 `/api/auth?token=…`，token 不打印到终端。候选：

| 方案 | 做法 | 优点 | 代价 |
|---|---|---|---|
| Wails（v2 / v3） | Go + 系统 WebView（Windows 上是 WebView2） | 全 Go，有托盘、菜单、文件夹选择、打包工具 | 引入框架；它自带的资源服务器对 SSE 流式响应的支持需要验证，稳妥起见仍走本地回环端口 |
| go-webview2 / webview 绑定 | 只拿一个 WebView 窗口，其余自己写 | 依赖最少，最符合"手写、少依赖"的学习目标 | 托盘、通知、对话框都要自己接 Win32 |
| Tauri / Electron + gopi 作为 sidecar | 壳启动 `gopi -web -addr 127.0.0.1:0`，读出地址和 token | 生态成熟 | 多一套 Rust 或 Node 工具链，安装包更大 |

### 需要先改的地方（不论选哪种壳）

1. **工作目录**：现在一个 `gopi -web` 进程只服务一个 cwd（`fileStore`、`ListFiles`、`LoadResources`、系统提示词预设都按 cwd 建）。从开始菜单启动的桌面程序没有有意义的 cwd，需要"打开文件夹 / 最近的工作区"，以及决定是一个进程一个工作区，还是服务端按会话持有 cwd（多工作区）。这是改动最大的一项。
2. **启动与退出**：随机端口、token 直接交给窗口；关闭窗口时中断正在运行的任务、等会话文件写完再退出；单实例（第二次启动时激活已有窗口）。
3. **原生能力**：审批或任务完成时的系统通知、托盘、在编辑器 / 资源管理器里打开文件、文件夹选择对话框。
4. **打包**：`npm --prefix web run build` → `go build -ldflags "-H windowsgui"`、应用图标、安装包；WebView2 运行时（Windows 11 自带）。
5. **界面**：去掉只对浏览器有意义的部分（开发模式提示、打开链接的说明），决定 Inspector 是否重新挂上作为调试视图。

待决定的问题记在 [awesome-learning/open-questions.md](../awesome-learning/open-questions.md)。

## 阶段和 `study/` 目录的对应

`study/` 目录按主题编号，与阶段编号的对应关系如下：

| `study/` 目录 | 对应阶段 |
|---|---|
| `00-overview`、`01-ai-types`、`02-anthropic-provider` | 阶段 1 |
| `03-agent-loop`、`04-tools` | 阶段 2（并行与插话/追加在阶段 6） |
| `05-event-protocol` | 阶段 3 |
| `06-session` | 阶段 4 |
| `08-context-management` | 阶段 5（`system-prompt.ts` 基础部分在阶段 2） |
| `07-openai-provider` | 阶段 8（`transform-messages.ts` 已在阶段 1 移植为 `ai.TransformMessages`） |
