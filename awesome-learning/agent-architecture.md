# Agent 架构

## agent 核心只做两件事：发出事件、接收命令

> 2026-11-12 · 来源：确定 goPi 改用 Web UI 时的设计讨论

agent 核心（`agent/`）不引用任何 HTTP 或 UI 代码，对外只有两个接口：
- **事件**：agent_start、turn_start、message_*、tool_execution_* ……
- **命令**：prompt、steer、follow-up、abort、approve

CLI 打印模式、JSON 模式、RPC 模式和 Web UI，都只是套在核心外面的**适配器**。pi 的文档里明确写了：

> All interfaces use the same agent and session mechanisms.

这样分层有三个好处：
- 核心不依赖 UI 就能测试（配合假 provider）；
- 接入新界面不需要改核心；
- 事件流可以原样持久化或重放。

相关：`study/00-overview/how-pi-works.md` 第 35–39 行，`study/05-event-protocol/`

## "一轮（turn）"的定义

> 2026-11-13 · 来源：阅读 study/00-overview

一轮 = 一次 assistant 回复 + 执行其中所有的工具调用 + 记录结果。只要还有工具结果或排队消息需要发给模型，就开始下一轮；没有了，这次运行（run）就结束。

```
拼请求（system prompt + active branch + 工具定义 + 模型参数）
  → provider 流式返回 assistant 消息
  → 记录消息 → 执行工具 → 记录工具结果      = 一轮
  → 需要继续？ 是：下一轮　否：结束运行
```

相关：`study/03-agent-loop/agent-loop.ts` 里的 `runLoop`

## 插话（steering）、追加（follow-up）、中断（abort）的区别

> 2026-11-13 · 来源：阅读 study/00-overview

| | 什么时候生效 | 用户的意思 |
|---|---|---|
| 插话 | 当前这一轮的 assistant 回复结束后，马上插进对话 | "等等，换个方向" |
| 追加 | agent 把手头的活全部做完以后 | "做完之后再帮我做这个" |
| 中断 | 立刻停止当前运行，排队中的消息退回输入框 | "停！" |

在 Web 原型里可以体验：运行中按 Enter 是插话，Alt+Enter 是追加，Esc 是中断。

相关：`study/00-overview/how-pi-works.md` 第 13 行，`study/03-agent-loop/types.ts` 里 `getSteeringMessages` / `getFollowUpMessages` 的注释

## 存下来的 ≠ 发给模型的：每一轮都要调用 `convertToLlm`

> 2026-11-13 · 来源：阅读 study/00-overview

会话里存的是 `AgentMessage`（可以包含 bashExecution、custom、压缩摘要等应用自己的消息），模型只认识 user、assistant、toolResult。所以**每一轮发请求之前**，都要把 `AgentMessage[]` 转换成 `Message[]`。

为什么不在保存时就转换好？
- 同一份历史在不同场景下要转成不同的样子：换了模型、压缩以后、`excludeFromContext` 的消息被排除时；
- 原始记录要保留完整信息（比如 `details`），转换时才决定发什么。

相关：`study/03-agent-loop/agent-loop.ts` 里 `streamAssistantResponse` 对 `convertToLlm` 的调用，`study/06-session/messages.ts` 的 `convertToLlm`，`study/00-overview/message-types.md` 第 218、235 行

## 会话是一棵树；压缩不删除数据

> 2026-11-13 · 来源：阅读 study/00-overview

- 每条记录有 `id` 和 `parentId`。从根节点到当前节点的路径叫 active branch，下一次请求用的历史就是这条路径。从历史中某条消息重新开始，会产生一条新分支，旧分支不会被删掉。
- 压缩是在树上插入一条摘要记录，之后的请求用摘要代替更早的消息，原来的记录仍然留在树上。所以**压缩只改变"怎么从树里拼出上下文"，不改变存储本身**。

相关：`study/06-session/session-format.md`，`study/08-context-management/compaction.md`

## SystemMessage 也作为消息记录，按顺序回放得到当前状态

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

pi 比较新的设计：system prompt 的增删改、工具的增减，都作为 `SystemMessage` 记录在历史里，按顺序回放就能得到当前状态。这就是事件溯源的思路。goPi 的第一版可以先把 system prompt 当成请求里的一个字段，到阶段 8 再考虑要不要改。

相关：`study/00-overview/message-types.md` 第 94–107 行

## Agent 自己的状态也是 reduce(事件)

> 2026-11-13 · 来源：给 study/03-agent-loop/agent.ts 加注释时

`Agent.processEvents` 先根据事件更新自己的状态，再把事件转发给订阅者：
- `message_end` 时把消息追加进 `state.messages`。这是对话记录**唯一的写入点**；
- `message_start` / `message_update` 时记录 `streamingMessage`；
- `tool_execution_*` 时维护正在执行的工具集合。

交给循环的是消息数组的拷贝，循环往里追加的东西不会直接改动 state。所以 Agent 的状态和 Web UI 的状态是用同一种方式得到的：都是对同一串事件做 reduce。会话持久化也一样，在 `message_end` 时调用 `appendMessage` 就行。

相关：`study/03-agent-loop/agent.ts` 的 `processEvents`、`createContextSnapshot`

## 并行执行工具：审批串行，执行并发，结果按原顺序

> 2026-11-13 · 来源：给 study/03-agent-loop/agent-loop.ts 加注释时

`executeToolCallsParallel` 的做法：
1. **准备阶段串行**（查找工具、校验参数、`beforeToolCall` 审批）：不会同时弹出好几个审批框；
2. 准备好的调用包成闭包，用 `Promise.all` 并发执行；
3. `tool_execution_end` 按**完成顺序**发出（UI 能尽早显示结果）；toolResult 消息按**模型给出的顺序**追加（历史记录是确定的）；
4. 对同一个文件的写操作，再由 `withFileMutationQueue` 串行化。

Go 版本：准备阶段用普通 for 循环；执行阶段用 `errgroup` 或 `WaitGroup`，结果按下标写进切片。

相关：`study/03-agent-loop/agent-loop.ts` 的 `executeToolCallsParallel`、`prepareToolCall`；`study/04-tools/file-mutation-queue.ts`
