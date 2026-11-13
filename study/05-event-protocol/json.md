# JSON 事件流

> 【中文译本】这是 pi 的 `packages/coding-agent/docs/json.md` 的中文翻译。代码块未改动。英文原文见 `../../reference/pi-mono/packages/coding-agent/docs/json.md`。
> 术语对照：steering = 插话，follow-up = 追加，turn = 轮，run = 一次运行，framing = 分帧。

JSON 模式为一次调用输出结构化的进度信息：

```bash
pi --mode json "Review this repository"
```

Pi 先写一个会话头，接着是会话事件，在给定的提示词都处理完之后退出。RPC 模式输出的会话事件形状相同，但没有会话头，因为它是一个双向的、长期运行的协议。见 [RPC Mode](rpc.md)。

本页是 JSON 模式和 RPC 模式共用事件的权威参考。消息值使用[共享的消息类型](../00-overview/message-types.md)。

## 分帧与进程 I/O

这个流使用严格的 JSONL 分帧。每条记录是一个以 LF（`\n`）结尾的 JSON 对象。只在 LF 处切分记录，并去掉 LF 前面可能有的回车符。Unicode 的行分隔符和段落分隔符在 JSON 字符串内是合法的，不是记录边界。

Node.js 的 `readline` 不适合处理这个流，因为它也会把那些 Unicode 分隔符当成换行。请使用字节流或 UTF-8 流解码器，并在 LF 处切分。

要持续读取 stdout。如果读取方停止消费记录，管道缓冲区满了之后就会让 Pi 卡住。stdout 专用于 JSONL；诊断信息和应用日志都写到 stderr。

## 会话头

JSON 模式的第一条记录是当前的[会话头](../06-session/session-format.md#sessionheader)：

```json
{"type":"session","version":3,"id":"uuid","timestamp":"2024-12-03T14:00:00.000Z","cwd":"/path"}
```

RPC 模式不输出这条记录。要获得它当前的会话 ID 和文件，请使用 [`get_state`](rpc-commands.md#get_state)。

## 事件顺序

一次基本的运行会产生类似这样的记录：

```json
{"type":"agent_start"}
{"type":"turn_start"}
{"type":"message_start","message":{"role":"user","content":"Review this repository","timestamp":1733234401000}}
{"type":"message_end","message":{"role":"user","content":"Review this repository","timestamp":1733234401000}}
{"type":"message_start","message":{"role":"assistant","content":[],"stopReason":"pending","...":"..."}}
{"type":"message_update","usage":{"...":"..."},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Hello"}}
{"type":"message_end","message":{"role":"assistant","...":"..."}}
{"type":"turn_end","message":{"role":"assistant","...":"..."},"toolResults":[]}
{"type":"agent_end","messages":[{"...":"..."}],"willRetry":false}
{"type":"agent_settled","aborted":false}
```

`agent_end` 结束的是一次底层的 agent 运行。自动重试、溢出恢复、压缩后重试、插话或追加的工作都还可能继续。`agent_settled` 表示对于这次会话级别的运行，Pi 已经没有剩下的自动工作了。

## Agent 与轮次事件

| 事件 | 字段 | 含义 |
|---|---|---|
| `agent_start` | 无 | 一次底层 agent 运行开始。 |
| `agent_end` | `messages`, `willRetry` | 这次底层运行结束。`messages` 包含这次运行生成的消息。 |
| `agent_settled` | `aborted` | Pi 不会再通过重试、压缩恢复或排队的消息自动继续。如果运行是因为被中断而结束的，`aborted` 为 `true`。 |
| `turn_start` | 无 | 一个 assistant 轮次开始。 |
| `turn_end` | `message`, `toolResults` | 一次 assistant 回复以及它引出的工具调用都已完成。 |

一轮 = 一次 assistant 回复，加上这次回复产生的所有工具调用和工具结果。

## 消息事件

| 事件 | 字段 | 含义 |
|---|---|---|
| `message_start` | `message` | 一条消息开始。 |
| `message_update` | `usage`, `assistantMessageEvent` | 一条 assistant 消息发出了一个内容块更新。 |
| `message_end` | `message` | 一条消息完成。这是权威的最终消息。 |

### 重建流式消息

线上传输的 `message_update` 记录只带增量。它们省略了 SDK 事件里累积的 `message` 字段，以及每个 `assistantMessageEvent.partial` 快照，这样流的大小保持线性增长。

嵌套的事件是下面之一：

| 类型 | 除 `type` 之外的字段 | 含义 |
|---|---|---|
| `start` | 无 | provider 的流开始；它累积的 `partial` 字段在线上被去掉了。 |
| `text_start` | `contentIndex` | 一个文本块开始。 |
| `text_delta` | `contentIndex`, `delta` | 向这个块追加文本。 |
| `text_end` | `contentIndex`, `content` | 文本块结束，带有权威的内容。 |
| `thinking_start` | `contentIndex` | 一个 thinking 块开始。 |
| `thinking_delta` | `contentIndex`, `delta` | 向这个块追加思考文本。 |
| `thinking_end` | `contentIndex`, `content` | thinking 块结束，带有权威的内容。 |
| `toolcall_start` | `contentIndex`, `id`, `toolName` | 一个工具调用块开始。 |
| `toolcall_delta` | `contentIndex`, `delta` | 追加序列化的参数数据。 |
| `toolcall_end` | `contentIndex`, `toolCall` | 工具调用结束，带有完整的 `ToolCall`。 |
| `done` | `reason`, `message` | provider 的流成功完成。 |
| `error` | `reason`, `error` | provider 的流以错误或中断消息结束。 |

正常的 agent 循环会把 provider 级别的 `start`、`done` 和 `error` 转换成 `message_start` 和 `message_end` 会话事件，而不是作为 `message_update` 发出。不过导出的 `JsonAgentSessionEvent` 变换仍然接受它们，供那些自己构造对应会话事件的调用方使用。

用 `contentIndex` 确定是哪个内容块。为了实时显示，可以缓存 `delta` 字段，但要用 `text_end`、`thinking_end` 或 `toolcall_end` 里完整的内容替换掉自己重建的数据。`message_end.message` 到达时，用它替换整条尚未完成的消息。

顶层的 `usage` 是 provider 为这次 assistant 回复报告的最新累计用量。如果 provider 在流式输出期间不报告用量，它可能一直是零，直到完成。

```json
{"type":"message_update","usage":{"input":100,"output":1,"cacheRead":0,"cacheWrite":0,"totalTokens":101,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Hello "}}
```

## 工具执行事件

| 事件 | 字段 | 含义 |
|---|---|---|
| `tool_execution_start` | `toolCallId`, `toolName`, `args` | 工具开始执行。 |
| `tool_execution_update` | `toolCallId`, `toolName`, `args`, `partialResult` | 工具报告了一个部分结果。 |
| `tool_execution_end` | `toolCallId`, `toolName`, `result`, `isError`, `durationMs` | 工具执行结束。`durationMs` 是工具的 `execute()` 花费的时间，用单调时钟测量；工具没有运行时不存在。 |

用 `toolCallId` 把同一个工具的生命周期对应起来。`partialResult` 是工具给出的最新部分结果。它是替换还是扩展之前的更新，取决于该工具的结果约定。

```json
{"type":"tool_execution_start","toolCallId":"call_abc123","toolName":"bash","args":{"command":"ls -la"}}
{"type":"tool_execution_update","toolCallId":"call_abc123","toolName":"bash","args":{"command":"ls -la"},"partialResult":{"content":[{"type":"text","text":"partial output"}],"details":{}}}
{"type":"tool_execution_end","toolCallId":"call_abc123","toolName":"bash","result":{"content":[{"type":"text","text":"complete output"}],"details":{}},"isError":false}
```

## 队列与状态事件

| 事件 | 字段 | 含义 |
|---|---|---|
| `queue_update` | `steering`, `followUp` | 待处理的插话或追加队列发生了变化。两个字段都包含当前完整的队列。 |
| `entry_appended` | `entry` | 某个扩展通过 `pi.appendEntry()` 追加了一个自定义会话条目。 |
| `session_info_changed` | `name` | 会话的显示名称变了。没有 `name` 表示它被清除了。 |
| `thinking_level_changed` | `level` | 当前的思考档位变了。 |

`entry` 的值是持久化的某种[会话条目类型](../06-session/session-format.md#条目类型)。

## 压缩事件

`compaction_start` 报告压缩为什么开始：

```json
{"type":"compaction_start","reason":"threshold"}
```

`reason` 是 `"manual"`（手动）、`"threshold"`（达到阈值）或 `"overflow"`（溢出）。

压缩成功时，`compaction_end` 包含结果：

```json
{
  "type": "compaction_end",
  "reason": "threshold",
  "result": {
    "summary": "Summary of conversation...",
    "firstKeptEntryId": "abc123",
    "tokensBefore": 150000,
    "estimatedTokensAfter": 32000,
    "usage": {"...": "..."},
    "details": {}
  },
  "aborted": false,
  "willRetry": false
}
```

如果压缩被中断了，就没有 `result`，`aborted` 为 true。如果压缩失败了，就没有 `result`，`aborted` 为 false，`errorMessage` 描述失败原因。溢出恢复成功时，Pi 会在重试提示词之前把 `willRetry` 设为 true。

结果的语义见 [Compaction and Branch Summaries](../08-context-management/compaction.md)。

## 重试事件

assistant 轮次的重试会发出：

```json
{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000,"errorMessage":"529 overloaded"}
{"type":"auto_retry_end","success":true,"attempt":2}
```

最终失败时，`auto_retry_end` 带有 `success: false` 和一个 `finalError` 字符串。

压缩和分支摘要的重试会发出：

```json
{"type":"summarization_retry_scheduled","attempt":1,"maxAttempts":3,"delayMs":2000,"errorMessage":"terminated"}
{"type":"summarization_retry_attempt_start","source":"compaction","reason":"threshold"}
{"type":"summarization_retry_finished"}
```

对于分支摘要，`source` 是 `"branchSummary"`，没有 `reason`。压缩重试的 `reason` 是 `"manual"`、`"threshold"` 或 `"overflow"`。

## 仅 RPC 才有的事件

直接执行的 RPC [`bash`](rpc-commands.md#bash) 命令每输出一段就发出一个 `bash_execution_update`。它可选的 `id` 和命令 ID 相同。最终的命令响应里的输出可能被截断，但这些事件会流式输出全部内容：

```json
{"type":"bash_execution_update","id":"req-1","delta":"total 48\n"}
```

当扩展的处理函数抛出异常时，RPC 还会加一个 `extension_error`：

```json
{"type":"extension_error","extensionPath":"/path/to/extension.ts","event":"tool_call","error":"Error message"}
```

扩展 UI 的记录是一个单独的 RPC 子协议，不属于 `AgentSessionEvent`。见 [RPC Extension UI](rpc-extension-ui.md)。

## TypeScript 类型

SDK 的 `AgentSessionEvent` 包含累积的流式快照，供进程内的消费方使用。JSON 和 RPC 只变换 `message_update`：

```typescript
type WithoutPartial<T> = T extends { partial: unknown } ? Omit<T, "partial"> : T;

type JsonAssistantMessageEvent<T> = T extends { type: "toolcall_start"; partial: unknown }
  ? WithoutPartial<T> & { id: string; toolName: string }
  : WithoutPartial<T>;

type JsonAgentSessionEvent =
  | Exclude<AgentSessionEvent, { type: "message_update" }>
  | {
      type: "message_update";
      usage: Usage;
      assistantMessageEvent: JsonAssistantMessageEvent<AssistantMessageEvent>;
    };
```

请使用 `@earendil-works/pi-coding-agent` 导出的 `JsonAgentSessionEvent` 类型。它的实现在 [`json-event.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/modes/json-event.ts)。

## 示例

打印一次性运行中完成的消息：

```bash
pi --mode json "List files" 2>/dev/null | jq -c 'select(.type == "message_end")'
```
