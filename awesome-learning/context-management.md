# 上下文管理

## 上下文用了多少：最近一次 usage + 之后新增消息的估算

> 2026-11-13 · 来源：设计 Web UI 的上下文统计时，阅读 pi 的 `getContextUsage`

pi 不会每次都完整地数一遍 token，算法是：

```
contextTokens = 最近一条有效 assistant 消息的 usage（input + output + cacheRead + cacheWrite）
              + 这条消息之后新增消息的估算值（字符数 ÷ 4）
```

- usage 是 provider 返回的真实数字，最准确；之后新增的工具结果、用户消息还没有发给模型，只能估算。
- 被中断（aborted）、出错（error）、或者 usage 全为 0 的消息不算"有效"，要跳过。
- 一次回复都还没有时，没有 usage 可用，全部用估算。
- 字符数 ÷ 4 对英文大致准确，对中文会**低估**（中文接近每字 1 token），所以只适合用来估计数量级。

相关：`reference/pi-mono/packages/coding-agent/src/core/agent-session.ts:4418`（`getContextUsage`），`study/08-context-management/compaction.ts` 里的 `estimateContextTokens`、`calculateContextTokens`、`estimateTokens`

## 刚压缩完时，上下文大小是"未知"

> 2026-11-13 · 来源：设计 Web UI 的上下文统计时

压缩以后，最近一次 usage 反映的还是压缩**之前**的大小，已经失效了。pi 的做法是直接返回 `tokens: null`，等压缩之后的第一次回复带回新的 usage 再更新。UI 要能表示"未知"这个状态，不要拿旧数字冒充，也不要显示 0。

## 什么时候自动压缩

> 2026-11-13 · 来源：阅读 study/08-context-management/compaction.md

| 设置 | 默认值 | 作用 |
|---|---|---|
| `reserveTokens` | 16384 | `contextTokens > contextWindow − reserveTokens` 时触发压缩 |
| `keepRecentTokens` | 20000 | 从最新的消息往回累计，保留大约这么多 token，更早的消息由摘要代替 |

`reserveTokens` 只决定什么时候开始压缩；生成摘要的那次请求，会根据模型的输出上限另外调整。

相关：`study/08-context-management/compaction.ts` 的 `DEFAULT_COMPACTION_SETTINGS`、`shouldCompact`

## 上下文由哪些部分组成

> 2026-11-13 · 来源：设计 Web UI 的上下文统计时

系统提示词、工具定义、上下文文件（AGENTS.md / CLAUDE.md）、压缩摘要、用户消息、助手回复、工具结果。在一个跑了很久的编码会话里，**工具结果通常占大头**，原型的演示数据里约占 2/3。这也是 pi 要截断工具输出（`truncate.ts`），并把完整输出存到文件里的原因。

## 换模型会改变上下文百分比

> 2026-11-13 · 来源：测试 Web UI 原型时

同样 140k tokens，在 200k 窗口的模型上是 70%，在 262k 窗口的模型上是 54%。所以百分比必须按**当前模型**的 `contextWindow` 来算，自动压缩阈值也跟着变。
