# Web UI 原型

位置：`web/prototype/`。纯 HTML、CSS 和 ES modules，没有构建步骤。（正式前端改用 React + TypeScript + Vite，见 awesome-learning/webui-design.md 的"前端技术栈"；原型保留，作为交互和事件契约的参照。）用 Claude 预览配置 `webui-prototype`（`.claude/launch.json`）启动，或者直接运行：

```bash
python -m http.server 5190 --bind 127.0.0.1 -d web/prototype
```

| 文件 | 作用 |
|---|---|
| `mock-agent.js` | 模拟后端：按 pi 的 `AgentEvent` 形状发出事件，接收 prompt / steer / followUp / abort / approve 命令 |
| `app.js` | 界面，本质上是对事件流的 reduce |
| `styles.css` | 设计 token 和组件样式 |

## 核心思路：界面 = reduce(事件)

界面只消费事件，从不直接读取 agent 的内部状态。模拟后端和将来真实的 SSE 后端是同一个接口：

```
mock-agent.js  ──(id, at, event)──▶  handle(event)  ──▶  只追加或就地更新 DOM
       ▲                                                     │
       └──────── prompt / steer / followUp / abort / approve ┘   （真实实现中是 POST）
```

接入真实后端时，只需要把 `new MockAgent(handle)` 换成一个 `EventSource`，再加几个 `fetch` POST 请求。`id` 字段就是 SSE 的 `id:`，断线重连时浏览器会通过 `Last-Event-ID` 告诉服务器从哪里继续。

## 事件契约（草案）

pi 原有的事件（定义见 `study/03-agent-loop/types.ts` 末尾的 `AgentEvent`）：
`agent_start/end`、`turn_start/end`、`message_start/update/end`、`tool_execution_start/update/end`。

对应 pi 会话条目的事件。名字和 pi 的 session entry 类型一致，见 `study/06-session/session-format.md`：

| 事件 | 用途 |
|---|---|
| `model_change { provider, modelId, previous }` | 切换模型；在时间线上显示为一条分隔线 |
| `thinking_level_change { thinkingLevel, previous, clamped? }` | 切换思考强度；`clamped` 表示因为模型不支持推理，被强制设为 off |
| `compaction_start { reason }` / `compaction_end { tokensBefore, summary, estimatedAfter }` | 手动或自动压缩；`reason` 取值为 `manual` 或 `threshold` |

goPi 的扩展事件，pi 里没有：

| 事件 | 用途 |
|---|---|
| `session_loaded { cwd, resumed, earlierMessages, … }` | 新建或恢复会话 |
| `workspace_opened { cwd, name, branch, contextFiles }` | 打开了工作区 |
| `context_usage { tokens, contextWindow, usageTokens, trailingTokens, estimated, compactAt }` | 上下文统计。`tokens` 为 `null` 表示刚压缩过，大小未知 |
| `request_sent { turn, provider, body }` | Inspector 的"请求"页：经过 `convertToLlm` 转换后实际发出的请求体 |
| `tool_approval_request { toolCallId, toolName, args }` | agent 在 `beforeToolCall` 钩子里阻塞，等待用户决定 |
| `tool_approval_resolved { toolCallId, decision }` | 用户的决定：`once`、`always`、`deny`，或者 `aborted`（中断） |

关于 `message_update`：pi 每个事件都带着完整的 `partial` 消息，原型里去掉了，只保留 `assistantMessageEvent`，因为通过 SSE 传输时，每个 delta 都附带一份完整快照太浪费带宽。但这也带来一个问题：浏览器断线重连后，怎么得到当前的完整状态？（已解决：服务端在内存里保留整段事件日志，重连时按 `Last-Event-ID` 补发；恢复保存过的会话时，第一个事件 `session_loaded` 带上全部消息。见 [event-contract.md](event-contract.md)。）

## 从 ui-hub-mcp 借鉴了什么

骨架来自 ui-hub 的配方 `agent-workspace`，再结合 `agent-chat` 的输入区。每个组件都用原生 JS 重写，只借鉴设计和交互，没有复制 React 源码。

| 位置 | 借鉴的组件 | 借鉴的设计 |
|---|---|---|
| 对话视口 | `beui:message-scroller` | 离底部 56px 以内视为"跟随"状态，内容增长时自动滚到底；用户向上滚动后停止跟随，并显示"跳到最新"按钮 |
| 状态指示 | `beui:agent-progress` | 一行显示：动画字形、当前动作（思考中 / 运行命令 / 等待审批）、已用时间，只在真实运行期间出现 |
| 推理 | `beui:reasoning-text`、`beautiful:thinking` | 流式输出时有微光效果，结束后自动收起，显示为"思考了 N 秒"，作为答案的次要信息 |
| 工具调用 | `beui:tool-result`、`beautiful:tool-chips` | 一行摘要（状态图标、工具名、目标、元信息）；运行时展开，**成功后自动收起，失败保持展开** |
| 文件修改 | `beui:file-diff` | 增删行用背景色和 +/− 符号双重标记，标题行显示 +N −M |
| 审批 | `beui:tool-approval` | 放在工具卡片内部，参数就是卡片里展开的参数，另外写一句风险说明；三个选项：允许一次（主操作）、本会话总是允许、拒绝；Enter 和 Esc 有快捷键；决定后收起成一行结果 |
| 输入区 | `beui:prompt-input` | 自动增高；模型选择；发送和停止共用同一个按钮位置；中文输入法组字时按 Enter 不会发送 |
| 色板 | `src/styles/beui.css` | 中性的 oklch 灰阶、一个主色、成功/警告/危险三种语义色，支持浅色和深色主题 |
| 工作区侧栏 | `beui:ai-sidebar` | 顶部是工作区切换器（名称、路径、分支），下面"会话 / 文件"两个标签页 |
| 工作区菜单、思考强度、上下文 | `beui:popover` | 锚定在触发按钮旁边，Esc 或点击外部关闭，焦点回到触发按钮，方向键在选项间移动 |
| 打开文件夹 | `beui:morphing-modal` + `beui:breadcrumb` | 单个对话框，包含路径输入框、可点击的面包屑和子文件夹列表；Enter 进入，Backspace 返回上一级 |
| 文件树 | `beui:file-tree` | `role=tree`，方向键导航，文件夹按需加载；R/M 标记本会话中 agent 读过或改过的文件，C 标记上下文文件 |
| 轻提示 | `beui:animated-toast-stack` | 只用于短暂的确认（已复制、已切换），不用于需要处理的错误 |

## 工作区、思考强度、上下文统计

**工作区**
- 侧栏顶部的切换器列出最近用过的工作区，也可以通过"打开文件夹…"（Alt+O）选择新目录。
- 浏览器拿不到服务端的文件路径（`showDirectoryPicker` 返回的是句柄，不是路径），所以目录列表必须由服务端 API 提供：`GET /api/fs/list?path=`，只返回目录名，并由服务端限制可以访问的范围。
- 对话框会提示打开后 agent 能访问哪些内容，以及会加载哪些 AGENTS.md / CLAUDE.md。查找方式和 pi 一样，从工作目录一路向上找。
- 切换工作区会开始一个新会话。会话按工作目录分组，这也是 pi 的存储方式。

**思考强度**
- 输入框下方的按钮只显示文字（如"思考 中"），不带图标。只开放 4 档：低 / 中 / 高 / 超高，id 沿用 pi 的 `low` / `medium` / `high` / `xhigh`；pi 另外的 `minimal`、`max` 不开放。浮层里每档注明 token 预算（示意值）。在输入框里按 Shift+Tab 循环切换（pi 的 `app.thinking.cycle`）。偏好里存的旧档位会回落到"中"。
- 不支持推理的模型强制设为"关闭"（pi 的 clamp 行为）。切回支持推理的模型后，恢复原来的档位。
- 每次修改都作为 `thinking_level_change` 记进会话，并在时间线上显示为一条分隔线；从下一次请求开始生效，体现为请求体里的 `thinking.budget_tokens`。

**上下文统计**
- 输入框右侧有一个圆环，显示已用百分比，圆环上的红点是自动压缩阈值。超过 75% 变成警告色，接近阈值变成危险色。
- 点开后显示总量、按类别的构成（系统提示词、工具定义、上下文文件、压缩摘要、用户消息、助手回复、工具结果）、阈值位置，并说明总量是怎么算出来的。
- 算法和 pi 的 `getContextUsage` 一致：最近一次回复的 usage，加上之后新增消息的估算（字符数 ÷ 4）。还没有任何回复时全部用估算；**刚压缩完时显示为未知**，等下一次回复再更新。
- 自动压缩阈值是"上下文窗口 − reserveTokens（16384）"；也可以点"立即压缩"手动触发（pi 的 `/compact`）。

遵守的 ui-hub 反例规则：
- `activity-must-be-append-only`：已经发生的记录不改写，失败就地标记。
- `fake-loading`：进度指示和计时器绑定 `agent_start` / `agent_end`。
- `single-primary-action`：每个视图只有一个主按钮；运行中输入框为空时，发送按钮变成"停止"，并且不用主色。
- `icon-without-label`：只有图标的按钮都带 `aria-label`。

- `nested-card`：审批面板放在工具卡片内部，不另外嵌一张卡片。

没有采用的：`beui:todo-list`（pi 没有任务计划工具）、`beui:citations` 和 `beautiful:context-cards`（goPi 没有检索功能）、`beui:ai-sidebar` 的拖拽移动和书签。

## 视觉细节约定

- **图标**：`index.html` 顶部的 `<symbol>` 是统一的线性图标集（24 网格，用 currentColor 描边）。HTML 里用 `<svg class="ic"><use href="#i-名字"/></svg>` 引用，JS 里用 `icon(名字)` 生成。不要再用 ✓ ▶ ⑂ 之类的 Unicode 字符当图标，它们在不同字体下大小和基线都不一致。
- **控件**：模型、思考强度、上下文三个入口都做成"按钮 + 浮层"，不用原生 `<select>`，这样风格和键盘交互都能保持一致。
- **快捷键提示**：放在输入框外面的下方，用 `<kbd>` 显示；手机上隐藏。
- **审批**：做出决定后，审批面板从卡片里移除，结果折进标题行的"已允许 / 总是允许"小标记；事件流里仍然保留完整记录。
- **Inspector**：事件筛选用可切换的小圆角按钮，颜色与事件类型一致。隐藏 delta 时，连续的 delta 折叠成一行"… N 个 message_update"，这样序号的跳跃有交代。"用量"页顶部有费用、缓存命中率、输出三张摘要卡片。
- **截图检查**：浏览器面板隐藏时截图不可靠，所以用 ui-hub-mcp 里的 `playwright-core` 驱动本机 Edge 做无头截图，覆盖深色和浅色、桌面和手机，以及各个交互状态。

快捷键：Alt+N 新会话、Alt+O 打开文件夹、Alt+I 开关 Inspector。没有用 Ctrl，是因为 Ctrl+N 之类的组合被浏览器占用，网页拦截不到。

## goPi 特有的：Inspector 面板

这是学习用的面板，对应路线图的阶段 7：
- **事件**：完整的事件流，可以按类型过滤，`message_update` 默认隐藏；点击任意一行可以展开它的 JSON。
- **请求**：每一轮实际发给 provider 的请求体，可以看到 system 上的 `cache_control`，以及 `tool_result` 是怎么合并进 user 消息的。
- **用量**：每一轮的 input、cacheRead、cacheWrite、output 和费用。从第 2 轮开始能看到缓存命中。

## 原型里可以体验的 pi 行为

- **插话（Enter）**：在当前这一轮结束后注入对话。**追加（Alt+Enter）**：等 agent 把活全部做完后再注入。两种都会先显示在输入框上方的队列里，可以撤回。
- **中断（Esc 或停止按钮）**：部分输出保留，消息的 `stopReason` 记为 `aborted`；每个还没有结果的工具调用都会补上一条错误结果；还在排队的消息退回输入框。
- **错误和中断也是消息**：在对话里显示为一行说明，而不是弹窗。

## 第二版原型：`web/prototype-hub/`（2026-11-14）

第一版只借鉴 UI Hub 的设计、用原生 JS 重写；第二版直接**使用** UI Hub 的 React 组件，并且连真实的 gopi 后端。运行方式和文件结构见 [web/prototype-hub/README.md](../web/prototype-hub/README.md)。

**怎么用 UI Hub 搭出来的**（五个工具依次调用，结果都在仓库外的草稿里，没有提交）：

1. `ui_hub_map`：286 个组件、24 个能力域；配方 `agent-workspace`（"答案旁边展示工作、证据和改动"）最接近 goPi。
2. `ui_hub_retrieve`：按"思考""工具结果""输入区""对话视口""运行状态""会话侧栏""面板切换"分别取候选，再用 `id` 模式拿完整记录（props、坑、demo 里写死的值）。
3. `ui_hub_compose`：配方给出 nav / main / approval 三个区域和槽位；去掉 goPi 用不上的 `todo-list`（pi 没有计划工具）和 `citations`（没有检索）。
4. `ui_hub_scaffold`：把 11 个组件和依赖闭包拷进 `web/prototype-hub/src/components/beui`，import 全部改成相对路径；`theme.css` 的主色用正式前端的蓝色。
5. `ui_hub_verify`（无头 Edge）：浅色、深色、手机三种视口，页面加载、控制台、横向溢出、焦点环、组件渲染全部通过，无障碍树里没有无名控件。

**布局**：左栏 `ai-sidebar`（会话 + 本会话读过 R / 改过 M 的文件）；中栏标题栏（`agent-progress`）、对话（`message-scroller`）、输入区（`prompt-input`）；右栏 `tabs` 三页：活动（`agent-activity`，每次运行一段）、改动（`file-diff`，本会话所有 write / edit）、事件（线上事件流）。对话里：思考用 `reasoning-text`，审批用 `tool-approval`，read / bash 用 `tool-result`，write / edit 用 `file-diff`；短暂确认用 `animated-toast-stack`。

**和正式前端的关系**：数据层一行没重写。`useGopi` 直接 import `web/src/api.ts` 和 `web/src/state/reducer.ts`，原型只换"怎么画"。goPi 概念到组件 props 的映射全部集中在 `src/gopi/adapters.ts`，组件源码不改（UI Hub 的约定：换肤只改 `theme.css`）。

**几处取舍**：

| 问题 | 做法 | 依据 |
|---|---|---|
| `tool-result` 只有 running / success / error / cancelled，没有"排队中" | 还没开始执行的工具画一行虚线占位"排队中 / 生成参数中…"，不用 running | hub 反例 `fake-loading` |
| 配方把审批放在 overlay 区 | 仍然放在对话里工具的位置 | 第一版的结论：参数就在卡片里，决定后收起；hub 反例 `nested-card` |
| `ai-sidebar` 默认的行菜单是重命名 / 移动 | `renderMenu` 换成 goPi 的操作（打开、复制会话 ID、新会话） | goPi 的会话不支持重命名和移动 |
| `prompt-input` 运行中不让提交 | 输入框有字时 `loading=false`（发送 = 插话或追加），空的时候才是停止按钮；`leadingAction` 放"插话 / 追加"切换，Alt+Enter 总是追加 | 第一版的"发送和停止共用一个按钮" |
| 右栏在窄屏会盖住对话 | 只在宽于 1100px 时默认打开，Alt+B 开关 | verify 的手机截图 |
| Vite 默认只绑 IPv6 `[::1]` | `server.host: '127.0.0.1'`，`-dev-origin` 跟着改 | 浏览器面板连不上 `[::1]` |

**原型本身没做的**：组件里写死的英文（Allow once、Completed、Run / Read）没有翻译；没有设置页；右栏没有请求 / 原始响应 / 用量页。这三点在正式前端 `web/` 里都已补上（英文的翻译清单见 `web/src/components/beui/LOCAL-PATCHES.md`），原型保持原样。

**采用**（2026-11-14）：用户确认后，正式前端 `web/` 按这个原型重做，原型保留作参照。和原型相比，正式版多了这些：设置页（同样的逻辑，换成 beui 的 token）、Inspector 作为右栏的第三页（Alt+I 直接跳过去，事件 / 请求 / 响应 / 用量四个小页照旧）、每个会话一份草稿、运行中 Esc 中断、重试倒计时、缺 API key 时先打开设置页。审批卡里 write / edit / read 的参数沿用原来的 `ToolArgs`（带行号、每处修改的增删行）。依赖从 React 18 升到 React 19 + Vite 8 + Tailwind 4 + Vitest 4；`dist` 用精简版 shiki 控制在 1.5 MB 左右（见 `web/src/shiki-lite.ts`）。之后的打磨（原生控件换成自绘、悬停提示、中文化、窄屏右栏）见 awesome-learning/webui-design.md 的"打磨：原生控件、滚动条和中英混排"。
