# 桌面端原型设计（GPUI + `gopi -rpc`）

> 2026-12-10 起草；2026-12-11 写出第一版（见第 0 节）。
> 目标：秒启动、低内存的原生桌面端。界面用 Rust 的 GPUI 写，agent 仍是 Go 的 `gopi`，以子进程方式通过 [RPC 模式](rpc.md) 驱动。
> 界面结构参考 UI Hub 的 `agent-workspace` 配方（Web UI 用的 beUI 也出自那里），只取原型需要的部分。
> 可交互的界面原型（Artifact，私有）：<https://claude.ai/artifact/Agc9Du8XDLCTB3MJEDvp1q>。它用脚本模拟事件流，演示第 3 节的布局和交互，不连真的 gopi。

## 0. 现状（2026-12-11）

代码在 [`desktop/`](../desktop/)（分支 `desktop-gpui`）。完成了 M0–M3，包括设置页和一体化标题栏。

**运行**

```powershell
rustup update stable-x86_64-pc-windows-msvc            # 需要 Rust ≥ 1.100（gpui-pre-macros 用了 1.100 才稳定的 str::trim_prefix）
cargo +stable-x86_64-pc-windows-msvc run --manifest-path desktop/Cargo.toml -- -demo   # "--" 之后的参数原样传给每个 gopi 子进程
```

- Cargo 会从当前源码构建配套的 `gopi`。分发时把配套的 `gopi.exe` 放在桌面 exe 旁边。可用 `GOPI_BIN` 显式指定后端，或用 `GOPI_DESKTOP_CONFIG` 指定测试用的工作区列表。
- 冒烟测试：`GOPI_DESKTOP_PROMPT=…` 启动后发一条消息；`GOPI_DESKTOP_SETTINGS=providers|chat|workspaces|general` 启动后直接打开设置页的那一页。给子进程加 `-settings <临时文件>`，就不会碰真的 `settings.json`。
- `cargo test` 跑下面这些：
  - reducer 测试：读 `protocol/testdata/*.jsonl` 的黄金流，和 Web 的 `reducer.test.ts` 断言一致；
  - `desktop.json` 的读写测试；
  - 端到端测试：真的启动 `gopi -rpc -demo`，审批工具，一直跑到 `agent_settled`。找不到 gopi 时跳过。

**依赖**：`gpui-kit` 0.13.0，它固定了 `gpui-pre` 0.3.16（Zed GPUI 的快照）和 `gpui-component`。界面里只用了它的 `Textarea`（输入框，`submit_on_enter`）、`Input`（设置页的单行输入，API key 用 `masked` + `mask_toggle`）、`TitleBar` 和 `TextView::markdown`；其余是 GPUI 的 `div`，照原型的深色、素白强调色自己画。

| 文件 | 内容 |
|---|---|
| `rpc.rs` | `RpcClient`：`CREATE_NO_WINDOW` 启动 `gopi -rpc -cwd`。读线程按 `\n` 切行，送进通道。stderr 转到桌面端的 stderr。Drop 时关 stdin，1 秒还不退出就强杀 |
| `state.rs` | `SessionView::apply(event)`，是 `reducer.ts` 的移植。RPC 事件没有 Envelope，所以不按 id 去重；时间用收到事件的时刻；不做分页历史 |
| `workspaces.rs` | `desktop.json` 读写（先写临时文件再改名）。文件读坏了就在侧栏报错，不覆盖。还存 `idle_minutes`（空闲关闭，默认 10，0 = 从不）和 `restore_last`（启动时回到上次的会话，默认是） |
| `app.rs` | 工作区和子进程：只启动当前工作区，空闲超过 `idle_minutes` 关掉其他的。合批：一次取完通道里的记录，只 `notify` 一次。回应按 id 对应：记下"回来后做什么"。启动后回到上次的会话 |
| `settings.rs` | 设置页：模型服务商（卡片、就地编辑、从接口发现模型、两次点击确认删除，默认服务商不能删）、对话（系统提示词预设、Turbo / 自动压缩 / 自动重试）、工作区（列表、移除、空闲关闭时长）、通用（回到上次会话、关于）。前两页通过当前（或任一就绪的）工作区的 gopi 发设置命令，回应走 `Pending::Settings`，错误显示在设置页上；保存服务商后所有运行中的工作区重新取模型列表 |
| `ui.rs` | 标题栏（自己画：左段和侧栏同宽同色，右段是"工作区 › 会话"和运行状态；整条是拖动区，不放按钮）、侧栏（工作区 ▸ 会话、状态点、箭头单独折叠、悬停才出现的 ✕ 移除、找不到文件夹、底部"设置"）、对话（Markdown、可折叠思考、工具卡片 + 内嵌审批、提示、用时）、输入栏（模型菜单 + 思考强度、审批模式切换、上下文用量和"立即压缩"、发送 / 插话 / 停止） |

**实测**（Windows 11、调试版、演示模式）：

- 窗口就绪约 250–290 ms。
- 桌面端进程工作集约 105 MB，每个 gopi 子进程约 16 MB。
- 关窗口后子进程自己退出。

**和原型的差别 / 还没做**

- 设置页没有改默认模型的控件（输入栏的模型菜单切换时会同时成为默认值），也没有模型的显示名称、最大输出和图片输入这几个字段（保存时原样保留）。
- 设置命令要借一个工作区的 gopi 进程；一个工作区都没有时，模型和对话两页只显示提示。
- 追加（follow_up）是 **Ctrl+Enter**，不是 Alt+Enter：输入框的 `PressEnter` 只区分 secondary（Ctrl/Cmd）和 Shift。
- 模型菜单和上下文详情在输入栏上方就地展开，不是浮层。上下文只显示总量和压缩阈值，没有"指令和工具 / 对话"的拆分（`systemPromptTokens` 还没加）。
- 对话用普通滚动容器，没有用虚拟列表；工具结果截断显示。长会话的性能留给 M4。
- 没有 edit/write 的 diff 视图，参数按 JSON 显示。
- 每个工作区只显示最近 30 个会话；不显示存档的会话。
- 还没测：中文输入法、真实模型下改文件的完整流程，以及设置页的点击操作（编辑 / 保存服务商、从接口发现模型、切开关）。这些都需要手动操作窗口；设置命令本身有 Go 测试（`rpc/settings_test.go`），各页面的显示截图看过。

## 1. 原则

- **后端一行不改**：桌面端只是 `gopi -rpc` 的又一个客户端，和 Web UI 平级。缺什么能力先补到 RPC 协议里，不在 Rust 里重做 agent 逻辑。
- **多个文件夹作为工作区**：像 Codex、Claude 的桌面端那样，侧栏可以添加多个项目文件夹，每个文件夹下面列出自己的会话。
- **界面 = reduce(事件)**：照搬 Web 前端的思路（`web/src/state/reducer.ts`）。`session_loaded` 重置视图，之后每个事件只追加或更新条目。
- **原型只做"能用来写代码"的最小闭环**：管理工作区、看会话、发消息、看流式输出和工具调用、审批、中断、换会话，加一个设置页（服务商和模型、对话选项、工作区、通用）。文件树、导出、图片等继续用 Web UI（`gopi -web`）。

## 2. 工作区和进程结构

**一个工作区 = 一个文件夹 = 一个 `gopi -rpc -cwd <文件夹>` 子进程。** gopi 的工具环境、AGENTS.md、技能、会话目录都按 cwd 决定，一个进程固定一个 cwd 最简单，RPC 不用改。

```
┌──────────────────── gopi-desktop.exe（Rust / GPUI）────────────────────┐
│  UI 线程：侧栏（工作区 ▸ 会话） │ 对话 │ 输入框                           │
│      ▲ cx.notify（每帧最多一次）              │ 用户操作                  │
│  AppState：workspaces[]，每个有 会话列表 / 当前会话 ViewState / 进程状态     │
│      ▲ 事件（带工作区 id）                    │ Command                   │
│  WorkspaceHost × N：每个管一个子进程（读线程 + stdin 写入 + 待回复表）     │
└────────┬──────────────────────┬───────────────────────┬─────────────────┘
         │ stdin/stdout JSONL    │                       │
   gopi -rpc -cwd D:\proj\goPi   gopi -rpc -cwd D:\blog   （未展开的工作区不启动）
```

- **工作区列表归桌面端管**，存在 `<用户配置目录>/gopi/desktop.json`：`{"workspaces":[{"path","name"}],"last":{"workspace","session"}}`。它不是 gopi 的 `settings.json`，模型、服务商仍由 gopi 的设置决定，所有工作区共用。
- **按需启动**：启动时只拉起上次用的工作区；其他工作区在展开或点进去时才启动，拿到 `session_loaded`（第一条记录，相当于"就绪"）后发 `list_sessions` 填侧栏。空闲（没在运行、不是当前工作区）超过 10 分钟的子进程关掉，再展开时重启，约 80 ms。
- **并发**：不同工作区可以同时运行（各是各的进程）；同一个工作区一次只运行一个会话，运行中不能在这个工作区里换会话（RPC 的 `switch_session` 本来就拒绝），但可以切到别的工作区。侧栏在运行中的会话旁加标记。
- **会话只属于创建它的文件夹**，模型不能改变工作目录，只有用户（宿主）能选文件夹。这一点借鉴 dsh 的 `docs/subsystems/working-directory.md`（"A Session works in one directory"），goPi 的会话文件本来就按 cwd 分目录存放。
- **文件夹不见了**（被删或移走）：侧栏里这个工作区标灰，提示"找不到文件夹"，可以移除或重新定位；不自动删会话文件。
- 子进程用 `CREATE_NO_WINDOW` 启动，stderr 写到桌面端日志。后端按 `GOPI_BIN`、桌面 exe 同目录、Cargo 构建产物的顺序选择。
- 关闭窗口：关掉所有子进程的 stdin → gopi 中断运行、写完会话文件后自行退出（RPC 已保证）；3 秒没退出再强杀。
- 子进程意外退出：那个工作区显示横幅和"重启"按钮，重启后 `session_loaded` 恢复界面，其他工作区不受影响。

## 3. 界面（参考 `agent-workspace` 配方）

```
┌─ 侧栏 ───────────────────┬─ 对话 ──────────────────────────────────────┐
│ [+ 新会话]                │ goPi › 会话标题           模型 · 思考强度   │
│                          ├─────────────────────────────────────────────┤
│ 工作区            [+ 添加]│ 你：把 README 的错别字改掉                   │
│ ▾ goPi   D:\proj\goPi      │ ▸ 思考（折叠）                                │
│     会话 A  ●运行中       │ 助手：好的，我先看一下……                      │
│     会话 B               │ ┌ edit README.md ──────────────── 等待审批 ┐ │
│ ▾ blog   D:\blog          │ │ -错别字  +正确的字                        │ │
│     会话 C               │ │ [允许]  总是允许   拒绝                    │ │
│ ▸ notes（未启动）         │ └──────────────────────────────────────────┘ │
│                          ├─────────────────────────────────────────────┤
│                          │ ┌ 输入框（Enter 发送，Esc 中断）─────────────┐ │
│                          │ │ + ✦deepseek-flash 思考中▾  默认审批▾ ◔ [→] │ │
│                          │ └──────────────────────────────────────────┘ │
└──────────────────────────┴─────────────────────────────────────────────┘
```

| 区域 | 配方里的槽位 | 原型里做什么 | 用到的 RPC |
|---|---|---|---|
| 侧栏 | `nav.projects` | 每个工作区都有新建入口。展开后可打开保存过的会话，删除会话须二次确认 | `list_sessions`、`new_session`、`switch_session`、`delete_session` |
| 对话 | `main.activity` + `main.artifact` | 用户消息、助手文字（Markdown）、可折叠的思考、工具调用卡片（参数 + 结果，edit/write 显示 diff）、重试/压缩提示、"用时" | 事件流 |
| 审批 | `approval.approve` | **内嵌在工具卡片里**（不弹窗）：允许一次 / 总是允许 / 拒绝 | `approve` |
| 输入框 | 配方 `agent-chat` 的 `footer.composer` | 空闲时发送；运行中发送 = 插话（`steer`），Alt+Enter = 追加（`follow_up`）；Esc 中断 | `prompt`、`steer`、`follow_up`、`abort` |
| 输入栏底部 | — | 左：模型菜单（按服务商分组，没 key 的灰掉；下方一排思考强度）。右：审批模式菜单（默认审批 / Turbo）、上下文圆环（点开：已用百分比、"指令和工具 / 对话 / 剩余"三段、自动压缩阈值线、"立即压缩"）、发送 / 停止 | `get_available_models`、`set_model`、`set_thinking_level`、`set_approval_mode`、`get_session_stats`、`compact` |
| 标题栏 | — | 工作区名 › 会话名、运行状态 | `get_state` |

遵守配方里的两条约束：

- **活动只追加**（`activity-must-be-append-only`）：工具卡片只会从"等待审批 → 运行中 → 完成 / 失败"往前走，失败就在原处标红，不改写之前的条目。
- **每个视图只有一个主操作**（`single-primary-action`）：输入框的"发送"和审批卡片的"允许"是各自区域里唯一的实心按钮，"总是允许""拒绝""添加文件夹"用次要样式。

原型不做：右侧面板（文件树、活动）、图片、斜杠命令菜单、重新编辑 / 分叉、导出、深色以外的主题、git worktree（Codex 有，以后再说）、多窗口。

### 设置页

从侧栏底部的"设置"进入，整页替换对话区，左边是分类，左上角"返回对话"。每个分类开头写明保存在哪里：gopi 的 `settings.json`（所有工作区共用）还是桌面端的 `desktop.json`。

| 分类 | 内容 | 保存在 | 用到的 RPC |
|---|---|---|---|
| 模型服务商 | 新会话的默认模型（只读显示，在输入栏切换）；服务商卡片：名称、协议、接口地址、key 状态（末四位或 `$环境变量`，缺 key 标黄）、模型数；"编辑"在卡片里展开表单：名称、协议（Anthropic Messages / OpenAI Responses）、接口地址、API Key（密码框，留空保持不变）、模型表（ID、窗口、思考开关、删除）、"从接口发现模型"；"保存"是唯一的主按钮；默认模型所在的服务商不能删 | settings.json | `get_settings`、`put_provider`、`delete_provider`、`discover_models`（已加，见 rpc.md） |
| 对话 | 系统提示词预设（单选，显示文件名和说明）；Turbo 审批模式、自动压缩、自动重试三个开关 | settings.json | `list_system_prompts`、`set_defaults`（已加；三个开关都走 `set_defaults`） |
| 工作区 | 文件夹列表（路径、进程状态、移除）、添加文件夹；空闲进程多久关闭（5 / 10 / 30 分钟 / 从不） | desktop.json | 无（桌面端自己管） |
| 通用 | 启动时回到上次的会话；外观（原型只有深色）；关于：gopi 路径、版本、设置文件、日志目录 | desktop.json | 无 |

设置命令在 `rpc/settings.go`：可选的 `rpc.SettingsHost` 接口，由 cmd/gopi 的 `rpcHost` 转给 `*config.Store`；key 永远不回传（`Store.Public` 只给 `hasApiKey` / `apiKeyHint`）。

## 4. Rust 代码结构

一个 crate，放在仓库的 `desktop/` 下，不进 Go 模块：

```
desktop/
  Cargo.toml          gpui、gpui-component（输入框、按钮、Markdown、滚动列表）、serde_json
  src/
    main.rs           打开窗口、主题、快捷键
    workspaces.rs     desktop.json 的读写；工作区列表、按需启动和空闲关闭
    rpc.rs            WorkspaceHost：启动一个子进程、读线程、按 id 对应回应（id → oneshot）、事件带上工作区 id 转给 UI
    protocol.rs       Command / Response / 事件的 serde 类型（只写原型用到的字段，其余忽略）
    state.rs          ViewState + reduce(event)：reducer.ts 的移植，纯函数，可单测
    ui/
      workspace.rs    三块布局、子进程状态横幅
      sidebar.rs      工作区分组 + 会话列表
      thread.rs       虚拟列表（gpui 的 list）+ 各类条目的渲染
      tool_card.rs    工具卡片和内嵌审批
      composer.rs     输入框
```

关键做法：

- **事件合批**：读线程只把解析好的事件推进通道；UI 侧一次取完通道里的全部事件再 `reduce`，最后 `cx.notify()` 一次。流式文字一秒几十个 delta 也只触发每帧一次重绘。
- **状态测试不依赖界面**：`state.rs` 用 `protocol/testdata/*.jsonl` 的黄金事件流做单测，和 `web/` 的 reducer 测试读同一批文件，两个前端对同一个流应得出同样的条目序列。
- **长会话**：对话用虚拟列表，只排版可见条目；工具结果默认折叠，展开时才排版全文。

## 5. 性能目标（原型就要测）

| 指标 | 目标 | 测法 |
|---|---|---|
| 冷启动到窗口可交互 | < 300 ms（不含 gopi） | 启动时间戳 → 第一帧 |
| 打开一个 500 条消息的会话 | < 200 ms | `switch_session` → 首帧渲染完成 |
| 空闲内存（UI 进程） | < 80 MB | 任务管理器"专用工作集" |
| 流式输出时 CPU | 单核 < 15% | demo 模式长回复 |

`gopi -rpc` 本身（2026-12-10 实测，`-demo -no-session`）约 80 ms 输出第一条 `session_loaded`，空闲工作集约 13 MB（提交内存约 48 MB，主要是 Go 运行时预留）。它和 UI 并行启动，不在关键路径上（窗口先出来，会话列表随后填上）。

## 6. 里程碑

| 步骤 | 内容 | 完成标准 |
|---|---|---|
| M0 探路 | 定工具链和 GPUI 版本；空窗口 + 启动 `gopi -rpc -demo`，把事件打印到日志 | Windows 上编译运行通过，测出空窗口的启动时间和内存 |
| M1 只读 | `state.rs` + 对话视图：启动后显示 `session_loaded` 的历史，demo 模式下流式显示 | 黄金流单测通过；demo 回复流畅 |
| M2 交互 | 输入框、中断、内嵌审批 | 用真实模型改一个文件，全程不碰 Web UI |
| M3 工作区 | `desktop.json`、添加 / 移除文件夹、按需启动和空闲关闭、侧栏分组、会话新建和切换 | 两个工作区同时运行互不影响；重启桌面端后回到上次的会话 |
| M4 收尾 | 测性能表；子进程崩溃恢复；打包（exe + gopi.exe 放一起） | 第 5 节的指标达标或写明差距 |

## 7. 风险和待定

- **GPUI 还在 1.0 之前**：crates.io 上 `gpui` 是 0.3.0、`gpui-component` 是 0.13.0（2026-12-10 查询），接口会变。原型锁定版本，M0 先验证这一组在 Windows 上能编译运行。
- **工具链**：本机 Rust 默认是 `windows-gnu`（MSYS2 GCC），也装了 `windows-msvc`。GPUI 在 Windows 上用 DirectX，官方按 MSVC 构建，桌面端预计用 `cargo +stable-x86_64-pc-windows-msvc`，M0 确认（需要 VS Build Tools 的链接器）。
- **Markdown 和代码高亮**：优先用 `gpui-component` 自带的；不够用再说，原型阶段可以接受朴素显示。
- **中文输入法**：GPUI 在 Windows 上的 IME 支持要在 M0/M2 里实际试。
- **多工作区的开销**：每个打开的工作区一个 gopi 进程（工作集约 13 MB）。同时打开很多个时靠"空闲 10 分钟关闭"控制，M4 实测。
- **同一工作区并发运行**：v1 不支持（一个进程一次一个会话）。要支持就给同一文件夹多开进程，会话文件各自独立、有文件锁，后端不用改。
- **RPC 缺口：输入栏底部要的两样**（M2 前补到 `rpc/`，同时记进 `docs/rpc.md`）：
  - `set_approval_mode {mode: "default"|"turbo"}`（goPi 增加）：写进 `settings.json` 的 `approvalMode`。RPC 的审批判断本来就在每次工具调用时读当前设置，所以下一个工具调用立刻生效；`get_state` 里也带上 `approvalMode`。
  - 上下文拆分：`SessionStats` 现在只有总的 `contextTokens`、`contextWindow`、`reserveTokens`。加一个 goPi 字段 `systemPromptTokens`（system prompt + 工具定义，按 chars/4 估算，和 compaction 的估算口径一致），"对话" = `contextTokens - systemPromptTokens`。圆环在每次 `agent_settled`、`compaction_end`、切换会话后重新取一次，不在流式输出时轮询。
- **RPC 缺口：设置页**（M3 之后补）：`get_settings`（`Store.Public` 的内容）、`set_defaults`、`put_provider` / `delete_provider`、`discover_models`、`list_system_prompts`。它们改的是所有工作区共用的 `settings.json`，任意一个工作区的 gopi 进程执行都行，桌面端固定用当前工作区的进程；其他进程每次运行前会重新读设置（`settingsRunner`），不用通知。

参考：deepseek-harness（dsh）的 `docs/architecture.md`、`docs/subsystems/working-directory.md` 和桌面宿主的做法（借鉴了"会话固定一个目录、只有宿主能改""宿主拥有子进程、等就绪记录"两点，没有借鉴它的插件框架）；UI Hub MCP 的 `ui-hub://recipes`（`agent-workspace`、`agent-chat`）和 `ui-hub://anti-patterns`；Web 端的对应实现见 `web/src/App.tsx`、`web/src/state/reducer.ts`。
