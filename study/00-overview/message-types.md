# 消息类型

> 【中文译本】这是 pi 的 `packages/coding-agent/docs/message-types.md` 的中文翻译。代码块未改动。英文原文见 `../../reference/pi-mono/packages/coding-agent/docs/message-types.md`。

Pi 在 SDK 状态、生命周期事件、RPC 响应和持久化的会话消息条目里使用的都是 `AgentMessage` 值。本页定义这些共用的消息及其内容块。

消息的时间戳是以毫秒为单位的 Unix 时间戳。它们和[会话条目](../06-session/session-format.md#条目基类)上的 ISO 8601 时间戳不同。

源码定义：

- [`packages/ai/src/types.ts`](https://github.com/earendil-works/pi/blob/main/packages/ai/src/types.ts) 定义面向 provider 的消息和内容块。
- [`packages/agent/src/types.ts`](https://github.com/earendil-works/pi/blob/main/packages/agent/src/types.ts) 定义可扩展的 `AgentMessage` 联合类型。
- [`packages/coding-agent/src/core/messages.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/messages.ts) 添加 coding-agent 的消息角色。

## 内容块

### TextContent

```typescript
interface TextContent {
  type: "text";
  text: string;
  textSignature?: string;
}
```

`textSignature` 存放 provider 特有的消息元数据。把它当作不透明的值。

### ImageContent

```typescript
interface ImageContent {
  type: "image";
  data: string;
  mimeType: string;
}
```

`data` 是 base64 编码的图像数据。`mimeType` 标明它的媒体类型，比如 `image/png` 或 `image/jpeg`。

### ThinkingContent

```typescript
interface ThinkingContent {
  type: "thinking";
  thinking: string;
  thinkingSignature?: string;
  redacted?: boolean;
}
```

thinking 签名存放 provider 特有的回放数据。把它当作不透明的值。被隐去（redacted）的块可以没有可见的思考文本，但仍在 `thinkingSignature` 里保留一份加密的数据。

### ToolCall

```typescript
interface ToolCall {
  type: "toolCall";
  id: string;
  name: string;
  arguments: Record<string, any>;
  thoughtSignature?: string;
  namespace?: string;
}
```

`thoughtSignature` 因 provider 而异。`namespace` 标明 OpenAI Responses 的命名空间，用于动态加载的或带命名空间的工具。

## Usage

assistant 消息总是带有用量。当工具内部做了嵌套的模型调用时，工具结果也可以带用量。

```typescript
interface Usage {
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  cacheWrite1h?: number;
  reasoning?: number;
  totalTokens: number;
  cost: {
    input: number;
    output: number;
    cacheRead: number;
    cacheWrite: number;
    total: number;
  };
}
```

`reasoning` 如果存在，已经包含在 `output` 里了，不要再加一次。`cacheWrite1h` 是 `cacheWrite` 中以一小时保留期写入的那一部分。

## 基础消息

### SystemMessage

```typescript
interface SystemMessage {
  role: "system";
  content: string | TextContent[];
  sections?: Record<string, string | null>;
  toolsAdded?: Tool[];
  toolsRemoved?: ToolReference[];
  timestamp: number;
}
```

开头的 system 消息声明初始的提示词和工具。后面的 system 消息可以追加指令、替换或删除具名的提示词段落，以及添加或移除工具。按顺序回放它们，就得到当前的状态。

### UserMessage

```typescript
interface UserMessage {
  role: "user";
  content: string | (TextContent | ImageContent)[];
  timestamp: number;
}
```

### AssistantMessage

```typescript
interface AssistantMessage {
  role: "assistant";
  content: (TextContent | ThinkingContent | ToolCall)[];
  api: string;
  provider: string;
  model: string;
  responseModel?: string;
  responseId?: string;
  providerThinkingLevel?: string;
  thinkingLevel?: ModelThinkingLevel;
  diagnostics?: AssistantMessageDiagnostic[];
  usage: Usage;
  stopReason: "pending" | "stop" | "length" | "toolUse" | "error" | "aborted" | "deferred";
  deferred?: DeferredHandle;
  errorMessage?: string;
  rawStopReason?: string;
  endTurn?: boolean;
  timestamp: number;
}
```

`responseModel` 记录 provider 报告的具体模型（如果 provider 报告了的话）。它可能和请求的模型相同。`responseId`、`providerThinkingLevel`、`thinkingLevel`、`diagnostics` 和 `rawStopReason` 保留 provider 或运行时的细节。

`"pending"` 用于正在流式输出、尚未完成的 assistant 消息。`message_end` 里完成的消息带有终止性的停止原因，Pi 也不会把 `"pending"` 的 assistant 消息持久化到会话 JSONL 里。

`"deferred"`（延迟）的回复带有一个 `DeferredHandle`，里面是之后取回回复所需的 provider 数据：

```typescript
interface DeferredHandle {
  provider: string;
  modelId: string;
  api: string;
  id: string;
  expiresAt?: number;
  pollAfterMs?: number;
  data?: JsonValue;
}
```

### ToolResultMessage

```typescript
interface ToolResultMessage<TDetails = any> {
  role: "toolResult";
  toolCallId: string;
  toolName: string;
  content: (TextContent | ImageContent)[];
  details?: TDetails;
  usage?: Usage;
  nestedCalls?: NestedToolCalls;
  isError: boolean;
  timestamp: number;
}
```

`details` 因工具而异。可选的 `usage` 报告工具做的嵌套模型调用，它计入整个会话的统计，但不属于主模型调用的用量。`nestedCalls` 记录这个工具调用其他工具时的元数据（数量有上限）：

```typescript
interface NestedToolCalls {
  calls: NestedToolCallRecord[];
  complete: boolean;
}

interface NestedToolCallRecord {
  id: string;
  name: string;
  arguments?: JsonObject;
  argumentsBytes?: number;
  status: "ok" | "error" | "unfinished";
  durationMs?: number;
  error?: string;
}
```

## Coding-agent 的消息

coding-agent 包给 `AgentMessage` 扩展了四种角色。

### BashExecutionMessage

由直接执行的 shell 命令创建，包括 RPC 的 [`bash`](rpc-commands.md#bash) 命令。它不是 LLM 的工具结果。

```typescript
interface BashExecutionMessage {
  role: "bashExecution";
  command: string;
  output: string;
  exitCode: number | undefined;
  cancelled: boolean;
  truncated: boolean;
  fullOutputPath?: string;
  excludeFromContext?: boolean;
  timestamp: number;
}
```

除非 `excludeFromContext` 为 true，否则 Pi 会在下一次模型请求之前把这条消息转换成 user 角色的文本。

### CustomMessage

在扩展发送一条上下文消息时创建。

```typescript
interface CustomMessage<T = unknown> {
  role: "custom";
  customType: string;
  content: string | (TextContent | ImageContent)[];
  display: boolean;
  details?: T;
  timestamp: number;
}
```

发送模型请求时，Pi 把它的内容转换成一条 user 消息。`display` 控制是否在终端里渲染；`details` 不会发给模型。

### BranchSummaryMessage

```typescript
interface BranchSummaryMessage {
  role: "branchSummary";
  summary: string;
  fromId: string | null;
  timestamp: number;
}
```

Pi 根据持久化的 `branch_summary` 条目创建这条上下文消息。

### CompactionSummaryMessage

```typescript
interface CompactionSummaryMessage {
  role: "compactionSummary";
  summary: string;
  tokensBefore: number;
  timestamp: number;
}
```

Pi 根据持久化的 `compaction` 条目创建这条上下文消息。

## AgentMessage 联合类型

在 coding agent 里，这个联合类型等价于：

```typescript
type AgentMessage =
  | SystemMessage
  | UserMessage
  | AssistantMessage
  | ToolResultMessage
  | BashExecutionMessage
  | CustomMessage
  | BranchSummaryMessage
  | CompactionSummaryMessage;
```

在更底层的 agent 包里，`AgentMessage` 是 `Message | CustomAgentMessages[keyof CustomAgentMessages]`。应用可以通过 TypeScript 的声明合并添加角色，所以如果消费方接收的消息来自一个做过扩展的宿主，就应该容忍未知的自定义角色。
