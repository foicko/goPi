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

## goPi 的实现：压缩在哪几个时刻检查

> 2026-11-14 · 来源：实现阶段 5（对应 pi 的 agent-session.ts `_checkCompaction`、`_runAutoCompaction`）

| 时刻 | 函数 | 条件 | 做什么 |
|---|---|---|---|
| 发 prompt 之前 | `checkBeforePrompt` | 估算值超过阈值 | 先压缩（`threshold`），再发消息 |
| 运行结束后，最后一条回复是"上下文超长"错误，或者因 `length` 停下而且可以恢复 | `checkCompaction` | 还没为这次超长尝试过（`overflowRecoveryAttempted`） | 压缩（`overflow`），`willRetry: true`，去掉那条失败的回复后重跑一次 |
| 运行结束后，正常结束但超过阈值 | `checkCompaction` | — | 压缩（`threshold`），不重跑 |
| 用户点"压缩" | `Compact` | 有可以压缩的消息、上次之后有新消息 | 压缩（`manual`），否则报 `Nothing to compact` / `Already compacted` |

几个容易漏的点：

- **只信压缩之后的 usage**。`EstimateSessionContextTokens` 找最后一条有效 assistant 消息时，只看最近一次压缩之后的；压缩之前那条的 usage 反映的是压缩前的大小（见上面"刚压缩完时，上下文大小是未知"）。
- **超长重跑只试一次**。重跑之后还是超长，就不再压缩，错误留给用户，避免"压缩 → 重跑 → 超长 → 压缩"的死循环。收到一条正常结束（不是 error / length）的回复时才清掉这个标记。
- **重跑之前要去掉失败的回复**。不去掉的话上下文最后一条是 assistant 消息，`Continue` 会拒绝（没有可以回答的东西）。`compactWith` 在 `willRetry` 时把末尾的出错 / `length` 回复剪掉；文件里仍然保留。
- **超长错误不走自动重试**。`isRetryableError` 排除了 `ai.IsContextOverflow`：超长再等几秒重试也还是超长，应该压缩。
- **演示模式要用很小的窗口才看得到**。上下文的大头是 system prompt 和工具定义，压缩缩小不了它们；演示对话很短，所以 `-demo` 把窗口设成 16000、保留 300 token。

相关：[coding/agent_session_context.go](../coding/agent_session_context.go)、[coding/compaction/compaction.go](../coding/compaction/compaction.go)、[ai/overflow.go](../ai/overflow.go)

## goPi 的实现：切点、拆开的回合、文件清单

> 2026-11-14 · 来源：移植 pi 的 compaction.ts `findCutPoint`、`prepareCompaction`

- **切点不能落在 toolResult 上**：tool_use 和 tool_result 必须一起留下或一起被总结，否则留下来的上下文里有孤立的 tool_result，请求会 400。`FindCutPoint` 从最新的消息往回累计 token，到 `keepRecentTokens` 时往前找最近一个合法的切点（user、assistant 或其他非 toolResult 消息）。
- **拆开的回合**：切点落在一个回合中间（切点是 assistant 消息，回合的 user 消息在切点之前），这个回合的前半段要单独总结一次（turn prefix summary），和历史摘要拼在一起，否则模型不知道后半段在回答什么。
- **增量摘要**：已经有摘要时用 "update" 提示词，把上次的摘要和新被总结的消息一起交给模型更新，而不是从头总结；读过 / 改过的文件清单也从上次的 `details` 继承，摘要末尾附上 `<read-files>` / `<modified-files>`。
- **序列化**：被总结的消息先变成纯文本（`[User]:`、`[Assistant]:`、`[Assistant tool calls]:`、`[Tool result]:`），工具结果截到 2000 字符，思考块不要。这样摘要请求本身不会因为太长而失败，也不需要带工具定义。

## goPi 和 pi 的差别：摘要用 user 消息表示

> 2026-11-14 · 来源：实现阶段 5

pi 在 agent 层有自定义消息角色 `compactionSummary`，在 `convertToLlm` 时才变成 user 消息。goPi 的 `ai.Message` 是密封接口，加新角色要改 `ai`、provider 和前端，所以直接把摘要存成一条带固定前缀的 `ai.UserMessage`（前缀和后缀就是 pi 的 `COMPACTION_SUMMARY_PREFIX` / `SUFFIX`），发给模型的内容和 pi 完全一样。需要认出它的地方（`session.SummaryOf`、前端的 `summaryOf`）按前缀判断，界面上显示成"之前的对话已压缩成摘要"的提示。会话文件里仍然是 pi 格式的 `compaction` 条目，pi 能读。

## 分支：只移动叶子指针

> 2026-11-14 · 来源：实现阶段 5（对应 pi 的 `navigateTree` 的简化版）

"重新编辑"某条用户消息 = 把会话树的叶子移到这条消息的父节点（没有父节点就 `ResetLeaf`），然后 `SetMessages(BuildSessionContext())`，把这条消息的文字放回输入框。原来那条路线还在文件里（只追加），只是不在当前路径上了；之后发的消息挂在新的叶子下面，形成分叉。界面靠一个 `session_loaded` 重建视图。如果被放弃的路线上有压缩，它也跟着不见了：压缩条目是路径上的一个节点。

没有移植：pi 分支时可以给被放弃的路线写一段 `branch_summary`；也没有浏览整棵树、切回旧分支的界面。

## 坑：时过时不过的压缩测试——"静默超长"和同一毫秒

> 2026-11-14 · 来源：全部阶段做完后用 `-race` 跑测试时，`TestAgentSessionOverflowCompactsAndRetries` 偶尔失败

现象：模型报"上下文超长"→ 压缩 → 重跑成功之后，偶尔又多出一次 `reason: overflow`、`willRetry: false` 的压缩。

原因有两层：
1. **"超长"不只看错误信息**。`ai.IsContextOverflow`（pi 的 `isContextOverflow`）对正常结束的回复也会判断：`usage.input + cacheRead > contextWindow` 就算"静默超长"（有的服务端不报错，而是悄悄截断）。测试把窗口设成 600，而 faux 估算的重跑请求有一千多 token，所以重跑得到的正常回复也被判成超长。
2. **同一毫秒**。`checkCompaction` 跳过"比最近一次压缩还旧"的回复（时间戳 ≤ 压缩条目的时间戳），这是为了不拿压缩前的 usage 再触发一次压缩。机器快的时候，重跑的回复和压缩条目落在同一毫秒，回复被当成"旧的"跳过，测试就通过了；慢一点（`-race` 会让程序变慢）就不跳过，多压缩一次。

修法：这个测试只想测"错误信息说超长"这条路，就把窗口放大到不会触发静默超长。教训：测试里的阈值离实际数值太近，加上毫秒级时间戳的比较，就会出现取决于运行速度的结果；`-count=100` 和 `-race` 能把这种问题逼出来。

相关：[coding/agent_session_context_test.go](../coding/agent_session_context_test.go)、[ai/overflow.go](../ai/overflow.go)

## "用量"是累计消耗，不是上下文占用

> 2026-11-15 · 来源：用户问 Inspector 的"用量"页显示的是已消耗 token 还是上下文占用，并要求加上上下文窗口的显示

"用量"页原来只有**累计消耗**：把每条 assistant 消息的 `usage`（input / cacheRead / cacheWrite / output）加起来。每次请求都会把整个上下文重新发一遍，所以累计输入会远大于上下文：演示模式里一轮两次请求，累计输入 19.4k，上下文只有 10.0k。累计数回答"花了多少"，上下文回答"下一次请求要发多少、离窗口还有多远"。

现在用量页顶部加了"上下文窗口"一栏（`ContextMeter`，[web/src/components/Inspector.tsx](../web/src/components/Inspector.tsx)）：
- 数字来自 `GET /api/sessions/{id}/stats` 的 `contextTokens` / `contextWindow`，即 `compaction.EstimateSessionContextTokens`（pi 的 `estimateProjectedContextTokens`）：最近一次可信的 assistant usage，加上它之后的消息按 字符数/4 估计。和自动压缩判断阈值用的是**同一个数**，所以这条进度条越过竖线，下一次发消息前就会压缩。
- 竖线是自动压缩阈值 `contextWindow - reserveTokens`（`compaction.ShouldCompact`）。为了画它，`protocol.SessionStats` 加了 `reserveTokens`（goPi 增加的字段，pi 的 SessionStats 没有）。
- 刷新时机：事件流里每来一个 `message_end` / `compaction_end` / `session_loaded` / `agent_settled`，或者换了模型（窗口跟着变），就重新取一次统计。
