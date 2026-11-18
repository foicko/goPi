# 还没解决的问题

解决后，把答案移到对应的主题文件里，并在这里标注 ✅ 和指向答案的链接。

## 读完 00-overview 后的自测题

> 2026-11-13 · 来源：阅读 study/00-overview

- [x] ✅（答案见 [阶段 0 笔记 T0.1](../docs/notes/00-overview.md#t01-自测题)）用户在 agent 执行工具时发了一条消息，插话和追加的处理有什么区别？
- [x] ✅ 为什么 `convertToLlm` 每一轮都要调用一次，而不是在保存消息时就转换好？（提示见 [agent-architecture.md](agent-architecture.md)）
- [x] ✅ 网络在流式输出到一半时断了，最后会得到一条什么样的 AssistantMessage？
- [x] ✅ 如果 ToolResultMessage 没有 `details` 字段，Web UI 要显示 diff 会遇到什么麻烦？

## Go 实现时要做的设计决定

> 2026-11-13 · 来源：阅读 study/00-overview

- [x] ✅（答案见 [go-design.md](go-design.md)）消息的联合类型在 Go 里怎么表示？用 sealed interface 加按 `type` 字段分发的 `UnmarshalJSON`，还是别的方式？怎么让应用加入自定义角色？
- [x] ✅（答案见 [go-design.md](go-design.md)）流式接口用 channel 还是 `iter.Seq2`？什么情况下返回 `error`，什么情况下把错误写进消息？

## Web 层

> 2026-11-13 · 来源：设计 Web UI 原型时

- [x] SSE 的每个 `message_update` 都去掉了完整的 partial 消息以节省带宽。那么浏览器断线重连时，怎么得到当前正在流式输出的消息的完整状态？是发一个快照事件，还是从会话记录里重放？（阶段 4 要解决）
  - **已解决**（2026-11-14）：两种都用，分两种情况。同一次启动里重连：server 的内存事件日志按 `Last-Event-ID` 从断点补发，增量一个不少，正在流式输出的消息也能拼完整（阶段 3）。服务重启之后：事件日志没了，从会话文件恢复消息，作为第一个事件 `session_loaded` 发给前端（快照），之后照常增量。见 [sessions-and-retry.md](sessions-and-retry.md) 的"事件日志不存盘"。

## 模型元数据从哪来

> 2026-11-13 · 来源：决定只适配少数几种协议（现在是 Anthropic Messages 和 Responses）、不移植 pi 的模型目录时

- [ ] 不做模型目录后，`contextWindow`、`maxTokens`、单价、是否支持推理/图像输入这些元数据从哪里来？用户在配置文件里写？内置几个常用模型的默认值？还是启动时调用各端点的 `/models` 接口（大多不返回窗口大小和价格）？压缩阈值（阶段 5）和费用统计（阶段 7 的 Inspector）都依赖它。
  - （2026-11-13 补充，来源：T0.4 调用 DeepSeek 时）一条线索：DeepSeek 的 `GET /models` 除了 id，还返回 `context_window`（1048576）、`max_output_tokens`、`input_modalities`、`effort.supported_levels`（low/high/max）和 `default_level`，但**没有单价**。OpenAI 官方的 `/models` 只有 id。所以可以考虑：启动时尝试读 `/models` 里的这些扩展字段，配置文件可以覆盖，读不到再用保守的默认值。仍未决定。
  - （2026-11-14 部分解决，来源：阶段 5）压缩需要的 `contextWindow` 和已有的 `maxTokens` 一样，放进设置页由用户填写，默认 200000（Claude 的窗口；DeepSeek 等要自己改大）。单价、能力标志（Inspector 的费用统计要用）仍未决定，`/models` 的扩展字段这条路还没试。见 [context-management.md](context-management.md)。
  - （2026-11-15 部分解决，来源：补齐 pi 的图片输入）能力标志里的"能不能看图"按 pi 的写法放进模型设置的 `input`（默认 `["text"]`），设置页每个模型一个"看图"开关；"从接口获取模型列表"会读 `/models` 的 `input_modalities`（DeepSeek 有）。窗口默认值也统一成 pi 的 128000。**单价仍未决定**，所以还没有费用统计。见 [go-design.md](go-design.md#补齐-pi-的外围功能时的几个决定)。

## 未提交的一批修复，和 pi 对不上的地方

> 2026-11-14 · 来源：用户问"项目还有很多问题，pi 有没有这些问题，能不能借鉴 pi 修"。审查的是 7effc15/e2bec3b 之后工作区里未提交的约 30 处改动，逐条对照 `reference/pi-mono`。

和 pi 一致、建议保留：`context_edit` 条目排除失败回复（pi 的 `_omitRecoveryAttempt`，agent-session.ts）、用户消息开始时清 `overflowRecoveryAttempted`（pi 的 `_handleAgentEvent`）、read 流式选行（read.ts 的 `selectLinesFromStream`）、bash 输出只留尾部并溢出到临时文件（output-accumulator.ts 的 `OutputAccumulator`）、Retry-After（pi 在 provider 层做，provider-retry.ts 的 `getRetryDelayMs`，goPi 放在会话层，效果相近）、`reasoning` 能力开关（pi 来自模型目录）、按条目 ID 分支、手动重载 AGENTS.md（pi 的 `/reload`）。

pi 没有、而且会造成退化的（**已解决**，2026-11-14 按建议修复：改回 pi 的做法，文件锁保留；结论见 [go-design.md](go-design.md#一批健壮性修复哪些照-pi-做哪些是-gopi-多做的)）：
- [x] `agent/loop.go` 一次运行最多 50 次模型请求：pi 没有上限，长任务会被截断。
- [x] `ai.NewStreamClient` 的 `http.Client.Timeout = 5min` 包括读响应体：长的流式回复会在 5 分钟时被切断。pi 只在调用方给了 `timeoutMs` 时才设超时。
- [x] bash 默认 120 秒超时，并改了 pi 原文的参数说明：pi 是"no default timeout"。
- [x] `checkCompaction` 删掉了"回复早于最新压缩就跳过"：pi 保留着（`assistantIsFromBeforeCompaction`）。
- [x] API key 绑定到 base URL：`-base-url` 加环境变量的 key 不再生效（CLAUDE.md 里的 Responses 示例命令因此跑不通）。pi 按 provider 取 key，不看 URL。
- [x] `Branch` 追加一条 pi 不认识的 `branch` 条目：pi 的 `branch` 只移动内存里的叶子。
- [x] 给 `ai.UserMessage` 加了 `EntryID` 字段：pi 用一张 `消息 → 条目 ID` 的旁表（`_entryIdsByMessage`），不改消息类型。
- [x] write/edit/bash 改成顺序执行、写文件后不再检查中断、`WriteFile` 改成临时文件 + 改名、会话文件中间有坏行就拒绝打开、压缩参数按窗口大小钳制：都和 pi 不同（pi 并行执行、写完检查 `signal.aborted`、直接 `writeFile`、跳过坏行、不钳制）。
- [x] 新文件（`session/lock_*.go`、`tools/env/replace_*.go`）和新函数缺少"对应 pi 哪个文件/函数"的注释，有些注释是英文。

## Web 界面里组件写死的英文

> 2026-11-14 · 来源：按 UI Hub 原型重做 Web 端

- [x] beUI 组件里写死的英文没有翻译：审批卡的 Allow once / Always allow / Deny / Approval required / View details，工具结果的 Completed / Running，活动面板的 Run / Read。UI Hub 的约定是不改组件源码。可选的做法：在 UI Hub 里给这些组件加文案 props（labels），再重新 scaffold；或者在 goPi 里接受英文。
  - 2026-11-14 已解决：直接把组件里的字符串换成中文，只换字符串，清单在 `web/src/components/beui/LOCAL-PATCHES.md`。理由见 [webui-design.md](webui-design.md) 的"打磨：原生控件、滚动条和中英混排"。以后如果 UI Hub 给组件加了文案 props，可以改回不动源码的做法。

## `agent` 的依赖里出现了 `net/http`

> 2026-11-18 · 来源：写第 1 课（包的分层）时用 `go list -deps ./agent` 核对

- [x] ✅ 2026-11-18 已解决（用户说"现在修"）：`ai` 声明自己的 `Header` 接口（只有 `Get`），`http.ParseTime` 换成手写的 `parseHTTPDate`，`ModelListError` 改收普通参数；`agent/deps_test.go` 的 `TestNoHTTPDependency` 守住这条规则。讲解见 [第 1 课 1.1 节](gopi-tour/lesson1-overview.md)，设计理由见 [go-design.md](go-design.md#ai-不依赖-nethttp接口写在使用方)。
