# 还没解决的问题

解决后，把答案移到对应的主题文件里，并在这里标注 ✅ 和指向答案的链接。

## 读完 00-overview 后的自测题

> 2026-11-13 · 来源：阅读 study/00-overview

- [ ] 用户在 agent 执行工具时发了一条消息，插话和追加的处理有什么区别？
- [ ] 为什么 `convertToLlm` 每一轮都要调用一次，而不是在保存消息时就转换好？（提示见 [agent-architecture.md](agent-architecture.md)）
- [ ] 网络在流式输出到一半时断了，最后会得到一条什么样的 AssistantMessage？
- [ ] 如果 ToolResultMessage 没有 `details` 字段，Web UI 要显示 diff 会遇到什么麻烦？

## Go 实现时要做的设计决定

> 2026-11-13 · 来源：阅读 study/00-overview

- [ ] 消息的联合类型在 Go 里怎么表示？用 sealed interface 加按 `type` 字段分发的 `UnmarshalJSON`，还是别的方式？怎么让应用加入自定义角色？
- [ ] 流式接口用 channel 还是 `iter.Seq2`？什么情况下返回 `error`，什么情况下把错误写进消息？

## Web 层

> 2026-11-13 · 来源：设计 Web UI 原型时

- [ ] SSE 的每个 `message_update` 都去掉了完整的 partial 消息以节省带宽。那么浏览器断线重连时，怎么得到当前正在流式输出的消息的完整状态？是发一个快照事件，还是从会话记录里重放？（阶段 4 要解决）

## 模型元数据从哪来

> 2026-11-13 · 来源：决定只适配三种协议、不移植 pi 的模型目录时

- [ ] 不做模型目录后，`contextWindow`、`maxTokens`、单价、是否支持推理/图像输入这些元数据从哪里来？用户在配置文件里写？内置几个常用模型的默认值？还是启动时调用各端点的 `/models` 接口（大多不返回窗口大小和价格）？压缩阈值（阶段 8）和费用统计（阶段 5 的 Inspector）都依赖它。
