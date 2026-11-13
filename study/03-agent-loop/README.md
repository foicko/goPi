# @earendil-works/pi-agent-core

> 【中文译本】这是 pi 的 `packages/agent/README.md` 的中文翻译。代码块里只翻译了注释，代码本身没有改动。英文原文见 `../../reference/pi-mono/packages/agent/README.md`。
> 术语对照：steering = 插话，follow-up = 追加，turn = 轮，transcript = 对话记录，preflight = 预检。

有状态的 agent，带工具执行和事件流。构建在 `@earendil-works/pi-ai` 之上。

## 安装

```bash
npm install @earendil-works/pi-agent-core
```

## 快速开始

```typescript
import { Agent } from "@earendil-works/pi-agent-core";
import { createModels } from "@earendil-works/pi-ai";
import { anthropicProvider } from "@earendil-works/pi-ai/providers/anthropic";

const models = createModels();
models.setProvider(anthropicProvider());
const model = models.getModel("anthropic", "claude-sonnet-4-6");
if (!model) throw new Error("Model not found");

const agent = new Agent({
  initialState: {
    systemPrompt: "You are a helpful assistant.",
    model,
  },
  streamFn: models.streamSimple.bind(models),
});

agent.subscribe((event) => {
  if (event.type === "message_update" && event.assistantMessageEvent.type === "text_delta") {
    // 只输出新到达的这一小段文本
    process.stdout.write(event.assistantMessageEvent.delta);
  }
});

await agent.prompt("Hello!");
```

## 核心概念

### AgentMessage 与 LLM Message

agent 处理的是 `AgentMessage`，这是一个灵活的类型，可以包含：
- 标准的 LLM 消息（`user`、`assistant`、`toolResult`）
- 应用通过声明合并（declaration merging）加入的自定义消息类型

LLM 只认识 `user`、`assistant` 和 `toolResult`。`convertToLlm` 函数负责弥合这个差异：每次调用 LLM 之前，它对消息做过滤和转换。

### 消息流转

```
AgentMessage[] → transformContext() → AgentMessage[] → convertToLlm() → Message[] → LLM
                    (optional)                           (required)
```

1. **transformContext**（可选）：裁掉旧消息，注入外部上下文
2. **convertToLlm**（必需）：过滤掉只给 UI 用的消息，把自定义类型转换成 LLM 格式

## 事件流

agent 通过发出事件来驱动 UI 更新。理解事件的先后顺序，有助于做出响应及时的界面。

### prompt() 的事件序列

调用 `prompt("Hello")` 时：

```
prompt("Hello")
├─ agent_start
├─ turn_start
├─ message_start   { message: userMessage }      // 你的输入
├─ message_end     { message: userMessage }
├─ message_start   { message: assistantMessage } // LLM 开始回复
├─ message_update  { message: partial... }       // 流式片段
├─ message_update  { message: partial... }
├─ message_end     { message: assistantMessage } // 完整回复
├─ turn_end        { message, toolResults: [] }
└─ agent_end       { messages: [...] }
```

### 带工具调用时

如果 assistant 调用了工具，循环会继续：

```
prompt("Read config.json")
├─ agent_start
├─ turn_start
├─ message_start/end  { userMessage }
├─ message_start      { assistantMessage with toolCall }
├─ message_update...
├─ message_end        { assistantMessage }
├─ tool_execution_start  { toolCallId, toolName, args }
├─ tool_execution_update { partialResult }           // 如果工具会流式输出
├─ tool_execution_end    { toolCallId, result }
├─ message_start/end  { toolResultMessage }
├─ turn_end           { message, toolResults: [toolResult] }
│
├─ turn_start                                        // 下一轮
├─ message_start      { assistantMessage }           // LLM 针对工具结果作出回复
├─ message_update...
├─ message_end
├─ turn_end
└─ agent_end
```

工具的执行模式可以配置：

- `parallel`（默认）：按顺序逐个预检工具调用，被允许的工具并发执行；每个工具一结束就发出 `tool_execution_end`；最后按 assistant 消息里的原始顺序发出 toolResult 消息和 `turn_end.toolResults`
- `sequential`：逐个执行工具调用，与早期的行为一致

在并行模式下，工具完成事件按完成的先后顺序发出，但持久化的 toolResult 消息仍然按 assistant 消息里的原始顺序排列。

执行模式可以通过 agent 配置里的 `toolExecution` 全局设置，也可以通过 `AgentTool` 上的 `executionMode` 按工具设置。只要一批工具调用里有任何一个调用的工具设置了 `executionMode: "sequential"`，整批都会顺序执行，不管全局设置是什么。

`beforeToolCall` 钩子在 `tool_execution_start` 之后、参数解析并校验通过之后运行。它可以阻止执行，并在被阻止的结果上附加 `terminate: true`。`afterToolCall` 钩子在工具执行结束之后运行，早于 `tool_execution_end` 和最终的工具结果消息事件。

工具、被 `beforeToolCall` 阻止的结果、`afterToolCall` 的覆盖值，都可以返回 `terminate: true`，提示应当跳过自动发起的下一次 LLM 调用。只有当这一批里每个最终工具结果都设置了 `terminate: true` 时，循环才会提前停止；混合的批次照常继续。

使用 `Agent` 类时，assistant 的 `message_end` 处理被视为工具预检开始前的一道屏障（barrier）。也就是说，`beforeToolCall` 看到的 agent 状态里，已经包含了请求这次工具调用的那条 assistant 消息。

### 请求准备与轮次收尾

`prepareRequest` 在每次对话型 provider 请求之前立即运行，包括第一次。在待处理的输入已经发出事件之后，可以用它装入规范化的持久化上下文：

```typescript
agent.prepareRequest = async ({ context }) => ({
  context: { ...context, messages: await session.loadModelContext() },
});
```

`prepareRequest` 不会轮询队列。它运行期间排入队列的插话消息，要等到下一次正常的插话轮询。

`finishTurn` 在 assistant 消息和所有工具结果都定稿之后、`turn_end` 之前运行。正常、出错、中断的回复都会触发它：

```typescript
agent.finishTurn = async ({ message }) => {
  if (message.stopReason === "error" || message.stopReason === "aborted") return;
  if (shouldEndRun(message)) return { action: "end" };
  return needsAnotherResponse(message) ? { action: "continue" } : undefined;
};
```

返回 `undefined` 时保持正常的调度。`{ action: "end" }` 会在 `turn_end` 之后立即停止，不再轮询插话或追加队列，也不准备下一次请求。对于正常回复，`{ action: "continue" }` 保证会有下一次 provider 请求：如果工具结果、插话或追加本来就会引发这次请求，那它们就满足了这个决定，不会再额外发请求；否则循环会发一次只带现有上下文的请求。出错和中断的回复始终是硬退出，所以对它们返回的决定会被忽略。`finishTurn` 在下一次请求之后还会再运行，所以无条件返回 `{ action: "continue" }` 会造成死循环。

从已移除的 `shouldStopAfterTurn` 迁移时，返回 `{ action: "end" }` 即可。如果想保留旧钩子"只在正常回复时调用"的行为，要对出错和中断的回复加上判断，尤其是当判断函数有副作用、或者假定回复一定成功的时候：

```typescript
finishTurn: async (turn, signal) => {
  if (turn.message.stopReason === "error" || turn.message.stopReason === "aborted") return;
  return (await shouldStop(turn, signal)) ? { action: "end" } : undefined;
},
```

每次 provider 轮次都遵循这样的生命周期：

```text
selected input events
→ prepareRequest
→ provider response
→ tool results
→ finishTurn
→ turn_end
→ existing continuation scheduling or agent_end
```

（依次是：选中的输入事件 → prepareRequest → provider 回复 → 工具结果 → finishTurn → turn_end → 已有的后续调度，或者 agent_end。）

### continue() 与排队的输入

`continue()` 保持原有的队列行为。空的对话记录、或者只有 system 消息的对话记录会被拒绝，并且不消耗队列。如果末尾不是 assistant 消息，就从现有上下文继续：启动时轮询插话，而追加的输入要等回复自然结束之后才处理。

```typescript
agent.followUp({ role: "user", content: "After the retry", timestamp: Date.now() });
await agent.continue(); // 第一次请求会重试现有的 user/toolResult 结尾。
```

末尾是 assistant 消息时无法直接发送，所以 `continue()` 会退而使用一批排队的插话消息，没有的话再用一批排队的追加消息。队列模式仍然决定这一批包含一条还是全部消息：

```typescript
agent.steer({ role: "user", content: "Continue from here", timestamp: Date.now() });
await agent.continue(); // 之所以使用排队的消息，只是因为末尾是 assistant 消息。
```

### 事件类型

| 事件 | 说明 |
|-------|-------------|
| `agent_start` | agent 开始处理 |
| `agent_end` | 这次运行的最后一个事件。对这个事件的订阅者会被 await，它们完成之前运行不算结束 |
| `turn_start` | 新的一轮开始（一次 LLM 调用 + 工具执行） |
| `turn_end` | 一轮结束，带上 assistant 消息和工具结果 |
| `message_start` | 任意消息开始（user、assistant、toolResult） |
| `message_update` | **仅限 assistant。** 包含带增量的 `assistantMessageEvent` |
| `message_end` | 消息结束 |
| `tool_execution_start` | 工具开始执行 |
| `tool_execution_update` | 工具流式输出进度 |
| `tool_execution_end` | 工具执行结束 |

`Agent.subscribe()` 的监听器按注册顺序依次被 await。`agent_end` 表示循环不会再发出任何事件，但 `await agent.waitForIdle()` 和 `await agent.prompt(...)` 要等 `agent_end` 的监听器都执行完才会返回。

## Agent 选项

```typescript
const agent = new Agent({
  // 初始状态。systemPrompt 和 tools 会变成开头的那条 system 消息，
  // 除非 messages 本身已经以一条 system 消息开头。
  initialState: {
    systemPrompt: string,
    model: Model<any>,
    thinkingLevel: "off" | "minimal" | "low" | "medium" | "high" | "xhigh" | "max",
    tools: AgentTool<any>[],
    messages: AgentMessage[],
  },

  // 把 AgentMessage[] 转换成 LLM 的 Message[]（使用自定义消息类型时必需）
  convertToLlm: (messages) => messages.filter(...),

  // 在 convertToLlm 之前变换上下文（用于裁剪、压缩）
  transformContext: async (messages, signal) => pruneOldMessages(messages),

  // 插话模式："one-at-a-time"（默认，一次一条）或 "all"（一次全部）
  steeringMode: "one-at-a-time",

  // 追加模式："one-at-a-time"（默认）或 "all"
  followUpMode: "one-at-a-time",

  // 必需的流式函数。它收到的是 TranscriptContext：提示词和工具
  // 在对话记录的 system 消息里，而不在 context 上。
  streamFn: models.streamSimple.bind(models),

  // 会话 ID，供 provider 做缓存
  sessionId: "session-123",

  // 请求向 provider 表明应用身份的方式（pi-ai 的 ClientIdentity），合并在
  // DEFAULT_AGENT_IDENTITY（{ attribution: PI_ATTRIBUTION }：provider 归属头写的是 pi）之上。
  // 传入你自己应用的归属信息，或者传 null 表示不发送。
  identity: { attribution: { name: "my-app", url: "https://my-app.example" } },

  // 动态解析 API key（用于会过期的 OAuth token）
  getApiKey: async (provider) => refreshToken(),

  // 工具执行模式："parallel"（默认）或 "sequential"
  toolExecution: "parallel",

  // 参数校验通过后，对每个工具调用做预检。可以阻止执行。
  beforeToolCall: async ({ toolCall, args, context }) => {
    if (toolCall.name === "bash") {
      return { block: true, reason: "bash is disabled", terminate: true };
    }
  },

  // 在发出最终的工具事件之前，对每个工具结果做后处理。
  afterToolCall: async ({ toolCall, result, isError, context }) => {
    if (toolCall.name === "notify_done" && !isError) {
      return { terminate: true };
    }
    if (!isError) {
      return { details: { ...result.details, audited: true } };
    }
  },

  // 每次 provider 请求之前，立即重建定稿的上下文。
  prepareRequest: async ({ context }, signal) => {
    return { context: { ...context, messages: await loadCanonicalMessages(signal) } };
  },

  // 在发出 turn_end 之前，为已完成的一轮收尾。
  // `continue` 保证会有下一次请求；已有的工具/队列调度可以满足它。
  // `end` 在 turn_end 之后结束这次运行，不再轮询队列。
  finishTurn: async ({ message, toolResults }, signal) => {
    return shouldContinue(message, toolResults) ? { action: "continue" } : undefined;
  },

  // 为按 token 预算计费的 provider 自定义思考预算
  thinkingBudgets: {
    minimal: 128,
    low: 512,
    medium: 1024,
    high: 2048,
  },
});
```

## Agent 状态

```typescript
interface AgentState {
  model: Model<any>;
  thinkingLevel: ThinkingLevel;
  tools: AgentTool<any>[];
  messages: AgentMessage[];
  readonly isStreaming: boolean;
  readonly streamingMessage?: AgentMessage;
  readonly pendingToolCalls: ReadonlySet<string>;
  readonly errorMessage?: string;
}
```

通过 `agent.state` 访问状态。

给 `agent.state.tools = [...]` 或 `agent.state.messages = [...]` 赋值时，会先复制顶层数组再保存。而修改读取到的数组，会直接修改 agent 当前的状态。

system prompt 和工具声明归对话记录所有：开头的 system 消息就是提示词，后面的 system 消息对它打补丁（见 pi-ai 里的 `SystemMessage`）。`agent.state.systemPrompt` 是只读的，通过回放对话记录得到。`agent.state.tools` 是实际可执行的工具配置；每次请求之前，循环都会把它和对话记录里声明的工具做对比，如果不一致，就用一条 system 消息宣布这个变化（如果已经有一条待发送的 system 消息，就合并进去）。pi-ai 的 `getCurrentSystemMessage(messages)` 对任意消息数组（包括带自定义消息角色的 agent 对话记录）返回回放后的开头部分，其中包括已声明的工具。

想在对话中途修改提示词，就追加一条 system 消息，用 `content` 添加指令，或者用 `sections` 按名字替换：

```typescript
await agent.prompt([
  { role: "system", content: "", sections: { skills: "<skills>...</skills>" }, timestamp: Date.now() },
  { role: "user", content: "Continue", timestamp: Date.now() },
]);
```

流式输出期间，`agent.state.streamingMessage` 是当前尚未完成的 assistant 消息。

`agent.state.isStreaming` 会一直保持 `true`，直到这次运行完全结束，包括被 await 的 `agent_end` 订阅者都执行完。

## 方法

### 发送输入

```typescript
// 文本输入
await agent.prompt("Hello");

// 带图片
await agent.prompt("What's in this image?", [
  { type: "image", data: base64Data, mimeType: "image/jpeg" }
]);

// 直接传 AgentMessage
await agent.prompt({ role: "user", content: "Hello", timestamp: Date.now() });

// 从现有的非 assistant 输入继续；末尾是 assistant 消息时，可能退而使用排队的输入
await agent.continue();
```

### 状态管理

```typescript
agent.state.model = getModel("openai", "gpt-4o");
agent.state.thinkingLevel = "medium";
agent.state.tools = [myTool];
agent.toolExecution = "sequential";
agent.beforeToolCall = async ({ toolCall }) => undefined;
agent.afterToolCall = async ({ toolCall, result }) => undefined;
agent.prepareRequest = async ({ context }) => ({
  context: { ...context, messages: await loadCanonicalMessages() },
});
agent.finishTurn = async () => undefined;
agent.state.messages = newMessages; // 顶层数组会被复制
agent.state.messages.push(message);
const nextQueuedMessages = agent.peekQueuedMessages(); // 遵循队列模式；不会消耗队列
agent.reset();
```

### 会话与思考预算

```typescript
agent.sessionId = "session-123";

agent.thinkingBudgets = {
  minimal: 128,
  low: 512,
  medium: 1024,
  high: 2048,
};
```

### 控制

```typescript
agent.abort();           // 取消当前操作
await agent.waitForIdle(); // 等待完成
```

### 事件

```typescript
const unsubscribe = agent.subscribe(async (event, signal) => {
  if (event.type === "agent_end") {
    // 这次运行最后的屏障工作
    await flushSessionState(signal);
  }
});
unsubscribe();
```

## 插话与追加

插话（steering）消息让你在工具运行期间打断 agent。追加（follow-up）消息让你在 agent 本该停下的时候，把后续工作排进队列。

```typescript
agent.steeringMode = "one-at-a-time";
agent.followUpMode = "one-at-a-time";

// agent 正在运行工具时
agent.steer({
  role: "user",
  content: "Stop! Do this instead.",
  timestamp: Date.now(),
});

// agent 完成当前工作之后
agent.followUp({
  role: "user",
  content: "Also summarize the result.",
  timestamp: Date.now(),
});

const steeringMode = agent.steeringMode;
const followUpMode = agent.followUpMode;

agent.clearSteeringQueue();
agent.clearFollowUpQueue();
agent.clearAllQueues();
```

用 clearSteeringQueue、clearFollowUpQueue 或 clearAllQueues 丢弃排队的消息。

一轮结束后检测到插话消息时：
1. 当前 assistant 消息里的所有工具调用都已经执行完毕
2. 注入插话消息
3. LLM 在下一轮作出回复

只有在没有更多工具调用、也没有插话消息时，才会检查追加消息。如果有排队的追加消息，就注入它们，再运行一轮。

## 自定义消息类型

通过声明合并扩展 `AgentMessage`：

```typescript
declare module "@earendil-works/pi-agent-core" {
  interface CustomAgentMessages {
    notification: { role: "notification"; text: string; timestamp: number };
  }
}

// 现在这是合法的
const msg: AgentMessage = { role: "notification", text: "Info", timestamp: Date.now() };
```

在 `convertToLlm` 里处理自定义类型：

```typescript
const agent = new Agent({
  streamFn: models.streamSimple.bind(models),
  convertToLlm: (messages) => messages.flatMap(m => {
    if (m.role === "notification") return []; // 过滤掉
    return [m];
  }),
});
```

## 工具

用 `AgentTool` 定义工具。`parameters` 可以是任意 JSON Schema 对象；如果用 `@earendil-works/pi-schema` 的构造函数来写，它还能为 `params` 提供类型（其他 schema 得到的是 `unknown`，`AgentTool<any>` 得到的是 `any`）：

```typescript
import { obj, str } from "@earendil-works/pi-schema";

const readFileParameters = obj({
  path: str({ description: "File path" }),
});

const readFileTool: AgentTool<typeof readFileParameters> = {
  name: "read_file",
  label: "Read File",  // 用于 UI 显示
  description: "Read a file's contents",
  parameters: readFileParameters,
  // 为这个工具覆盖执行模式（可选）。
  // "sequential" 强制整批工具调用逐个执行。
  // "parallel" 允许和其他工具调用并发执行。
  // 不设置时，使用全局的 toolExecution 配置。
  executionMode: "sequential",
  execute: async (toolCallId, params, signal, onUpdate) => {
    const content = await fs.readFile(params.path, "utf-8");

    // 可选：流式汇报进度
    onUpdate?.({ content: [{ type: "text", text: "Reading..." }], details: {} });

    // 可选：在这里加上 `terminate: true`，当这一批里每个最终工具结果都这样做时，
    // 就跳过自动发起的下一次 LLM 调用。
    return {
      content: [{ type: "text", text: content }],
      details: { path: params.path, size: content.length },
    };
  },
};

agent.state.tools = [readFileTool];
```

### 错误处理

工具失败时要**抛出错误**，不要把错误信息当作 content 返回。

```typescript
execute: async (toolCallId, params, signal, onUpdate) => {
  if (!fs.existsSync(params.path)) {
    throw new Error(`File not found: ${params.path}`);
  }
  // 只在成功时返回 content
  return { content: [{ type: "text", text: "..." }] };
}
```

抛出的错误会被 agent 捕获，作为 `isError: true` 的工具错误报告给 LLM。

从 `execute()`、被阻止的 `beforeToolCall` 或 `afterToolCall` 返回 `terminate: true`，可以提示 agent 在当前这批工具之后停下。只有当这一批里每个最终工具结果都要求终止时，它才会生效。这个提示只在运行时有效；发出的 `toolResult` 对话记录消息仍然是标准的 LLM 工具结果。

### MCP 与 Codemode

`@earendil-works/pi-mcp` 负责连接 MCP 服务器，`@earendil-works/pi-codemode` 负责运行模型写的、会调用工具的 JavaScript。[examples/mcp-codemode](examples/mcp-codemode) 把两者都包装成了 `AgentTool`：每个 MCP 工具对应一个工具，外加一个 `codemode` 工具，它的脚本通过 `runToolCall()` 调用 agent 的工具，所以 `beforeToolCall` 和 `afterToolCall` 对这些调用同样生效。

## 通过代理使用

用于通过后端代理请求的浏览器应用：

```typescript
import { Agent, streamProxy } from "@earendil-works/pi-agent-core";

const agent = new Agent({
  streamFn: (model, context, options) =>
    streamProxy(model, context, {
      ...options,
      authToken: "...",
      proxyUrl: "https://your-server.com",
    }),
});
```

## 底层 API

不使用 Agent 类、直接控制循环时：

```typescript
import { agentLoop, agentLoopContinue } from "@earendil-works/pi-agent-core";

const context: AgentContext = {
  messages: [{ role: "system", content: "You are helpful.", timestamp: Date.now() }],
  tools: [],
};

const config: AgentLoopConfig = {
  model: getModel("openai", "gpt-4o"),
  convertToLlm: (msgs) => msgs.filter(m => ["user", "assistant", "toolResult"].includes(m.role)),
  toolExecution: "parallel",  // 如果工具设置了 executionMode，会被它覆盖
  beforeToolCall: async ({ toolCall, args, context }) => undefined,
  afterToolCall: async ({ toolCall, result, isError, context }) => undefined,
};

const userMessage = { role: "user", content: "Hello", timestamp: Date.now() };

const streamFn = models.streamSimple.bind(models);
for await (const event of agentLoop([userMessage], context, config, undefined, streamFn)) {
  console.log(event.type);
}

// 从现有上下文继续
for await (const event of agentLoopContinue(context, config, undefined, streamFn)) {
  console.log(event.type);
}
```

这些底层的流只用于观察。它们保证事件顺序，但不会等你的异步事件处理完成后，才让后面的生产阶段继续。如果你需要让消息处理成为工具预检之前的一道屏障，请使用 `Agent` 类，而不是直接用 `agentLoop()` 或 `agentLoopContinue()`。

## 许可证

MIT
