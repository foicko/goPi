# 会话文件格式

> 【中文译本】这是 pi 的 `packages/coding-agent/docs/session-format.md` 的中文翻译。代码块里只翻译了注释，其余未改动。英文原文见 `../../reference/pi-mono/packages/coding-agent/docs/session-format.md`。
> 术语对照：entry = 条目，leaf = 叶子（树上的当前位置），branch = 分支，compaction = 压缩，checkpoint = 检查点。

会话以 JSONL（JSON Lines）文件的形式存储。每一行是一个带 `type` 字段的 JSON 对象。会话条目通过 `id`/`parentId` 字段构成一棵树，这样不用新建文件就能在原地分支。

要以编程方式创建、持久化会话和遍历会话树，见 [`SessionManager` API](sdk.md#sessionmanager-api)。


## 文件位置

```
~/.pi/agent/sessions/--<path>--/<timestamp>_<session-id>.jsonl
```

默认情况下，`<session-id>` 是一个 UUID。调用方可以通过 SDK 或 `--session-id` 提供自定义的 ID。对于 `<path>`，Pi 会去掉开头的路径分隔符，并把 `/`、`\\` 和 `:` 替换成 `-`。

## 删除会话

删除 `~/.pi/agent/sessions/` 下对应的 `.jsonl` 文件即可删除会话。

Pi 也支持在 `/resume` 里交互式地删除会话（选中一个会话，按 `Ctrl+D`，然后确认）。如果可用，pi 会用 `trash` 命令行工具，避免永久删除。

## 会话版本

会话头里有一个 version 字段：

- **版本 1**：线性的条目序列（旧格式，加载时自动迁移）
- **版本 2**：用 `id`/`parentId` 连接的树结构
- **版本 3**：把 `hookMessage` 角色改名为 `custom`（统一为扩展）

已有的会话在加载时会自动迁移到当前版本（v3）。

## 源文件

GitHub 上的源码（[pi](https://github.com/earendil-works/pi)）：
- [`packages/coding-agent/src/core/session-manager.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/session-manager.ts) - 会话条目类型和 SessionManager
- [Message Types](../00-overview/message-types.md) - 共享的消息和内容块参考
- [`packages/coding-agent/src/core/messages.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/messages.ts) - 扩展的消息类型
- [`packages/ai/src/types.ts`](https://github.com/earendil-works/pi/blob/main/packages/ai/src/types.ts) - 基础的消息和内容块类型
- [`packages/agent/src/types.ts`](https://github.com/earendil-works/pi/blob/main/packages/agent/src/types.ts) - 可扩展的 `AgentMessage` 联合类型

如果要在你的项目里查看 TypeScript 定义，去看 `node_modules/@earendil-works/pi-coding-agent/dist/` 和 `node_modules/@earendil-works/pi-ai/dist/`。

## 消息

`message` 条目存放一个 [`AgentMessage`](../00-overview/message-types.md)。消息的内容块、角色、用量和消息时间戳都在 [Message Types](../00-overview/message-types.md) 里定义。

会话条目的时间戳是 ISO 8601 字符串。嵌套在里面的消息时间戳是以毫秒为单位的 Unix 时间戳。

## 条目基类

所有条目（`SessionHeader` 除外）都继承 `SessionEntryBase`：

```typescript
interface SessionEntryBase {
  type: string;
  id: string;           // 通常是 8 个字符的十六进制 ID；也可能退回到完整的 UUID
  parentId: string | null;  // 父条目的 ID（根条目为 null）
  timestamp: string;    // ISO 时间戳
}
```

## 条目类型

### SessionHeader

文件的第一行。只是元数据，不属于树（没有 `id`/`parentId`）。

```json
{"type":"session","version":3,"id":"uuid","timestamp":"2024-12-03T14:00:00.000Z","cwd":"/path/to/project"}
```

对于有父会话的会话（通过 `/fork`、`/clone` 或 `newSession({ parentSession })` 创建）：

```json
{"type":"session","version":3,"id":"uuid","timestamp":"2024-12-03T14:00:00.000Z","cwd":"/path/to/project","parentSession":"/path/to/original/session.jsonl"}
```

### SessionMessageEntry

对话中的一条消息。`message` 字段包含一个 `AgentMessage`。system 消息承载提示词和工具配置：会话的第一次请求会持久化一条包含所有提示词段落和工具声明的 system 消息；之后的变化以 system 消息的形式持久化，它们按名字对 `sections` 打补丁（`null` 表示删除），并列出 `toolsAdded`/`toolsRemoved`。按顺序回放它们，就得到当前的提示词和工具；没有单独的提示词状态条目。

```json
{"type":"message","id":"a0b1c2d3","parentId":null,"timestamp":"2024-12-03T14:00:00.000Z","message":{"role":"system","content":"","sections":{"preamble":"You are an expert coding assistant...","tools":"<tools>\n- read: ...\n</tools>","cwd":"/project"},"toolsAdded":[{"name":"read","description":"...","parameters":{}}],"timestamp":1733234400000}}
{"type":"message","id":"d4e5f6g7","parentId":"c3d4e5f6","timestamp":"2024-12-03T14:04:00.000Z","message":{"role":"system","content":"","sections":{"skills":"<skills>...</skills>"},"toolsRemoved":[{"name":"write"}],"timestamp":1733234640000}}
```

在 system 消息出现之前创建的会话，开头没有 system 消息；第一次请求会把当前的提示词作为一条后来的 system 消息声明出来，回放的方式完全一样。

```json
{"type":"message","id":"a1b2c3d4","parentId":"prev1234","timestamp":"2024-12-03T14:00:01.000Z","message":{"role":"user","content":"Hello","timestamp":1733234401000}}
{"type":"message","id":"b2c3d4e5","parentId":"a1b2c3d4","timestamp":"2024-12-03T14:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"Hi!"}],"api":"anthropic-messages","provider":"anthropic","model":"claude-sonnet-4-5","usage":{...},"stopReason":"stop","timestamp":1733234402000}}
{"type":"message","id":"c3d4e5f6","parentId":"b2c3d4e5","timestamp":"2024-12-03T14:00:03.000Z","message":{"role":"toolResult","toolCallId":"call_123","toolName":"bash","content":[{"type":"text","text":"output"}],"isError":false,"timestamp":1733234403000}}
```

assistant 消息会写明生成它的模型。较新的消息还会记录 `thinkingLevel`，即这次回复请求的 Pi 思考档位。

### ModelChangeEntry

用户在会话中途切换模型时写入。最新的这种条目就是当前选中的模型，它可能是一个[虚拟模型](virtual-models.md)；之后的 assistant 消息会写明实际作答的物理模型。

```json
{"type":"model_change","id":"d4e5f6g7","parentId":"c3d4e5f6","timestamp":"2024-12-03T14:05:00.000Z","provider":"openai","modelId":"gpt-4o"}
```

### ThinkingLevelChangeEntry

用户修改思考/推理档位时写入。

```json
{"type":"thinking_level_change","id":"e5f6g7h8","parentId":"d4e5f6g7","timestamp":"2024-12-03T14:06:00.000Z","thinkingLevel":"high"}
```

### UsageEntry

记录那些归属于某个模型、但不是 assistant 消息、也不参与 LLM 上下文的用量。`kind` 是一个任意的字符串，标明是什么操作；例如缓存预热用的是 `"cache_warm"`。

```json
{"type":"usage","id":"f6g7h8i9","parentId":"e5f6g7h8","timestamp":"2024-12-03T14:08:00.000Z","kind":"cache_warm","provider":"anthropic","model":"claude-sonnet-4-5","usage":{"input":0,"output":0,"cacheRead":50000,"cacheWrite":0,"totalTokens":50000,"cost":{"input":0,"output":0,"cacheRead":0.015,"cacheWrite":0,"total":0.015}}}
```

用量条目计入会话的 token 和费用总计。Pi 在对话树里隐藏它们。消费方遇到未知的 `kind` 值时，应该把它当作普通用量，而不是拒绝。

### CompactionEntry

压缩上下文时创建。存放较早消息的摘要，以及一份完整的 system prompt 和工具的检查点。

```json
{"type":"compaction","id":"f6g7h8i9","parentId":"e5f6g7h8","timestamp":"2024-12-03T14:10:00.000Z","summary":"User discussed X, Y, Z...","firstKeptEntryId":"c3d4e5f6","tokensBefore":50000,"systemMessage":{"role":"system","content":"You are a coding assistant.","toolsAdded":[],"timestamp":1733235000000}}
```

`firstKeptEntryId` 是必填的。它标明压缩条目之前被保留下来的第一个条目。重建上下文时，Pi 用压缩摘要替换掉较早的、已被摘要的条目，并保留从这个条目开始的范围。一个什么都不保留的压缩会在这个字段里存放它自己的 ID，这样前面的条目就都不保留。

可选字段：
- `systemMessage`：压缩边界处回放得到的提示词段落和工具声明；它会成为压缩后上下文开头的 system 消息，保留条目里的 system 消息则被丢掉，以它为准。较旧的会话条目上没有这个字段。
- `usage`：生成摘要时的 LLM 用量；计入会话的 token 和费用总计
- `details`：与实现相关的数据（例如默认实现是 `{ readFiles: string[], modifiedFiles: string[] }`，扩展可以放自定义数据）
- `fromHook`：由扩展生成时为 `true`，由 pi 生成时为 `false`/`undefined`（旧的字段名）

### ContextEditEntry

对之前某一个会产生上下文的条目做的只追加式编辑。它只改变以后的模型上下文；目标条目及其元数据在原始历史、UI、导出和会话统计里都保持不变。

```json
{"type":"context_edit","id":"g6h7i8j9","parentId":"f6g7h8i9","timestamp":"2024-12-03T14:11:00.000Z","targetId":"c3d4e5f6","replacement":null}
```

目标可以是 user、assistant、tool-result 或自定义消息条目。`replacement: null` 表示从模型上下文里去掉目标。非 null 的 `replacement` 只替换目标消息的内容。对 assistant 和 tool-result 条目的字符串替换会被规范化为一个文本块，因为这两种角色要求 content 是数组。如果有多个编辑指向同一个条目，以活动分支上最新的那个为准。编辑是相对于分支的：回到编辑之前的某个位置，目标原来的内容就又会出现在上下文里。

### BranchSummaryEntry

通过 `/tree` 切换分支时创建，带有一份由 LLM 生成的、对离开的那个分支（直到公共祖先为止）的摘要。它保存被放弃路径上的上下文。

```json
{"type":"branch_summary","id":"g7h8i9j0","parentId":"a1b2c3d4","timestamp":"2024-12-03T14:15:00.000Z","fromId":"f6g7h8i9","summary":"Branch explored approach A..."}
```

`parentId` 是新分支从哪个条目继续。`fromId` 是之前的叶子，它所在的被放弃路径就是被摘要的内容。

可选字段：
- `usage`：生成摘要时的 LLM 用量；计入会话的 token 和费用总计
- `details`：默认是文件跟踪数据（`{ readFiles: string[], modifiedFiles: string[] }`），扩展可以放自定义数据
- `fromHook`：由扩展生成时为 `true`，由 pi 生成时为 `false`/`undefined`（旧的字段名）

### CustomEntry

扩展用来持久化状态。**不**参与 LLM 上下文。

```json
{"type":"custom","id":"h8i9j0k1","parentId":"g7h8i9j0","timestamp":"2024-12-03T14:20:00.000Z","customType":"my-extension","data":{"count":42}}
```

用 `customType` 在重新加载时识别你的扩展写入的条目。交互模式可以通过 `pi.registerEntryRenderer(customType, renderer)` 渲染自定义条目，但它们仍然不参与 LLM 上下文。

Pi 把[虚拟模型](virtual-models.md)路由器的状态存成自定义条目，`customType` 为 `pi.virtual-model-state`，`data` 为 `{ provider, modelId, state }`。

### CustomMessageEntry

由扩展注入、**会**参与 LLM 上下文的消息。

```json
{"type":"custom_message","id":"i9j0k1l2","parentId":"h8i9j0k1","timestamp":"2024-12-03T14:25:00.000Z","customType":"my-extension","content":"Injected context...","display":true}
```

字段：
- `content`：字符串或 `(TextContent | ImageContent)[]`（和 UserMessage 一样）
- `display`：`true` = 在 TUI 里用不同的样式显示，`false` = 隐藏
- `details`：可选的、扩展特有的元数据（不发给 LLM）

### LabelEntry

用户在某个条目上设置的书签/标记。

```json
{"type":"label","id":"j0k1l2m3","parentId":"i9j0k1l2","timestamp":"2024-12-03T14:30:00.000Z","targetId":"a1b2c3d4","label":"checkpoint-1"}
```

把 `label` 设为 `undefined` 即可清除标签。

### SessionInfoEntry

会话元数据（例如用户定义的显示名称）。通过 `/name`、`--name` / `-n`，或扩展里的 `pi.setSessionName()` 设置。

```json
{"type":"session_info","id":"k1l2m3n4","parentId":"j0k1l2m3","timestamp":"2024-12-03T14:35:00.000Z","name":"Refactor auth module"}
```

设置了会话名称后，会话选择器（`/resume`）里显示的是这个名称，而不是第一条消息。

## 树结构

条目通常构成一棵树，但导航 API 可以产生多个根：
- 根条目的 `parentId: null`；一开始第一个条目就是根
- 每个非根条目通过 `parentId` 指向它的父条目
- 分支会从一个较早的条目产生新的子条目
- "叶子"（leaf）是树上的当前位置
- 调用 `resetLeaf()` 或 `branchWithSummary(null, ...)` 可以让后面的某个条目成为另一个根

```
[user msg] ─── [assistant] ─── [user msg] ─── [assistant] ─┬─ [user msg] ← current leaf
                                                            │
                                                            └─ [branch_summary] ─── [user msg] ← alternate branch
```

（图中 current leaf = 当前叶子，alternate branch = 另一个分支。）

## 构建上下文

`buildContextEntries()` 从当前叶子走到根，在考虑压缩的前提下得出活动条目列表：

1. 收集路径上的所有条目
2. 如果路径上有一个或多个 `CompactionEntry`，使用最新的那个：
   - 先放入压缩条目
   - 放入从 `firstKeptEntryId` 开始、到压缩条目为止（不含压缩条目）的非 system 条目
   - 放入压缩条目之后的条目
3. 保留选中范围内的非消息条目，以便交互模式渲染它们

然后，`buildSessionProjection()` 对每个选中的目标应用最新的 `context_edit`。它返回模型可见的消息以及它们各自的来源条目。被去掉的目标不产生消息；被替换的目标保留来源条目的角色和元数据，只改变内容。原始的选中条目不会被修改。

`buildSessionContext()` 在这个投影的基础上，产生发给 LLM 的消息列表：

1. 从完整路径中提取当前的模型和思考档位设置
2. 把选中的条目转换成消息：
   - `message` -> 存储的 `AgentMessage`
   - `compaction` -> 完整的 system 检查点，后面跟着 `compactionSummary`
   - `branch_summary` -> `branchSummary`
   - `custom_message` -> `CustomMessage`
   - `context_edit` -> 本身不产生上下文消息
   - `usage` 和 `custom` -> 不产生上下文消息

压缩摘要替换掉 `firstKeptEntryId` 之前的条目。压缩之前的 system 消息被折叠进完整的检查点里，而不是从保留的范围里回放。保留下来的非 system 条目，以及压缩之后的所有条目，仍然对 LLM 可见。

## 解析示例

```typescript
import { readFileSync } from "fs";

const lines = readFileSync("session.jsonl", "utf8").trim().split("\n");

for (const line of lines) {
  const entry = JSON.parse(line);

  switch (entry.type) {
    case "session":
      console.log(`Session v${entry.version ?? 1}: ${entry.id}`);
      break;
    case "message":
      console.log(`[${entry.id}] ${entry.message.role}: ${JSON.stringify(entry.message.content)}`);
      break;
    case "compaction":
      console.log(`[${entry.id}] Compaction: ${entry.tokensBefore} tokens summarized`);
      break;
    case "branch_summary":
      console.log(`[${entry.id}] Branch from ${entry.fromId}`);
      break;
    case "usage":
      console.log(`[${entry.id}] Usage (${entry.kind}): ${entry.usage.totalTokens} tokens`);
      break;
    case "custom":
      console.log(`[${entry.id}] Custom (${entry.customType}): ${JSON.stringify(entry.data)}`);
      break;
    case "custom_message":
      console.log(`[${entry.id}] Extension message (${entry.customType}): ${entry.content}`);
      break;
    case "label":
      console.log(`[${entry.id}] Label "${entry.label}" on ${entry.targetId}`);
      break;
    case "model_change":
      console.log(`[${entry.id}] Model: ${entry.provider}/${entry.modelId}`);
      break;
    case "thinking_level_change":
      console.log(`[${entry.id}] Thinking: ${entry.thinkingLevel}`);
      break;
  }
}
```
