# pi 源码带读

按 [pi-codebase-map.md](pi-codebase-map.md) 的"阶段 2 的阅读顺序"一课一课读 `study/` 里的 pi 源码。**重点是 pi 自己怎么实现**（2026-11-13 用户明确：学 pi 的做法和代码是主线，goPi 怎么写是次要的）。每课：读什么 → 图 → 关键代码逐段讲解（做了什么、为什么这么写、保护了哪个不变量或边界情况）→ 先跳过什么 → 简短的"对应 goPi" → 检验问题。

对话里画的图导出成独立的 SVG 放在 [images/](images/)（内联样式，跟随系统的浅色/深色模式），由 [images/gen_svg.py](images/gen_svg.py) 从对话里的图生成。代码摘录来自 `study/`（和 pi 原文逐字节相同，`…` 表示省略），引用位置用函数名。

| 课 | 内容 | 状态 |
|---|---|---|
| 1 | `agent-loop.ts` 的入口、事件流和 `runLoop` 的两层循环 | ✅ 2026-11-13 |
| 2 | `streamAssistantResponse`：消息变换、partial 消息、ai 事件变 agent 事件 | ✅ 2026-11-13 |
| 3 | 工具执行链：`executeToolCalls` → `prepareToolCall` → 执行 → `finalize`，串行与并行 | ✅ 2026-11-13 |
| 4 | 出错、截断和中断：每条路径上发了哪些事件 | 待讲 |
| 5 | 四个工具：read / write / edit / bash，以及 truncate | 待讲 |

---

## 第 1 课：agent-loop.ts 的入口、事件流和 runLoop 的两层循环

> 2026-11-13 · 来源：用户要求"带着我去学习 Pi 的源码，并适当画一些图帮助我理解"；同日应用户要求改写为以 pi 的代码讲解为主。

**读**：`study/03-agent-loop/agent-loop.ts` 的【学习导读】、`agentLoop`、`runAgentLoop`、`createAgentStream`、`runLoop`；`study/01-ai-types/event-stream.ts` 的 `EventStream` 类；`study/03-agent-loop/types.ts` 里 `AgentLoopConfig` 的 `getSteeringMessages`、`getFollowUpMessages`、`FinishTurn`。

### 1.1 全景：有状态的外壳 + 无状态的循环

![pi 和 goPi 的 agent 分层对照](images/lesson1-layers.svg)

`agent-loop.ts` 里没有任何模块级状态：每个函数需要的东西都从参数进来——`context`（消息、工具）、`config`（模型和一堆钩子）、`signal`（中断）、`emit`（事件出口）。消息队列、订阅者、"是否在运行"这些状态都在 `agent.ts` 的 `Agent` 类里，它每次运行时调用 `runAgentLoop`，把自己的队列包装成 `getSteeringMessages` 等钩子传进来。这样循环本身很容易测试：给一个假的 `streamFn` 和钩子就能跑。

### 1.2 入口：同步返回事件流，后台干活

```ts
export function agentLoop(prompts, context, config, signal, streamFn): EventStream<AgentEvent, AgentMessage[]> {
	const stream = createAgentStream();

	void runAgentLoop(
		prompts, context, config,
		async (event) => { stream.push(event); },   // emit = 往流里推
		signal, streamFn,
	).then((messages) => {
		stream.end(messages);                         // 跑完后结束流，并给出最终结果
	});

	return stream;                                    // 立刻返回，调用方 for await 读事件
}

function createAgentStream(): EventStream<AgentEvent, AgentMessage[]> {
	return new EventStream<AgentEvent, AgentMessage[]>(
		(event) => event.type === "agent_end",                         // 哪个事件表示"完成"
		(event) => (event.type === "agent_end" ? event.messages : []), // 从完成事件里取结果
	);
}
```

- `void runAgentLoop(...)`：`void` 明确表示"不 await 这个 Promise"。函数立刻返回流，真正的循环在后台跑。这和 ai 层 `stream()` 的"同步返回流、后台干活"是同一个模式（goPi 的 `ai.NewEventStream` 也一样）。
- `agentLoop` 和 `runAgentLoop` 是同一件事的两种接口：前者给"想要一个流"的调用方（for await 读），后者给"想要回调"的调用方（`Agent` 类直接传 `emit = (event) => this.processEvents(event)`，再 `await` 整个运行结束）。
- `EventStream` 的结果有两个来源：推入 `agent_end` 事件时，`isComplete` 命中，`extractResult` 取出 `messages` 兑现 `result()`；`end(messages)` 也会兑现一次（Promise 只认第一次）。

`EventStream` 本身是一个"推模式转拉模式"的小队列（`study/01-ai-types/event-stream.ts`）：

```ts
push(event: T): void {
	if (this.done) return;
	if (this.isComplete(event)) {          // 完成事件：标记结束，兑现 result()
		this.done = true;
		this.resolveFinalResult(this.extractResult(event));
	}
	const waiter = this.waiting.dequeue(); // 有消费者正在等 → 直接交给它
	if (waiter) waiter({ value: event, done: false });
	else this.queue.enqueue(event);        // 没人等 → 先排队
}

async *[Symbol.asyncIterator]() {
	while (true) {
		if (this.queue.length > 0) yield this.queue.dequeue()!;
		else if (this.done) return;
		else {                               // 队列空：登记一个"等待者"，挂起直到 push 或 end
			const result = await new Promise((resolve) => this.waiting.enqueue(resolve));
			if (result.done) return;
			yield result.value;
		}
	}
}
```

- 生产者（循环）调用 `push`，消费者（UI）用 `for await` 拉；两边速度不同时，事件进 `queue` 或者消费者进 `waiting`。
- 注意 `agentLoop` 的 `emit` 是 `async (event) => { stream.push(event) }`：push 是同步的，**不会等消费者处理完**，所以这条路径上没有反压；而 `Agent` 类直接传入的 `emit` 会 await 订阅者，那条路径上慢订阅者会拖慢循环。goPi 的 `ai.EventStream` 用无缓冲 channel，天然有反压。

### 1.3 runAgentLoop：第一轮的开头

```ts
export async function runAgentLoop(prompts, context, config, emit, signal, streamFn) {
	const initialMessages = declareToolChanges(context, prompts);           // （可跳过）工具集变化时补一条 system 消息
	const newMessages: AgentMessage[] = [...initialMessages];               // ① 本次运行新增消息的累加器
	const currentContext: AgentContext = {
		...context,
		messages: [...context.messages, ...initialMessages],                // ② 新数组：不改调用方的 context
	};

	await emit({ type: "agent_start" });
	await emit({ type: "turn_start" });                                     // ③ 第一轮的 turn_start 在这里
	for (const message of initialMessages) {
		await emit({ type: "message_start", message });                     // 用户消息不流式：start 紧跟 end
		await emit({ type: "message_end", message });
	}

	await runLoop(currentContext, newMessages, config, signal, emit, streamFn ?? getDefaultStreamFn());
	return newMessages;
}
```

- ① `newMessages` 一路传进 `runLoop`，之后每条 assistant、每条 toolResult、每条插话都会 push 进去，最后成为 `agent_end.messages`，也是函数返回值（给 `agentLoop` 的 `result()` 用）。
- ② `{ ...context, messages: [...] }` 复制了 messages 数组，循环里的 `currentContext.messages.push(...)` 不会碰到调用方的数组。`Agent` 类也同样小心：它传进来的就是 `this._state.messages.slice()`（`createContextSnapshot`），而它自己的 `state.messages` **只在 `processEvents` 收到 `message_end` 时追加**——它不看 `runAgentLoop` 的返回值，状态完全是对事件的 reduce。这样"事件"成了唯一的写入路径，UI 和 `Agent` 不会对历史有两种说法。
- ③ 第一轮的 `turn_start` 由入口发，用户消息紧跟其后；以后几轮的 `turn_start` 由 `runLoop` 发（见下面的 `if (lastCompletedTurn)`）。事件契约里"用户消息在 turn_start 之后"就来自这里。
- `agentLoopContinue` / `runAgentLoopContinue` 是不带新消息的版本（重试用），开头多两个检查：上下文不能为空，最后一条不能是 assistant（否则等于让模型接着自己的话说，API 会拒绝）。

### 1.4 runLoop：两层循环的结构

![pi runLoop 的两层循环结构](images/lesson1-runloop-two-layers.svg)

先看循环的骨架和状态变量：

```ts
async function runLoop(initialContext, newMessages, initialConfig, signal, emit, streamFunction) {
	let currentContext = initialContext;
	let config = initialConfig;                            // 钩子可以在轮次之间换模型、换思考强度
	let lastCompletedTurn: PrepareNextTurnContext | undefined;  // 上一轮的结果；undefined = 现在是第一轮
	let explicitContinuation = false;                      // finishTurn 要求"至少再请求一次"
	// Check for steering messages at start (user may have typed while waiting)
	let pendingMessages: AgentMessage[] = (await config.getSteeringMessages?.()) || [];

	while (true) {                                         // 外层：follow-up
		let hasMoreToolCalls = true;                       // 第一次进内层时必须为 true
		while (hasMoreToolCalls || pendingMessages.length > 0) {   // 内层：工具调用和插话
			…
		}
		…（取 follow-up，决定 continue 还是 break）
	}
	await emit({ type: "agent_end", messages: newMessages });
}
```

- `hasMoreToolCalls` 在每次进入内层前被设成 `true`，否则第一次就进不去；进入后它马上会被这一轮的结果改写。
- `config.getSteeringMessages?.()`：`?.()` 是"钩子存在才调用"，`|| []` 是"没有钩子就当成空"。整个文件里的钩子都这样调用，所以每个钩子都是可选的。
- 进循环之前先取一次插话：用户可能在上一次运行结束和这次开始之间就打了字。

### 1.5 内层循环：一轮做了什么

**（a）不是第一轮时：准备、补取插话、发 turn_start**

```ts
let preparedMessages: AgentMessage[] = [];
if (lastCompletedTurn) {
	const nextTurnSnapshot = await config.prepareNextTurn?.(lastCompletedTurn);   // 例：在这里做压缩
	if (nextTurnSnapshot) { …可能换掉 context、model、reasoning，也可能带来要追加的消息… }
	// Preparation can be long-running (for example, compaction). Pick up steering
	// queued while it ran. Only poll again if the earlier poll returned nothing;
	// otherwise one-at-a-time mode would deliver two messages in this turn.
	if (pendingMessages.length === 0) {
		pendingMessages = (await config.getSteeringMessages?.()) || [];
	}
	await emit({ type: "turn_start" });
}
```

- `lastCompletedTurn` 兼做"是不是第一轮"的标志：第一轮的 `turn_start` 已经由入口发了。
- 那段英文注释说明了一个细节：`prepareNextTurn` 可能很慢（压缩要调一次模型），期间用户又插了话，所以要再取一次；但如果上一轮末尾已经取到了插话，就不再取——"一次一条"模式下每轮只该注入一条。

**（b）注入排队的消息**

```ts
for (const message of declareToolChanges(currentContext, [...preparedMessages, ...pendingMessages])) {
	await emit({ type: "message_start", message });
	await emit({ type: "message_end", message });
	currentContext.messages.push(message);       // 进上下文：这一轮的模型请求就能看到
	newMessages.push(message);                   // 进累加器：agent_end 和返回值里有它
}
pendingMessages = [];
```

插话、追加消息和用户的第一条消息走同一套事件（start 紧跟 end），对 UI 来说没有区别。之后的 `prepareRequest` 钩子允许在请求前最后改一次上下文或模型，可以先跳过。

**（c）调模型，出错或中断就立刻结束**

```ts
const message = await streamAssistantResponse(currentContext, config, signal, emit, streamFunction);
newMessages.push(message);

if (message.stopReason === "error" || message.stopReason === "aborted") {
	lastCompletedTurn = { message, toolResults: [], context: currentContext, newMessages };
	await config.finishTurn?.(lastCompletedTurn, signal);       // 返回值被忽略：这是硬退出
	await emit({ type: "turn_end", message, toolResults: [] });
	await emit({ type: "agent_end", messages: newMessages });
	return;                                                     // 不取插话、不取 follow-up
}
```

- 失败的回复也 push 进 `newMessages`：它会被存进会话，下次请求时由 ai 层的 `transformMessages` 丢掉。
- 被中断的回复里可能有工具调用，这里一个都不执行，直接 `return`。它们"有调用没结果"的问题同样留给 `transformMessages`（它会把整条出错/中断的消息丢掉）。
- `finishTurn` 照样被调用（让扩展知道这一轮结束了），但它的返回值没人看：`FinishTurn` 的文档原话是 "Error and aborted responses remain hard exits"。

**（d）执行工具**

```ts
const toolCalls = message.content.filter((c) => c.type === "toolCall");
const toolResults: ToolResultMessage[] = [];
hasMoreToolCalls = false;                                    // 默认这是最后一轮
if (toolCalls.length > 0) {
	const executedToolBatch =
		message.stopReason === "length"
			? await failToolCallsFromTruncatedMessage(toolCalls, emit)   // 截断：全部报错，不执行
			: await executeToolCalls(currentContext, message, config, signal, emit);
	toolResults.push(...executedToolBatch.messages);
	hasMoreToolCalls = !executedToolBatch.terminate;         // 工具可以要求"这批做完就停"
	for (const result of toolResults) {
		currentContext.messages.push(result);
		newMessages.push(result);
	}
}
```

- **"要不要再来一轮"只看有没有工具调用**，不看 `stopReason` 是不是 `toolUse`。所以 `stop` 但带了工具调用的回复也会执行。
- `length`（输出被 max_tokens 截断）不是硬退出：每个工具调用都得到一条错误结果，`terminate` 为 false，于是进入下一轮，让模型看到"你的调用被截断了，请重发"。
- `terminate`：`beforeToolCall` 拦下一个调用时可以附带"这批做完就停"的提示；只有**这一批里所有结果**都要求停才会停（`shouldTerminateToolBatch`）。这是给扩展用的，起步可以忽略。

**（e）结束这一轮，决定下一轮**

```ts
lastCompletedTurn = { message, toolResults, context: currentContext, newMessages };
const decision = await config.finishTurn?.(lastCompletedTurn, signal);
await emit({ type: "turn_end", message, toolResults });

if (decision?.action === "end") {                  // 扩展要求结束：同样不再取任何队列
	await emit({ type: "agent_end", messages: newMessages });
	return;
}

explicitContinuation = decision?.action === "continue";
pendingMessages = (await config.getSteeringMessages?.()) || [];   // 插话在每轮末尾取
if (hasMoreToolCalls || pendingMessages.length > 0) {
	explicitContinuation = false;                  // 反正还会再请求一次，"continue" 已经被满足
}
```

- `finishTurn` 在 `turn_end` **之前**调用，所以它的决定能赶在事件发出前生效。
- `explicitContinuation` 处理的是"扩展说要继续，但模型没调工具、也没有插话"的情况：这时内层会退出，外层看到这个标志就再跑一轮（只用当前上下文）。如果本来就会再请求，就把标志清掉，避免多请求一次。

### 1.6 外层循环：follow-up 和最终的 agent_end

```ts
	// Agent would stop here. Check for follow-up messages.
	const followUpMessages = (await config.getFollowUpMessages?.()) || [];
	if (followUpMessages.length > 0) {
		explicitContinuation = false;
		pendingMessages = followUpMessages;        // 交给内层，在（b）里注入
		continue;
	}
	if (explicitContinuation) {                    // 没有自然的下一次请求，就为"continue"补一轮
		explicitContinuation = false;
		continue;
	}
	break;
}
await emit({ type: "agent_end", messages: newMessages });
```

- 插话和追加的区别就在**取的时机**：插话在每轮末尾取，下一次请求马上能看到；追加只在内层退出、agent 本来要停时才取。
- 一共有三个出口：（c）的出错/中断、（e）的 `finishTurn` 说 end、这里的 `break`。前两个是"硬退出"，不看任何队列；只有最后一个会先确认两个队列都空了。

### 1.7 阶段 2 只需要的那一层

去掉插话、追加和所有钩子，`runLoop` 剩下：

![阶段 2 的 runLoop 简化流程](images/lesson1-runloop-stage2.svg)

**对应 goPi**（次要）：`protocol.Runner.Run(ctx, req, io)` 就是 `runAgentLoop`——`ctx` 对应 `signal`，`io.Emit` 对应 `emit`，`io.Approve` 对应 `beforeToolCall`；`Agent` 类那层状态由批次 2 的 server 承担。阶段 6 加插话和追加时，再给 `RunIO` 加两个回调，对应 `getSteeringMessages` / `getFollowUpMessages`。

**先跳过**：`declareToolChanges` / `withToolChanges`（运行中增删工具）、`prepareNextTurn` / `prepareRequest` 的具体用法、`terminate` 的规则。

### 检验问题

1. `Agent` 的 `state.messages` 只在 `message_end` 时追加。假如 `createContextSnapshot` 和 `runAgentLoop` 都不复制数组，循环直接往 `state.messages` 本身 push，一条 assistant 消息最后会在 `state.messages` 里出现几次？
2. 一条回复的 `stopReason` 是 `stop`，但内容里有一个工具调用，`runLoop` 会执行它吗？依据是哪一行？
3. `finishTurn` 返回 `{ action: "continue" }`，而这一轮模型调用了工具。`explicitContinuation` 最后是什么值？总共会多出几次请求？

---

## 第 2 课：streamAssistantResponse——消息变换、partial 消息、ai 事件变 agent 事件

> 2026-11-13 · 来源：用户说"开始第 2 课"；同日应用户要求改写为以 pi 的代码讲解为主。

**读**：`study/03-agent-loop/agent-loop.ts` 的 `streamAssistantResponse`；`study/03-agent-loop/types.ts` 里 `AgentLoopConfig.convertToLlm`、`transformContext` 的注释和 `AgentMessage`、`CustomAgentMessages`；`study/06-session/messages.ts` 的 `convertToLlm`（pi 的真实实现）；`study/02-anthropic-provider/anthropic-messages.ts` 里 `stream.push({ ..., partial: output })` 的几处（partial 从哪来）。

### 2.1 第一段：把存储的消息变成模型能看懂的消息

```ts
async function streamAssistantResponse(context, config, signal, emit, streamFunction): Promise<AssistantMessage> {
	// Apply context transform if configured (AgentMessage[] → AgentMessage[])
	let messages = context.messages;
	if (config.transformContext) {
		messages = await config.transformContext(messages, signal);
	}

	// Convert to LLM-compatible messages (AgentMessage[] → Message[])
	const llmMessages = await config.convertToLlm(messages);

	const llmContext = normalizeContext({ messages: llmMessages });
	…
```

![发请求前消息经过的变换](images/lesson2-message-pipeline.svg)

两种消息类型的区别是关键：

```ts
export interface CustomAgentMessages {
	// Empty by default - apps extend via declaration merging
}
export type AgentMessage = Message | CustomAgentMessages[keyof CustomAgentMessages];
```

- `Message` 是模型认识的四种（system / user / assistant / toolResult）。`AgentMessage` 再加上应用通过 TypeScript 的**声明合并**扩展的类型：coding-agent 扩展了 `bashExecution`（用户用 `!` 直接跑的命令）、`compactionSummary`、`branchSummary`、`custom`。
- 会话里存的是 `AgentMessage[]`，所以界面可以按原样显示"压缩摘要"这种卡片；发给模型前才变成普通消息。

pi 的 `convertToLlm`（`study/06-session/messages.ts`）就是一个按 `role` 分派的 map：

```ts
export function convertToLlm(messages: AgentMessage[]): Message[] {
	return messages
		.map((m): Message | undefined => {
			switch (m.role) {
				case "bashExecution":
					if (m.excludeFromContext) return undefined;          // 用 !! 跑的命令：只给人看，不给模型
					return { role: "user", content: [{ type: "text", text: bashExecutionToText(m) }], timestamp: m.timestamp };
				case "compactionSummary":
					return { role: "user", content: [{ type: "text", text: COMPACTION_SUMMARY_PREFIX + m.summary + COMPACTION_SUMMARY_SUFFIX }], … };
				…
				case "system": case "user": case "assistant": case "toolResult":
					return m;                                            // 模型本来就认识
				default:
					const _exhaustiveCheck: never = m;                   // 漏了一种 role 就编译失败
					return undefined;
			}
		})
		.filter(…);                                                      // 去掉 undefined
}
```

- 自定义消息几乎都变成一条 **user 消息**，再用固定的前后缀包起来（压缩摘要的前缀是 "The conversation history before this point was compacted into the following summary: <summary>"），让模型知道这是什么。
- `const _exhaustiveCheck: never = m` 是 TypeScript 的穷举检查：如果以后新增了一种 role 却忘了在这里处理，`m` 的类型就不是 `never`，编译报错。
- 契约（`types.ts` 的注释）：**`convertToLlm` 不能抛异常**——抛出会让循环在半路中断，事件序列不完整（有 `message_start` 没 `message_end`）。

`transformContext` 在它之前，操作的还是 `AgentMessage[]`（例如裁掉太旧的消息），所以它能看到消息的"业务类型"。`normalizeContext` 只是把列表包装成 ai 层要的 `TranscriptContext`：pi 现在把 system prompt 作为一条 `system` 消息存在历史里，所以这里不另外传。

下面两道（`transformMessages`、`convertMessages`）在 provider 里，只懂协议，第 1 阶段已经读过。

### 2.2 第二段：调用 provider

```ts
	// Resolve API key (important for expiring tokens)
	const resolvedApiKey =
		(config.getApiKey ? await config.getApiKey(config.model.provider) : undefined) || config.apiKey;

	const response = await streamFunction(config.model, llmContext, {
		...config,
		apiKey: resolvedApiKey,
		identity: mergeClientIdentity(DEFAULT_AGENT_IDENTITY, config.identity),
		signal,
	});
	// Record the requested level, whichever stream function answered.
	const result = async () => Object.assign(await response.result(), { thinkingLevel: config.reasoning ?? "off" });
```

- **每次请求前重新取 key**：工具可能执行很久（例如跑一小时测试），OAuth token 在这期间过期，所以不能在运行开始时取一次就一直用。
- `{ ...config, ... }`：`AgentLoopConfig` 继承了 `SimpleStreamOptions`，所以整个 config 直接当 provider 的选项传下去（多出来的钩子字段 provider 不看）。`signal` 也在这里交给 provider，中断就是从这里传下去的。
- `result()` 包了一层：把这次请求用的思考强度记到最终消息上，换模型后回放历史时用得到。

### 2.3 第三段：partial 消息从哪来

![provider 的 output 对象被事件、上下文共享引用](images/lesson2-shared-partial.svg)

要看懂事件循环，先看 provider 怎么发事件（`anthropic-messages.ts`）：

```ts
const output: AssistantMessage = { role: "assistant", content: [], …, stopReason: "pending", … };   // 还没结束
…
stream.push({ type: "start", partial: output });
…
output.content.push(block);
stream.push({ type: "text_start", contentIndex: output.content.length - 1, partial: output });
…
block.text += event.delta.text;
stream.push({ type: "text_delta", contentIndex: index, delta: event.delta.text, partial: output });
```

- provider 自始至终只有**一个** `output` 对象，边收边改；每个事件的 `partial` 都是**同一个对象的引用**，不是快照。
- 所以 `event.partial` 永远是"当前为止的完整消息"，消费者想要完整状态时不用自己拼。代价是：它在你读的时候还会被改。goPi 的 Go 版本不能这样做（另一个 goroutine 正在改它，读就是数据竞争），所以 `ai.Event` 只带增量。

### 2.4 第四段：事件循环和"上下文的最后一格"

![ai 层事件到 agent 事件的映射](images/lesson2-event-mapping.svg)

```ts
	let partialMessage: AssistantMessage | null = null;
	let addedPartial = false;

	for await (const event of response) {
		switch (event.type) {
			case "start":
				partialMessage = event.partial;
				context.messages.push(partialMessage);          // 上下文里先放一条"正在生成的消息"
				addedPartial = true;
				await emit({ type: "message_start", message: { ...partialMessage } });
				break;

			case "text_start": case "text_delta": case "text_end":
			case "thinking_start": case "thinking_delta": case "thinking_end":
			case "toolcall_start": case "toolcall_delta": case "toolcall_end":
				if (partialMessage) {
					partialMessage = event.partial;
					context.messages[context.messages.length - 1] = partialMessage;   // 替换最后一格
					await emit({
						type: "message_update",
						assistantMessageEvent: event,          // 原始的 ai 事件（含 delta）
						message: { ...partialMessage },        // 浅拷贝的快照
					});
				}
				break;

			case "done":
			case "error": {
				const finalMessage = await result();
				if (addedPartial) context.messages[context.messages.length - 1] = finalMessage;
				else context.messages.push(finalMessage);
				if (!addedPartial) await emit({ type: "message_start", message: { ...finalMessage } });
				await emit({ type: "message_end", message: finalMessage });
				return finalMessage;
			}
		}
	}
	…（流没给 done/error 就结束了：同样的收尾，兜底）
}
```

逐段看：

- **上下文的最后一格始终是最新状态**：`start` 时 push 一条 partial，每个块事件替换它，结束时换成最终消息。循环自己的 `context.messages` 因此在每个 `await` 点都是完整的（最后一条就是正在生成的回复），不会出现"消息生成到一半、上下文里却没有它"的中间态。
- **`{ ...partialMessage }` 是给订阅者的快照**：`Agent` 的 `processEvents` 在 `message_start` / `message_update` 时执行 `this._state.streamingMessage = event.message`，UI 就靠它显示"正在生成的消息"，`message_end` 时清空它、把最终消息追加进 `state.messages`。浅拷贝让顶层字段（`stopReason`、`usage`……）冻结在这一刻，但 `content` 数组还是 provider 那一个，订阅者不应该修改它——这是"给快照"的最低成本做法。
- **`if (partialMessage)`**：没收到 `start` 就来了块事件（不规范的 provider），直接忽略，不会往上下文里写半条消息。
- **`done` 和 `error` 是同一个分支**：失败的回复照样成为完整的消息返回给 `runLoop`，这个函数从不抛异常（`runLoop` 再按 `stopReason` 决定是否硬退出，见第 1 课 1.5（c））。
- **`addedPartial` 为 false**：请求还没发出去就失败了（例如 key 无效），流里只有一个 `error` 事件，没有 `start`。这时要**先补发 `message_start`** 再发 `message_end`，保证"每条消息都有 start 和 end"——UI 和事件契约都依赖这个配对。
- **最终消息用 `await result()` 取**，而不是用 `event.partial`：`result()` 是流兑现的最终版本（还被 2.2 的包装加上了 `thinkingLevel`）。

**对应 goPi**（次要）：goPi 的事件只带增量，没有共享的 partial，所以 agent 不需要在历史里放半成品：遍历 `s.All()` 转发 `start` 和块事件，遍历完用 `s.Result()` 取最终消息；没见过 `EventStart` 就先补一个 `message_start`。阶段 2 的 `convertToLlm` 原样返回即可，但留着这个插口。

**先跳过**：`getApiKey`、`identity`、`mergeClientIdentity`、`thinkingLevel` 的记录。

### 检验问题

1. provider 每个事件的 `partial` 都是同一个 `output` 对象。如果 `message_update` 直接发 `message: partialMessage`（不拷贝），一个把收到的消息存进数组的订阅者最后会看到什么？
2. 用户用 `!!` 前缀直接跑了一条命令（`bashExecution` 且 `excludeFromContext` 为 true）。这条消息会出现在会话文件里吗？界面上能看到吗？模型能看到吗？分别是哪段代码决定的？
3. 请求还没发出就失败时，`streamAssistantResponse` 会发出哪几个事件？如果去掉 `if (!addedPartial)` 那一行，`protocol.Check` 会报什么？

---

## 第 3 课：工具执行链——一个工具调用从开始到结果

> 2026-11-13 · 来源：用户说"开始第 3 课"

**读**：`study/03-agent-loop/agent-loop.ts` 的 `executeToolCalls`、`executeToolCallsSequential`、`prepareToolCall`、`executePreparedToolCall`、`finalizeExecutedToolCall`、`createErrorToolResult`、`emitToolExecutionEnd`、`createToolResultMessage`、`emitToolResultMessage`，最后 `executeToolCallsParallel`；`study/03-agent-loop/types.ts` 的 `AgentTool`、`AgentToolResult`、`BeforeToolCallResult`。先跳过 `runToolCall`（工具调用工具，给 codemode 用）、`structuredContent` / `outputSchema`、`replay`。

### 3.1 一次工具调用走过的路

![pi 中一次工具调用的处理流程](images/lesson3-tool-call-pipeline.svg)

### 3.2 工具和结果的形状

```ts
export interface AgentTool<TParameters, TDetails> extends Tool<TParameters> {   // Tool = name + description + parameters（给模型看）
	label: string;                                                   // 给 UI 看的名字
	prepareArguments?: (args: unknown) => AgentToolParams<TParameters>;   // 校验前的兼容垫片
	execute: (toolCallId, params, signal?, onUpdate?) => Promise<AgentToolResult<TDetails>>;
	executionMode?: "sequential" | "parallel";
}

export interface AgentToolResult<T> {
	content: (TextContent | ImageContent)[];   // 给模型看
	details: T;                                 // 给 UI 看（diff、退出码……），不发给模型
	isError?: boolean;                          // 不抛异常也能报告失败，同时保留 details
	terminate?: boolean;                        // "这批做完就停"的提示
}
```

- **content 给模型、details 给界面**：模型只读 `content`，所以它要写成模型读得懂的文字；`details` 可以放任意结构化数据。
- 失败的两种报告方式：`throw`（循环捕获并转成错误结果），或返回 `isError: true`（好处是 `details` 还能保留，例如 bash 失败时界面仍能显示退出码）。
- `prepareArguments`：工具改版后参数格式变了，旧会话里的老格式调用先在这里转成新格式再校验。

### 3.3 分派：默认并行；一个"必须串行"的工具让整批串行

```ts
const hasSequentialToolCall = toolCalls.some(
	(tc) => currentContext.tools?.find((t) => t.name === tc.name)?.executionMode === "sequential",
);
if (config.toolExecution === "sequential" || hasSequentialToolCall) {
	return executeToolCallsSequential(…);
}
return executeToolCallsParallel(…);
```

判断按"批"做：只要这批里有一个工具声明了 sequential（例如会改文件的工具，并发写同一个文件会互相覆盖），整批都串行。不声明时默认并行。

### 3.4 串行：一个接一个，被中断就停

```ts
for (const toolCall of toolCalls) {
	await emit({ type: "tool_execution_start", toolCallId: toolCall.id, toolName: toolCall.name, args: toolCall.arguments });
	const preparation = await prepareToolCall(currentContext, assistantMessage, toolCall, config, signal);
	let finalized: FinalizedToolCallOutcome;
	if (preparation.kind === "immediate") {
		finalized = { toolCall, result: preparation.result, isError: preparation.isError };
	} else {
		const executed = await executePreparedToolCall(preparation, signal, emitToolExecutionUpdate(toolCall, emit));
		finalized = await finalizeExecutedToolCall(currentContext, assistantMessage, preparation, executed, config, signal);
	}
	await emitToolExecutionEnd(finalized, emit);
	const toolResultMessage = createToolResultMessage(finalized);
	await emitToolResultMessage(toolResultMessage, emit);
	finalizedCalls.push(finalized);
	messages.push(toolResultMessage);
	if (signal?.aborted) {
		break;                      // 后面的调用连 tool_execution_start 都不发
	}
}
```

- `tool_execution_start` 在**准备之前**发：找不到工具、参数错误、被拒绝的调用，界面上也有一张完整的卡片（start、end、错误结果）。
- `preparation.kind` 是**可辨识联合**：`"immediate"` 带 `result`，`"prepared"` 带 `tool` 和 `args`，编译器按 `kind` 收窄类型。
- `emitToolExecutionUpdate(toolCall, emit)` 返回一个闭包，记住了 id 和名字；工具调用 `onUpdate(partial)` 时不用知道这些。
- `break` 留下的空缺见 3.9。

### 3.5 prepareToolCall：四道检查，任何一道失败都变成立即结果

```ts
const tool = tools.find((t) => t.name === toolCall.name);
if (!tool) return { kind: "immediate", result: createErrorToolResult(`Tool ${toolCall.name} not found`), isError: true };
try {
	const preparedToolCall = prepareToolCallArguments(tool, toolCall);      // ① 兼容垫片
	const validatedArgs = validateToolArguments(tool, preparedToolCall);    // ② JSON Schema 校验，失败会 throw
	if (config.beforeToolCall) {
		const beforeResult = await config.beforeToolCall(                  // ③ 审批：可能阻塞很久
			{ assistantMessage, toolCall, args: validatedArgs, context: currentContext }, signal);
		if (signal?.aborted) return { kind: "immediate", result: createErrorToolResult("Operation aborted"), isError: true };
		if (beforeResult?.block) {
			const result = createErrorToolResult(beforeResult.reason || "Tool execution was blocked");
			if (beforeResult.terminate === true) result.terminate = true;
			return { kind: "immediate", result, isError: true };
		}
	}
	if (signal?.aborted) return { kind: "immediate", result: createErrorToolResult("Operation aborted"), isError: true };   // ④
	return { kind: "prepared", toolCall, tool, args: validatedArgs };
} catch (error) {
	return { kind: "immediate", result: createErrorToolResult(error instanceof Error ? error.message : String(error)), isError: true };
}
```

- 审批看到的是**校验后的参数**，就是将要真正执行的那一份。
- 中断检查两次：审批之后（用户可能在审批框前按了停止），以及返回之前（没有审批钩子时，这就是执行前的最后一眼）。
- 校验失败用 `throw` 报告，被 `catch` 接住：整个函数从不向外抛，所有失败都成为 `isError` 的结果。goPi 的 `ai.ValidateToolCall` 对应"找工具 + ②"，改成返回 error 值。
- 拒绝时的 `reason` 是写给**模型**看的，决定了模型被拒绝后怎么做。

### 3.6 executePreparedToolCall：执行，并把进度变成事件

```ts
const updateEvents: Promise<void>[] = [];
let acceptingUpdates = true;
const startedAt = performance.now();
try {
	const result = await prepared.tool.execute(prepared.toolCall.id, prepared.args, signal, (partialResult) => {
		if (!acceptingUpdates) return;                                  // 工具返回后再来的进度：丢掉
		updateEvents.push(Promise.resolve(onUpdate(partialResult)));
	});
	const durationMs = elapsed();
	acceptingUpdates = false;
	await Promise.all(updateEvents);                                    // 等所有 update 事件发完
	return { result, isError: result.isError === true, durationMs };
} catch (error) {
	…同样关掉开关、等完 update…
	return { result: createErrorToolResult(…), isError: true, durationMs };
} finally {
	acceptingUpdates = false;
}
```

- `acceptingUpdates` + `await Promise.all(updateEvents)` 保证：所有 `tool_execution_update` 都在 `tool_execution_end` 之前，end 之后不会再有 update（写得不规范的工具可能在 return 之后还有回调在跑）。
- `performance.now()` 是单调时钟，不受系统时间调整影响；`durationMs` 只有真正执行过的工具才有。
- 工具 `throw` 的异常在这里变成错误结果，循环不会因为工具崩溃。

### 3.7 finalize 和最后四个小函数

```ts
if (afterResult) {
	result = {
		...result,
		content: afterResult.content ?? result.content,     // 字段级覆盖：没给的字段保留原值
		details: afterResult.details ?? result.details,
		usage: afterResult.usage ?? result.usage,
		terminate: afterResult.terminate ?? result.terminate,
	};
	isError = afterResult.isError ?? isError;
}
…
function createErrorToolResult(message: string) {
	return { content: [{ type: "text", text: message }], details: {} };   // isError 不在这里，跟着 outcome 走
}
// emitToolExecutionEnd：没执行过就不带 durationMs
// createToolResultMessage：content ?? []（JS 扩展工具可能不返回 content）
// emitToolResultMessage：message_start 紧跟 message_end（不流式）
```

`tool_execution_end` 是**界面事件**（工具卡片完成了），toolResult 消息是**对话历史**（下一轮发给模型）。内容相近，用途不同，所以两个都发。

### 3.8 并行：审批串行，执行并发，结果按原顺序

![pi 串行和并行执行工具的时间线](images/lesson3-sequential-vs-parallel.svg)

```ts
for (const toolCall of toolCalls) {
	await emit({ type: "tool_execution_start", … });
	const preparation = await prepareToolCall(…);            // 准备（含审批）一个接一个
	if (preparation.kind === "immediate") {
		await emitToolExecutionEnd(finalized, emit);          // 立即结果马上发 end
		finalizedCalls.push(finalized);
		if (signal?.aborted) break;
		continue;
	}
	finalizedCalls.push(async () => {                         // 准备好的：包成闭包，先不执行
		if (signal?.aborted) { …"Operation aborted"，发 end… }
		const executed = await executePreparedToolCall(…);
		const finalized = await finalizeExecutedToolCall(…);
		await emitToolExecutionEnd(finalized, emit);          // 谁先完成谁先发 end
		return finalized;
	});
	if (signal?.aborted) break;
}
const orderedFinalizedCalls = await Promise.all(            // 全部准备完，一起开跑
	finalizedCalls.map((entry) => (typeof entry === "function" ? entry() : Promise.resolve(entry))),
);
for (const finalized of orderedFinalizedCalls) {            // Promise.all 保持数组顺序
	await emitToolResultMessage(createToolResultMessage(finalized), emit);
}
```

- 准备必须串行：它包含审批，不能同时弹出三个审批框。批准的调用包成闭包，最后统一执行。
- `finalizedCalls` 混装"现成结果"和"待执行闭包"，用 `typeof entry === "function"` 区分。
- 两种顺序：`tool_execution_end` 按**完成**顺序（界面实时）；toolResult 消息按**模型给出**的顺序（历史确定，与执行快慢无关）。

### 3.9 和 goPi 契约的差别：中断后剩下的调用

串行和并行都在中断后 `break`，剩下的调用**没有任何事件，也没有 toolResult**。随后 `runLoop` 因为 `terminate` 为 false 再进一轮，provider 立刻以 aborted 返回，运行硬退出；缺的结果要到下次请求时由 `transformMessages` 合成 "No result provided"。

goPi 的契约更严格（规则 15，`abort.jsonl`）：当轮给剩下的每个调用补上 start / end（`isError: true`）和 toolResult。会话文件和界面上不会留下没有结局的调用，`TransformMessages` 退为最后一道保险。这条差别已写进 [docs/event-contract.md](../docs/event-contract.md) 的"和 pi 的关系"表。

### 3.10 对应 goPi（次要）

`prepareToolCall` ≈ `ai.ValidateToolCall` + `io.Approve`；`executePreparedToolCall` ≈ 调工具的 `Execute(ctx, args, onUpdate)` 并把所有失败变成 `isError` 结果；`createToolResultMessage` ≈ 构造 `ai.ToolResultMessage`。阶段 2 只写串行，阶段 6 加并行。

### 检验问题

1. 工具 `execute` 返回之后，它启动的子进程还在往 `onUpdate` 写最后一段输出。pi 用哪两处代码保证它不会出现在 `tool_execution_end` 之后？
2. 模型一次调用了 `read`、`bash`、`read`，其中 `bash` 声明了 `executionMode: "sequential"`。三个调用怎么执行？审批框依次弹出几次？
3. 并行模式下，用户在第 2 个工具的审批框前按了"停止"。第 1、2、3 个调用各自得到什么（有没有 start、end、toolResult）？
