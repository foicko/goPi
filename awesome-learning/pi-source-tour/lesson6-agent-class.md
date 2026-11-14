# 第 6 课：agent.ts——有状态的外壳，steering / follow-up 队列，轮次之间的钩子

[目录](../pi-source-tour.md) · [上一课](./lesson5-tools.md)

> 2026-11-13 · 来源：用户说"开始第 6 课"

**读**：
- `study/03-agent-loop/agent.ts`：
  - `PendingMessageQueue`、`ActiveRun`；
  - `Agent` 的 `steer`、`followUp`、`prompt`、`continue`、`runPromptMessages`；
  - `createContextSnapshot`、`createLoopConfig`（重点看 `getSteeringMessages` 那段）；
  - `runWithLifecycle`、`finishRun`、`processEvents`、`subscribe`、`waitForIdle`。
- `study/03-agent-loop/agent-loop.ts`：`runLoop` 里三个取队列的地方，以及 `finishTurn` / `explicitContinuation`、`prepareNextTurn`、`prepareRequest`。
- `study/03-agent-loop/types.ts`：`QueueMode`、`AgentTurnDecision`、`FinishTurn`、`AgentLoopTurnUpdate`、`PrepareRequest`，以及 `getSteeringMessages` / `getFollowUpMessages` 上面的注释。

**先跳过**：
- `createMutableAgentState` 里 system message 的处理（`createInitialSystemMessage`，第 8 阶段讲 system prompt 时再看）；
- `declareToolChanges`（运行中增删工具）；
- `identity`、`transport`、`thinkingBudgets` 这些透传给 provider 的选项；
- `reset`。

## 6.1 全景：Agent = 状态 + 两个队列 + 一次运行

![pi 的 Agent 类：有状态的外壳](../images/lesson6-agent-shell.svg)

第 1 课讲过，`agent-loop.ts` 是**无状态**的：给它上下文和配置，它跑完一次运行就结束。`Agent` 类把它包装成一个长期存在的对象：
- 它持有对话记录、模型、工具；
- 接收调用方的四种操作：`prompt`、`steer`、`followUp`、`abort`；
- 把循环发出的事件转给订阅者。

关键的设计是：**调用方从不直接碰正在跑的循环**。调用方只能做三件事之一：
- 把消息放进队列（steer、followUp）；
- 取消 signal（abort）；
- 等这次运行结束后，再开始下一次（prompt）。

循环只在自己选定的检查点，通过回调去读队列。所以循环内部不需要任何锁，状态也不会被外面改到一半。

## 6.2 一次只能有一个运行

```ts
type ActiveRun = { promise: Promise<void>; resolve: () => void; abortController: AbortController };

async prompt(input, images?) {
	if (this.activeRun) {
		throw new Error("Agent is already processing a prompt. Use steer() or followUp() to queue messages, or wait for completion.");
	}
	const messages = this.normalizePromptInput(input, images);     // 字符串 → [{ role: "user", content: [...] }]
	await this.runPromptMessages(messages);
}

private async runPromptMessages(messages, options = {}) {
	await this.runWithLifecycle(async (signal) => {
		await runAgentLoop(messages, this.createContextSnapshot(), this.createLoopConfig(options),
			(event) => this.processEvents(event), signal, this.streamFunction);
	});
}

private createContextSnapshot(): AgentContext {
	return { messages: this._state.messages.slice(), tools: this._state.tools.slice() };   // 拷贝
}
```

- **`activeRun` 就是"正在运行"的标志**。它在 `runWithLifecycle` 开头设置，在 `finishRun` 里清掉（第 4 课 4.7）。运行中再调 `prompt` 直接报错，错误信息告诉调用方该用 `steer` 或 `followUp`。
- **`abort()` 只有一行**：`this.activeRun?.abortController.abort()`。每次运行都新建一个 `AbortController`，所以上一次的中断不会影响下一次。
- **`waitForIdle()`** 返回 `activeRun.promise`。它在 `finishRun` 时 resolve，也就是 `agent_end` 的订阅者全部处理完以后，不是 `agent_end` 发出的那一刻。
- **给循环的是拷贝**：循环往自己的数组里追加消息，`state.messages` 不受影响。`state.messages` 唯一的写入点是 `processEvents` 处理 `message_end` 的那一行（6.5）。

## 6.3 队列：`steer` 和 `followUp` 只入队

```ts
class PendingMessageQueue {
	private messages: AgentMessage[] = [];
	constructor(public mode: QueueMode) {}                  // "one-at-a-time" | "all"
	enqueue(message) { this.messages.push(message); }
	peek() {
		if (this.mode === "all") return this.messages.slice();
		const first = this.messages[0];
		return first ? [first] : [];
	}
	drain() {
		const drained = this.peek();
		this.messages = this.messages.slice(drained.length);  // 取走的才移除
		return drained;
	}
}

steer(message)    { this.steeringQueue.enqueue(message); }
followUp(message) { this.followUpQueue.enqueue(message); }
```

两种队列的区别只在**什么时候被取**：
- **steering（插话）**：用户在 agent 干活时说"等等，别改那个文件"。它应该尽快被模型看到，所以每一轮结束都取一次。
- **follow-up（追加）**：用户说"做完以后再帮我跑一下测试"。它不应该打断当前的任务，所以只在 agent 本来要停的时候才取。

`mode` 决定每次取多少：
- 默认是 `"one-at-a-time"`：每个检查点只取一条。用户连发三条插话，模型会分三轮依次看到，每一条都得到单独的回应。
- `"all"`：一次全部取走，模型在一轮里同时看到它们。

`peek` 给界面显示"下一条要发出的排队消息"（`peekQueuedMessages`），不会把消息取走。

队列通过 `createLoopConfig` 变成回调交给循环，**循环不知道队列存在**：

```ts
getSteeringMessages: async () => {
	if (skipInitialSteeringPoll) {
		skipInitialSteeringPoll = false;
		return [];
	}
	return this.steeringQueue.drain();
},
getFollowUpMessages: async () => this.followUpQueue.drain(),
```

`skipInitialSteeringPoll` 是给 `continue()` 用的，见 6.6。

## 6.4 循环里的三个检查点

![steering 和 follow-up 的注入时机](../images/lesson6-steering-followup.svg)

```ts
let pendingMessages = (await config.getSteeringMessages?.()) || [];    // ⓪ 开始前：等待期间可能已经有插话

while (true) {
	let hasMoreToolCalls = true;
	while (hasMoreToolCalls || pendingMessages.length > 0) {
		if (lastCompletedTurn) {
			… prepareNextTurn …
			if (pendingMessages.length === 0) {
				pendingMessages = (await config.getSteeringMessages?.()) || [];   // 准备期间（如压缩）来的插话
			}
			await emit({ type: "turn_start" });
		}
		for (const message of [...preparedMessages, ...pendingMessages]) {    // 注入：和用户消息一样发事件
			await emit({ type: "message_start", message });
			await emit({ type: "message_end", message });
			currentContext.messages.push(message);
			newMessages.push(message);
		}
		pendingMessages = [];
		… 调模型、执行工具、turn_end …
		pendingMessages = (await config.getSteeringMessages?.()) || [];        // ① 每轮结束后
	}
	const followUpMessages = (await config.getFollowUpMessages?.()) || [];   // ② 本来要停时
	if (followUpMessages.length > 0) {
		pendingMessages = followUpMessages;
		continue;                                                             // 外层循环再转一圈
	}
	…
	break;
}
await emit({ type: "agent_end", messages: newMessages });
```

- **内层循环的条件是 `hasMoreToolCalls || pendingMessages.length > 0`**：有插话时，即使模型这轮没调工具，也要再请求一次，让模型回应插话。
- **插话不打断工具**：检查点 ① 在整批工具执行完、`turn_end` 之后。types.ts 的注释说得很明白：*Tool calls from the current assistant message are not skipped.* 如果跳过，这些 tool_use 就没有 tool_result，下一次请求会 400。想立刻停下，应该用 `abort`。
- **follow-up 只在内层循环结束后取**：只要还有工具调用或插话，follow-up 就一直等着。
- **准备阶段之后再取一次插话，但只在 `pendingMessages` 为空时取**：`prepareNextTurn` 可能很慢（例如做压缩），这期间用户可能又发了插话。源码注释解释了为什么只在为空时才取：*otherwise one-at-a-time mode would deliver two messages in this turn.*
- **注入的消息走普通消息的路径**：发 `message_start` / `message_end`，所以 `processEvents` 会把它们追加进 `state.messages`，会话保存也会记录它们。界面上，它们从"排队中"变成对话里的一条用户消息。
- **出错或中断时不检查队列**（第 4 课 4.3）：排队的消息留到下一次运行。

## 6.5 processEvents：状态 = reduce(事件)，然后依次 await 订阅者

```ts
private async processEvents(event: AgentEvent): Promise<void> {
	switch (event.type) {
		case "message_start":
		case "message_update":
			this._state.streamingMessage = event.message; break;    // 正在生成的消息（界面显示用）
		case "message_end":
			this._state.streamingMessage = undefined;
			this._state.messages.push(event.message); break;        // 对话记录唯一的写入点
		case "tool_execution_start": {
			const pendingToolCalls = new Set(this._state.pendingToolCalls);   // 新建一个 Set，不原地改
			pendingToolCalls.add(event.toolCallId);
			this._state.pendingToolCalls = pendingToolCalls; break;
		}
		case "tool_execution_end": … 同样新建 Set 再删除 …
		case "turn_end":
			if (event.message.role === "assistant" && event.message.errorMessage)
				this._state.errorMessage = event.message.errorMessage;
			break;
		case "agent_end":
			this._state.streamingMessage = undefined; break;
	}
	const signal = this.activeRun?.abortController.signal;
	if (!signal) throw new Error("Agent listener invoked outside active run");
	for (const listener of this.listeners) {
		await listener(event, signal);                               // 按订阅顺序，一个一个 await
	}
}
```

- **先更新自己的状态，再通知订阅者**：订阅者收到事件时读 `agent.state`，看到的已经是处理完这个事件之后的状态。
- **`pendingToolCalls` 每次都换成一个新的 Set**：引用变了，界面框架只要比较引用就知道"变了"，不用深比较。
- **订阅者是被 await 的**：会话保存这种慢操作会自然地拖慢循环（反压），事件不会堆积，也不会丢。代价是一个卡住的订阅者会卡住整个 agent。
- 每个订阅者还会收到这次运行的 `signal`，可以用它取消自己正在做的慢操作。

## 6.6 continue：从现有记录接着跑

```ts
async continue() {
	if (this.activeRun) throw new Error("Agent is already processing. Wait for completion before continuing.");
	const lastMessage = this._state.messages[this._state.messages.length - 1];
	if (!lastMessage || this._state.messages.every((m) => m.role === "system")) throw new Error("No messages to continue from");

	if (lastMessage.role === "assistant") {
		const queuedSteering = this.steeringQueue.drain();
		if (queuedSteering.length > 0) {
			await this.runPromptMessages(queuedSteering, { skipInitialSteeringPoll: true });
			return;
		}
		const queuedFollowUps = this.followUpQueue.drain();
		if (queuedFollowUps.length > 0) {
			await this.runPromptMessages(queuedFollowUps);
			return;
		}
		throw new Error("Cannot continue from message role: assistant");
	}
	await this.runContinuation();          // 最后是 user 或 toolResult：不加新消息，直接再请求一次
}
```

- **用途**：重试。例如上次请求因为网络错误失败了，最后一条是 user 消息，`continue()` 就用现有记录再请求一次。
- **为什么不能从 assistant 消息继续**：最后一条是模型的回复时，再发一次请求，API 会拒绝（大多数 API 要求最后一条是 user 或 toolResult），或者模型会重复自己的话。
- **最后一条是 assistant，但队列里有消息**：典型情况是上次运行被中断，或者出错退出了，而用户在这期间排了消息（第 4 课说过，出错时不检查队列）。这时就把排队的消息当成新的 prompt 开始一次运行。
- **`skipInitialSteeringPoll`**：这里已经手动 `drain` 了一条插话。如果不跳过，`runLoop` 开始时的检查点 ⓪ 会再取一条，one-at-a-time 模式下就变成一轮注入两条。所以第一次调用 `getSteeringMessages` 直接返回 `[]`。

## 6.7 轮次之间的三个钩子

types.ts 的【注】说这些是"比较新的扩展钩子"，goPi 起步可以不实现。但看懂它们，就知道压缩、换模型这些功能挂在循环的哪个位置。

| 钩子 | 什么时候调用 | 能做什么 |
|---|---|---|
| `finishTurn(turn)` | 每轮工具结果都有了之后、`turn_end` 之前（出错时也调用，但返回值被忽略） | 返回 `{ action: "end" }` 立刻结束运行；返回 `{ action: "continue" }` 保证至少再请求一次 |
| `prepareNextTurn(lastTurn)` | `turn_end` 之后、下一轮 `turn_start` 之前，只在循环确定要继续时调用 | 换上下文（例如压缩）、换模型或思考档位、追加消息 |
| `prepareRequest(request)` | 每次请求模型之前，**包括第一次**；排队的消息此时已经注入 | 换上下文、模型、思考档位，不能追加消息，也不取队列 |

`finishTurn` 的 `continue` 有一个细节：

```ts
const decision = await config.finishTurn?.(lastCompletedTurn, signal);
await emit({ type: "turn_end", message, toolResults });
if (decision?.action === "end") { await emit({ type: "agent_end", messages: newMessages }); return; }

explicitContinuation = decision?.action === "continue";
pendingMessages = (await config.getSteeringMessages?.()) || [];
if (hasMoreToolCalls || pendingMessages.length > 0) explicitContinuation = false;   // 反正要继续，不用额外的一轮
…
// 内层循环结束后
if (followUpMessages.length > 0) { explicitContinuation = false; pendingMessages = followUpMessages; continue; }
if (explicitContinuation) { explicitContinuation = false; continue; }               // 只带现有上下文多请求一次
break;
```

`continue` 的意思是"保证还有下一次请求"，而不是"额外多请求一次"。如果这一轮本来就会继续（有工具结果、插话或 follow-up），这个决定就不起作用。只有本来要停的时候，循环才用现有上下文多跑一轮。

## 6.8 对应 goPi（次要）

- **pi 的 `Agent` 类对应 goPi 的会话运行时**，属于 Claude 的批次 2，不在你的 `agent` 包里：
  - 你的 `agent` 只实现 `protocol.Runner.Run(ctx, RunRequest, RunIO)`，对应 `runAgentLoop`；
  - 会话运行时负责持有记录、"一次只能一个运行"、`abort`（取消 ctx）、订阅者（事件日志加 SSE），以及 `agent_settled`（对应 `waitForIdle` resolve 的那一刻）。
- **队列**：
  - `protocol.go` 的注释写明，阶段 6 会在 `RunIO` 里加插话和追加的回调，对应 `getSteeringMessages` 和 `getFollowUpMessages`；
  - HTTP 的 `POST /steer` 由 handler goroutine 入队，agent goroutine 在检查点取，所以 Go 里队列要加锁，或者用 channel；
  - 阶段 2 的循环可以先不管队列。
- **`processEvents` 的思路**在前端是同一个：React 的 `useReducer`，界面 = reduce(事件)。
- **订阅者反压**：pi 直接 await 订阅者。goPi 打算先把事件写进每个会话的事件日志，SSE handler 从日志读。这样慢的浏览器连接拖不住 agent，还天然支持 `Last-Event-ID` 断线重连。

## 检验问题

1. 一个工具执行期间，用户连续调用了三次 `steer()`，队列是默认的 one-at-a-time 模式。这三条消息分别在什么时候被模型看到？假设模型回应插话时都不调工具，这次运行一共请求了模型几次？如果改成 `"all"` 模式呢？
2. 上一次运行被中断了，最后一条是 aborted 的 assistant 消息，中断前用户还排了一条插话。这时调用 `continue()` 会发生什么？如果去掉 `skipInitialSteeringPoll`，而队列里正好有两条插话，会有什么不同？
3. 某一轮模型没有调工具，`finishTurn` 返回了 `{ action: "continue" }`，同时 follow-up 队列里有一条消息。之后循环还会请求模型几次？为什么 `explicitContinuation` 在取到 follow-up 时要被清成 false？

---

[目录](../pi-source-tour.md) · [上一课](./lesson5-tools.md)
