# pi 源码带读

> **已暂停**（2026-11-14）：用户想直接学 Go 版，后续改为 [gopi-tour.md](gopi-tour.md)。这里的 1–6 课讲的是 pi 的设计，仍然可以对照着读。

按 [pi-codebase-map.md](pi-codebase-map.md) 的"阶段 2 的阅读顺序"一课一课读 `study/` 里的 pi 源码。**重点是 pi 自己怎么实现**（2026-11-13 用户明确：学 pi 的做法和代码是主线，goPi 怎么写是次要的）。每课一个文件，放在 [pi-source-tour/](pi-source-tour/)（2026-11-13 用户要求拆开）。每课：读什么 → 图 → 关键代码逐段讲解（做了什么、为什么这么写、保护了哪个不变量或边界情况）→ 先跳过什么 → 简短的"对应 goPi" → 检验问题。

对话里画的图导出成独立的 SVG 放在 [images/](images/)（内联样式，跟随系统的浅色/深色模式），由 [images/gen_svg.py](images/gen_svg.py) 从对话里的图生成。代码摘录来自 `study/`（和 pi 原文逐字节相同；`…` 表示省略，为了紧凑，有些摘录合并了几行或省略了次要参数，以 `study/` 原文为准），引用位置用函数名。

| 课 | 内容 | 状态 |
|---|---|---|
| 1 | [`agent-loop.ts` 的入口、事件流和 `runLoop` 的两层循环](pi-source-tour/lesson1-agent-loop.md) | ✅ 2026-11-13 |
| 2 | [`streamAssistantResponse`：消息变换、partial 消息、ai 事件变 agent 事件](pi-source-tour/lesson2-stream-assistant-response.md) | ✅ 2026-11-13 |
| 3 | [工具执行链：`executeToolCalls` → `prepareToolCall` → 执行 → `finalize`，串行与并行](pi-source-tour/lesson3-tool-execution.md) | ✅ 2026-11-13 |
| 4 | [出错、截断和中断：每条失败路径上发了哪些事件，`transformMessages` 怎样收尾](pi-source-tour/lesson4-errors-and-abort.md) | ✅ 2026-11-13 |
| 5 | [四个工具：read / write / edit / bash，以及 truncate 和按文件排队](pi-source-tour/lesson5-tools.md) | ✅ 2026-11-13 |
| 6 | [`agent.ts`：有状态的外壳，steering / follow-up 队列，轮次之间的钩子](pi-source-tour/lesson6-agent-class.md) | ✅ 2026-11-13 |
