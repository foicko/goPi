# 第 1 课：agent-loop.ts 的入口、事件流和 runLoop 的两层循环

[目录](../pi-source-tour.md) · [下一课](./lesson2-stream-assistant-response.md)

> 2026-11-13 · 来源：用户要求"带着我去学习 Pi 的源码，并适当画一些图帮助我理解"；同日应用户要求改写为以 pi 的代码讲解为主。

**读**：`study/03-agent-loop/agent-loop.ts` 的【学习导读】、`agentLoop`、`runAgentLoop`、`createAgentStream`、`runLoop`；`study/01-ai-types/event-stream.ts` 的 `EventStream` 类；`study/03-agent-loop/types.ts` 里 `AgentLoopConfig` 的 `getSteeringMessages`、`getFollowUpMessages`、`FinishTurn`。

## 1.1 全景：有状态的外壳 + 无状态的循环

![pi 和 goPi 的 agent 分层对照](../images/lesson1-layers.svg)

`agent-loop.ts` 里没有任何模块级状态：每个函数需要的东西都从参数进来——`context`（消息、工具）、`config`（模型和一堆钩子）、`signal`（中断）、`emit`（事件出口）。消息队列、订阅者、"是否在运行"这些状态都在 `agent.ts` 的 `Agent` 类里，它每次运行时调用 `runAgentLoop`，把自己的队列包装成 `getSteeringMessages` 等钩子传进来。这样循环本身很容易测试：给一个假的 `streamFn` 和钩子就能跑。

## 1.2 入口：同步返回事件流，后台干活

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

## 1.3 runAgentLoop：第一轮的开头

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

## 1.4 runLoop：两层循环的结构

![pi runLoop 的两层循环结构](../images/lesson1-runloop-two-layers.svg)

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

## 1.5 内层循环：一轮做了什么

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

## 1.6 外层循环：follow-up 和最终的 agent_end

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

## 1.7 阶段 2 只需要的那一层

去掉插话、追加和所有钩子，`runLoop` 剩下：

![阶段 2 的 runLoop 简化流程](../images/lesson1-runloop-stage2.svg)

**对应 goPi**（次要）：`protocol.Runner.Run(ctx, req, io)` 就是 `runAgentLoop`——`ctx` 对应 `signal`，`io.Emit` 对应 `emit`，`io.Approve` 对应 `beforeToolCall`；`Agent` 类那层状态由批次 2 的 server 承担。阶段 6 加插话和追加时，再给 `RunIO` 加两个回调，对应 `getSteeringMessages` / `getFollowUpMessages`。

**先跳过**：`declareToolChanges` / `withToolChanges`（运行中增删工具）、`prepareNextTurn` / `prepareRequest` 的具体用法、`terminate` 的规则。

## 检验问题

1. `Agent` 的 `state.messages` 只在 `message_end` 时追加。假如 `createContextSnapshot` 和 `runAgentLoop` 都不复制数组，循环直接往 `state.messages` 本身 push，一条 assistant 消息最后会在 `state.messages` 里出现几次？
2. 一条回复的 `stopReason` 是 `stop`，但内容里有一个工具调用，`runLoop` 会执行它吗？依据是哪一行？
3. `finishTurn` 返回 `{ action: "continue" }`，而这一轮模型调用了工具。`explicitContinuation` 最后是什么值？总共会多出几次请求？

---

[目录](../pi-source-tour.md) · [下一课](./lesson2-stream-assistant-response.md)
