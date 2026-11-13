# 压缩参考

> 【中文译本】这是 pi 的 `packages/coding-agent/docs/compaction.md` 的中文翻译。代码块里只翻译了 `//` 注释；示意图、摘要模板和 JSON 保持原文（图下附了中文说明）。英文原文见 `../../reference/pi-mono/packages/coding-agent/docs/compaction.md`。
> 术语对照：compaction = 压缩，branch summarization = 分支摘要，cut point = 切分点，kept = 保留，user-message span = user 消息段，leaf = 叶子，context_edit = 上下文编辑。

本参考描述自动压缩、分支摘要、持久化的条目以及扩展钩子。用户层面的使用流程见 [Sessions and Context](../06-session/sessions.md#管理对话上下文)。

**源文件**（[pi](https://github.com/earendil-works/pi)）：
- [`packages/coding-agent/src/core/compaction/compaction.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/compaction.ts) - 自动压缩的逻辑
- [`packages/coding-agent/src/core/compaction/branch-summarization.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/branch-summarization.ts) - 分支摘要
- [`packages/coding-agent/src/core/compaction/utils.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/utils.ts) - 共用的工具函数（文件跟踪、序列化）
- [`packages/coding-agent/src/core/session-manager.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/session-manager.ts) - 条目类型（`CompactionEntry`、`BranchSummaryEntry`）
- [`packages/coding-agent/src/core/extensions/types.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/extensions/types.ts) - 扩展事件类型

如果要在你的项目里查看 TypeScript 定义，去看 `node_modules/@earendil-works/pi-coding-agent/dist/`。

## 概览

Pi 有两种摘要机制：

| 机制 | 触发方式 | 目的 |
|-----------|---------|---------|
| 压缩 | 上下文超过阈值，或 `/compact` | 摘要旧消息，腾出上下文空间 |
| 分支摘要 | 用 `/tree` 导航 | 切换分支时保留上下文 |

两者使用的结构化格式非常接近，并且都会累积地跟踪文件操作。摘要请求会关闭提示词缓存的写入，因为这些一次性的提示词不太可能被复用。

## 压缩

### 什么时候触发

满足下面的条件时触发自动压缩：

```
contextTokens > contextWindow - reserveTokens
```

默认情况下，`reserveTokens` 是 16384 个 token（可以在 `~/.pi/agent/settings.json` 或 `<project-dir>/.pi/settings.json` 里配置）。它只决定什么时候开始压缩。摘要请求使用模型的输出上限，必要时会调小，让输入和输出都能放进上下文窗口。

在一次多轮的 agent 运行中，Pi 在工具执行完、结果追加进去之后，开始下一次 assistant 回复之前，检查规范的投影上下文。如果超过了阈值，Pi 就在 `prepareNextTurn` 期间压缩，然后在 `turn_start` 之前执行原有的补漏式插话轮询。如果刚完成的那批工具让这次运行终止了，并且没有排队的消息需要再回复一次，就跳过这个轮次之间的检查。Pi 还会在新的用户提示词之前检查一次，并在底层运行结束后做最后一次溢出恢复。

provider 的上下文溢出错误，或者过早出现的最终 `stopReason: "length"`，可以触发一次"压缩后重试"的恢复。带有工具调用的 length 回复会保留它们合成的失败工具结果，并遵循普通的工具/队列调度，而不是强制结束这次运行。

也可以用 `/compact [instructions]` 手动触发，可选的说明会让摘要侧重某些内容。

### 怎么工作

1. **找切分点**：从定稿的会话投影往回走，累加估算的 token 数，直到达到 `keepRecentTokens`（默认 20k，可以在 `~/.pi/agent/settings.json` 或 `<project-dir>/.pi/settings.json` 里配置）
2. **提取消息**：收集从上一次保留边界（或会话开头）到切分点之间的投影消息
3. **生成摘要**：调用 LLM，用结构化格式生成摘要；如果有上一次的摘要，就作为迭代的上下文一起传入
4. **追加条目**：保存带有摘要和 `firstKeptEntryId` 的 `CompactionEntry`
5. **重建上下文**：会话为下一次请求重建上下文，内容是摘要 + 从 `firstKeptEntryId` 开始的消息

```
Before compaction:

  entry:  0     1     2     3      4     5     6      7      8     9
        ┌─────┬─────┬─────┬──────┬─────┬─────┬──────┬──────┬─────┬─────┐
        │ hdr │ usr │ ass │ tool │ usr │ ass │ tool │ tool │ ass │ tool│
        └─────┴─────┴─────┴──────┴─────┴─────┴──────┴──────┴─────┴─────┘
                └────────┬───────┘ └──────────────┬──────────────┘
               messagesToSummarize            kept messages
                                   ↑
                          firstKeptEntryId (entry 4)

After compaction (new entry appended):

  entry:  0     1     2     3      4     5     6      7      8     9     10
        ┌─────┬─────┬─────┬──────┬─────┬─────┬──────┬──────┬─────┬─────┬─────┐
        │ hdr │ usr │ ass │ tool │ usr │ ass │ tool │ tool │ ass │ tool│ cmp │
        └─────┴─────┴─────┴──────┴─────┴─────┴──────┴──────┴─────┴─────┴─────┘
               └──────────┬──────┘ └──────────────────────┬───────────────────┘
                 not sent to LLM                    sent to LLM
                                                         ↑
                                              starts from firstKeptEntryId

What the LLM sees:

  ┌────────┬─────────┬─────┬─────┬──────┬──────┬─────┬──────┐
  │ system │ summary │ usr │ ass │ tool │ tool │ ass │ tool │
  └────────┴─────────┴─────┴─────┴──────┴──────┴─────┴──────┘
       ↑         ↑      └─────────────────┬────────────────┘
    prompt   from cmp          messages from firstKeptEntryId
```

（图解：压缩前，条目 1–3 是要摘要的消息（messagesToSummarize），从条目 4（firstKeptEntryId）开始的是保留的消息。压缩后在末尾追加了压缩条目 10（cmp），条目 1–3 不再发给 LLM，从 firstKeptEntryId 开始的条目继续发送。LLM 最终看到的是：system 提示词、来自 cmp 的摘要，以及从 firstKeptEntryId 开始的消息。）

反复压缩时，被摘要的范围从上一次压缩的保留边界（`firstKeptEntryId`）开始，而不是从那个压缩条目本身开始；如果在路径上找不到那个被保留的条目，就退回到上一次压缩条目之后的那个条目。一个什么都不保留的压缩会把它自己的 ID 记为 `firstKeptEntryId`；再次压缩时从这个条目之后开始。这样，在上一次压缩中幸存下来的消息，也会被纳入下一次摘要里。Pi 还会在写入新的 `CompactionEntry` 之前，根据重建后、应用了上下文编辑的会话投影重新计算 `tokensBefore`，让这个 token 数反映实际被替换掉的压缩前上下文。被去掉的原始条目仍然保存着，但不影响切分点的选择、摘要、检查点或 token 估算。

### 溢出与 length 恢复的顺序

恢复过程保持原有的生命周期和队列顺序。已完成的那次尝试对 `turn_end` 和 `agent_end` 仍然可见；运行结束后的恢复会先修复持久化的模型上下文，再发起全新的重试：

```text
persist final assistant response
→ extension/public turn_end
→ extension/public agent_end
→ append context_edit omissions for the selected attempt
→ for overflow/length: run session_before_compact and append compaction on success
→ start the retry as a fresh run
```

（依次是：持久化最终的 assistant 回复 → 扩展/公开的 turn_end → 扩展/公开的 agent_end → 为选中的那次尝试追加"去掉"类型的 context_edit → 对于溢出/length：运行 session_before_compact，成功后追加压缩条目 → 以一次全新的运行开始重试。）

如果恢复用的压缩失败或被取消，Pi 保留那些"去掉"的编辑，不追加压缩条目，也不安排内部重试。已有的排队工作仍然按普通的插话和追加规则处理。`agent_before_settle` 看到的是恢复处理之后修复过的投影。原始的对话历史、导出、计费总计和历史搜索类扩展仍然能查看被去掉的那次尝试。

### 被切开的 user 消息段

一个 user 消息段从一条 user 消息开始，包含直到下一条 user 消息之前的所有轮次。通常，压缩在 user 消息段的边界处切分。

当一个 user 消息段本身就超过了 `keepRecentTokens` 时，切分点会落在这个段内的某条 assistant 消息上。这就是被切开的 user 消息段：

```
Split user-message span (one span exceeds budget):

  entry:  0     1     2      3     4      5      6     7      8
        ┌─────┬─────┬─────┬──────┬─────┬──────┬──────┬─────┬──────┐
        │ hdr │ usr │ ass │ tool │ ass │ tool │ tool │ ass │ tool │
        └─────┴─────┴─────┴──────┴─────┴──────┴──────┴─────┴──────┘
                ↑                                     ↑
         turnStartIndex = 1                  firstKeptEntryId = 7
                │                                     │
                └──── turnPrefixMessages (1-6) ───────┘
                                                      └── kept (7-8)

  isSplitTurn = true
  messagesToSummarize = []  (no earlier user-message spans)
  turnPrefixMessages = [usr, ass, tool, ass, tool, tool]
```

（图解：整个会话只有一个 user 消息段（从条目 1 开始），它超出了预算。切分点落在条目 7 的 assistant 消息上：条目 1–6 是这个段的前缀（turnPrefixMessages），条目 7–8 被保留。因为前面没有更早的 user 消息段，messagesToSummarize 为空。）

对于被切开的 user 消息段，Pi 生成两份摘要再合并：
1. **历史摘要**：之前的上下文（如果有）
2. **user 消息段前缀摘要**：被切开的 user 消息段的前半部分

### 切分点规则

合法的切分点有：
- user 消息
- assistant 消息
- BashExecution 消息
- 自定义消息（custom_message、branch_summary）

永远不在工具结果处切分（工具结果必须和它的工具调用待在一起）。

只有当某个对上下文不可见的后缀里包含一次被去掉的 assistant 尝试、并且没有未被去掉的会产生上下文的条目时，准备阶段才会把保留边界推进到这个后缀里。恢复时追加的 `context_edit`"去掉"编辑满足这条规则；本身就对上下文不可见的元数据可以和它们共存。仅有元数据、或者新追加的自定义消息，都不会移动切分点。如果有替换编辑影响了候选输入或被摘要的前缀，也会阻止推进，因为被去掉的那次 assistant 回答的是编辑前的输入；而对最终会被去掉的后缀条目所做的替换仍然是安全的。这样，一个超出预算、经过恢复的输入可以被摘要，同时保留那些让被放弃的尝试保持"去掉"状态的编辑，而且这些记账性质的操作不会改变新的模型输入是否被原样保留。

### CompactionEntry 的结构

定义在 [`session-manager.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/session-manager.ts) 里：

```typescript
interface CompactionEntry<T = unknown> {
  type: "compaction";
  id: string;
  parentId: string | null;
  timestamp: string;
  summary: string;
  firstKeptEntryId: string;
  tokensBefore: number;
  usage?: Usage;       // 生成摘要时的 LLM 用量
  fromHook?: boolean;  // 由扩展提供时为 true（旧的字段名）
  details?: T;         // 与实现相关的数据
}

// 默认的压缩用这个作为 details（来自 compaction.ts）：
interface CompactionDetails {
  readFiles: string[];
  modifiedFiles: string[];
}
```

扩展可以在 `details` 里存放任何可 JSON 序列化的数据。默认的压缩会跟踪文件操作，但扩展的自定义实现可以使用自己的结构。自动生成的摘要和扩展提供的摘要，在有 LLM `usage` 时都会存下来，这样会话总计里就包含了摘要的开销。

实现见 [`prepareCompaction()`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/compaction.ts) 和 [`compact()`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/compaction.ts)。如果要直接以编程方式生成摘要，`generateSummary()` 返回摘要文本，`generateSummaryWithUsage()` 返回 `{ text, usage }`。

## 分支摘要

### 什么时候触发

当你用 `/tree` 导航到另一个分支时，Pi 会提议为你离开的工作生成摘要。这会把离开的那个分支的上下文注入到新分支里。

### 怎么工作

1. **找公共祖先**：新旧两个位置共有的最深节点
2. **收集条目**：从旧的叶子往回走到公共祖先
3. **按预算准备**：在 token 预算内纳入消息（从最新的开始）
4. **生成摘要**：用结构化格式调用 LLM
5. **追加条目**：在导航到的位置保存 `BranchSummaryEntry`

```
Tree before navigation:

         ┌─ B ─ C ─ D (old leaf, being abandoned)
    A ───┤
         └─ E ─ F (target)

Common ancestor: A
Entries to summarize: B, C, D

After navigation with summary:

         ┌─ B ─ C ─ D
    A ───┤
         └─ E ─ F ─ [summary of B,C,D] (new leaf)
```

（图解：导航前，D 是旧的叶子（将被放弃），F 是目标。公共祖先是 A，要摘要的条目是 B、C、D。带摘要导航之后，F 后面接上一个"B、C、D 的摘要"条目，它成为新的叶子。）

### 累积的文件跟踪

默认的压缩和分支摘要都会累积地跟踪文件。两者都从被摘要消息里的工具调用中提取文件操作。压缩还会继承上一次由 Pi 生成的压缩里的文件列表。分支摘要会继承它所摘要的条目中、由 Pi 生成的分支摘要里的文件列表。

因此，文件跟踪会在多次默认压缩和嵌套的默认分支摘要之间不断累积。对于 `fromHook` 字段为 `true` 的、由扩展生成的摘要，Pi 不会自动继承它们的文件列表；扩展自己管理自己的 `details` 格式。

### BranchSummaryEntry 的结构

定义在 [`session-manager.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/session-manager.ts) 里：

```typescript
interface BranchSummaryEntry<T = unknown> {
  type: "branch_summary";
  id: string;
  parentId: string | null;
  timestamp: string;
  summary: string;
  fromId: string;      // 从哪个条目导航过来
  usage?: Usage;       // 生成摘要时的 LLM 用量
  fromHook?: boolean;  // 由扩展提供时为 true（旧的字段名）
  details?: T;         // 与实现相关的数据
}

// 默认的分支摘要用这个作为 details（来自 branch-summarization.ts）：
interface BranchSummaryDetails {
  readFiles: string[];
  modifiedFiles: string[];
}
```

和压缩一样，扩展可以在 `details` 里存放自定义数据。

实现见 [`collectEntriesForBranchSummary()`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/branch-summarization.ts)、[`prepareBranchEntries()`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/branch-summarization.ts) 和 [`generateBranchSummary()`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/branch-summarization.ts)。

## 摘要格式

两种格式都包含 Goal（目标）、Constraints & Preferences（约束与偏好）、Progress（进展）、Key Decisions（关键决定）和 Next Steps（下一步）。压缩摘要还包含 Critical Context（关键上下文）。分支摘要到 Next Steps 就结束了。在相关时，Pi 会在两种格式后面附上文件列表。

压缩摘要使用这个格式（这是发给模型的模板，保持英文原文）：

```markdown
## Goal
[What the user is trying to accomplish]

## Constraints & Preferences
- [Requirements mentioned by user]

## Progress
### Done
- [x] [Completed tasks]

### In Progress
- [ ] [Current work]

### Blocked
- [Issues, if any]

## Key Decisions
- **[Decision]**: [Rationale]

## Next Steps
1. [What should happen next]

## Critical Context
- [Data needed to continue]

<read-files>
path/to/file1.ts
path/to/file2.ts
</read-files>

<modified-files>
path/to/changed.ts
</modified-files>
```

### 消息序列化

摘要之前，消息会通过 [`serializeConversation()`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/compaction/utils.ts) 序列化成文本：

```
[User]: What they said
[Assistant]: Response text
[Assistant tool calls]: read(path="foo.ts"); edit(path="bar.ts", ...)
[Tool result]: Output from tool
```

这样可以防止模型把它当成一段要接着往下聊的对话。

thinking 块会被省略。provider 返回的是真实推理过程的摘要，而且回放的 thinking 往往并不在模型实际的上下文里，所以把它包含进来，可能会让摘要请求比它要摘要的上下文还大。

序列化时，工具结果会被截断到 2000 个字符。超出的部分会被替换成一个标记，说明截掉了多少字符。这让摘要请求保持在合理的 token 预算内，因为工具结果（尤其是 `read` 和 `bash` 的结果）通常是上下文里占比最大的部分。

## 通过扩展自定义摘要

扩展可以拦截并自定义压缩和分支摘要。事件类型的定义见 [`extensions/types.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/extensions/types.ts)。

### session_before_compact

在自动压缩或 `/compact` 之前触发。可以取消，或者提供自定义的摘要。见类型文件里的 `SessionBeforeCompactEvent` 和 `CompactionPreparation`。

```typescript
pi.on("session_before_compact", async (event, ctx) => {
  const { preparation, branchEntries, customInstructions, reason, willRetry, signal } = event;

  // preparation.messagesToSummarize - 要摘要的消息
  // preparation.turnPrefixMessages - user 消息段的前缀（如果 isSplitTurn）
  // preparation.previousSummary - 上一次的压缩摘要
  // preparation.fileOps - 提取出的文件操作
  // preparation.tokensBefore - 压缩前的上下文 token 数
  // preparation.firstKeptEntryId - 保留的消息从哪里开始
  // preparation.settings - 应用模型级覆盖之后实际生效的设置

  // branchEntries - 当前分支上的所有条目（用于自定义状态）
  // reason - "manual"（/compact）、"threshold" 或 "overflow"
  // willRetry - 被中断的轮次是否会在压缩后重试（溢出恢复）
  // signal - AbortSignal（传给 LLM 调用）

  // 取消：
  return { cancel: true };

  // 自定义摘要：
  return {
    compaction: {
      summary: "Your summary...",
      firstKeptEntryId: preparation.firstKeptEntryId,
      tokensBefore: preparation.tokensBefore,
      // usage: summaryResponse.usage, // 可选；会计入会话总计
      details: { /* custom data */ },
    }
  };
});
```

#### 把消息转换成文本

要用你自己的模型生成摘要，先用 `serializeConversation` 把消息转换成文本：

```typescript
import { convertToLlm, serializeConversation } from "@earendil-works/pi-coding-agent";

pi.on("session_before_compact", async (event, ctx) => {
  const { preparation } = event;
  
  // 把 AgentMessage[] 转换成 Message[]，再序列化成文本
  const conversationText = serializeConversation(
    convertToLlm(preparation.messagesToSummarize)
  );
  // 返回：
  // [User]: message text
  // [Assistant]: response text
  // [Assistant tool calls]: read(path="..."); bash(command="...")
  // [Tool result]: output text

  // 然后发给你的模型做摘要
  const { summary, usage } = await myModel.summarize(conversationText);
  
  return {
    compaction: {
      summary,
      firstKeptEntryId: preparation.firstKeptEntryId,
      tokensBefore: preparation.tokensBefore,
      usage,
    }
  };
});
```

使用另一个模型的完整示例见 [custom-compaction.ts](../examples/extensions/custom-compaction.ts)。

### session_compact_failed

在手动或自动压缩失败、或被中断时触发。对那些需要把 `session_before_compact` 的尝试和最终结果配对起来的遥测扩展很有用。

```typescript
pi.on("session_compact_failed", async (event, ctx) => {
  const { reason, errorMessage, aborted, willRetry, fromExtension } = event;
  // reason - "manual"（/compact）、"threshold" 或 "overflow"
  // errorMessage - 非中断类的失败时才有
  // aborted - 压缩被取消/中断时为 true
  // willRetry - 被中断的轮次本来是否会在压缩后重试
  // fromExtension - 是否正在使用扩展提供的压缩内容
});
```

### session_before_tree

在 `/tree` 导航之前触发。无论用户是否选择生成摘要，都会触发。可以取消导航，或者提供自定义的摘要。

```typescript
pi.on("session_before_tree", async (event, ctx) => {
  const { preparation, signal } = event;

  // preparation.targetId - 要导航到哪里
  // preparation.oldLeafId - 当前位置（将被放弃）
  // preparation.commonAncestorId - 公共祖先
  // preparation.entriesToSummarize - 将被摘要的条目
  // preparation.userWantsSummary - 用户是否选择了生成摘要

  // 完全取消导航：
  return { cancel: true };

  // 提供自定义摘要（只在 userWantsSummary 为 true 时使用）：
  if (preparation.userWantsSummary) {
    return {
      summary: {
        summary: "Your summary...",
        // usage: summaryResponse.usage, // 可选；会计入会话总计
        details: { /* custom data */ },
      }
    };
  }
});
```

见类型文件里的 `SessionBeforeTreeEvent` 和 `TreePreparation`。

## 设置

在 `~/.pi/agent/settings.json` 或 `<project-dir>/.pi/settings.json` 里配置压缩：

```json
{
  "compaction": {
    "enabled": true,
    "reserveTokens": 16384,
    "keepRecentTokens": 20000
  }
}
```

| 设置 | 默认值 | 说明 |
|---------|---------|-------------|
| `enabled` | `true` | 启用自动压缩 |
| `reserveTokens` | `16384` | 空闲的上下文 token 少于这个值时开始自动压缩 |
| `keepRecentTokens` | `20000` | 保留（不摘要）的最近 token 数 |

用 `"enabled": false` 关闭自动压缩。仍然可以用 `/compact` 手动压缩。

### 按模型覆盖

用 `compaction.modelOverrides` 为不同的模型调整 token 预算：

```json
{
  "compaction": {
    "reserveTokens": 16384,
    "keepRecentTokens": 20000,
    "modelOverrides": {
      "some-provider/big-model": {
        "reserveTokens": 400000
      }
    }
  }
}
```

对于上下文窗口为 1M 的模型，这个覆盖会在超过 600K token 时触发压缩，保留的最近 token 数仍然是普通的 20000。其他模型保持普通的 16384 token 预留。

键是精确的、区分大小写的 `provider/modelId` 值，包括模型 ID 里的斜杠。`reserveTokens` 和 `keepRecentTokens` 各自独立地按"模型覆盖 → 普通设置 → 内置默认值"的顺序回退。值必须是非负的安全整数。匹配到的模型覆盖里有无效值时，读取时会报错；只有省略的字段才会回退到普通设置。模型覆盖的条目必须是对象。普通的 token 设置无效时，即使当前模型有有效的覆盖，读取时也会报错。只有省略的普通值才使用内置默认值。`enabled` 始终是全局的，不能按模型设置。

这些解析后的值用于手动压缩、所有自动的阈值检查、溢出恢复，以及扩展可见的 `preparation.settings`。切换模型会影响之后的检查和压缩，而不会改变普通设置。已经在进行中的压缩使用为那次操作记录下来的模型和设置。分支摘要的设置不受影响。

覆盖在全局设置和项目设置里都有效。两个文件在查找之前会递归合并，所以全局的、针对某个模型的值会胜过项目级的通用值；项目要改它，必须覆盖那个模型的条目。详见 [Settings](settings.md#per-model-compaction-overrides)。
