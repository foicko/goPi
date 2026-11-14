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
