# 第 2 课：streamAssistantResponse——消息变换、partial 消息、ai 事件变 agent 事件

[目录](../pi-source-tour.md) · [上一课](./lesson1-agent-loop.md) · [下一课](./lesson3-tool-execution.md)

> 2026-11-13 · 来源：用户说"开始第 2 课"；同日应用户要求改写为以 pi 的代码讲解为主。

**读**：`study/03-agent-loop/agent-loop.ts` 的 `streamAssistantResponse`；`study/03-agent-loop/types.ts` 里 `AgentLoopConfig.convertToLlm`、`transformContext` 的注释和 `AgentMessage`、`CustomAgentMessages`；`study/06-session/messages.ts` 的 `convertToLlm`（pi 的真实实现）；`study/02-anthropic-provider/anthropic-messages.ts` 里 `stream.push({ ..., partial: output })` 的几处（partial 从哪来）。

## 2.1 第一段：把存储的消息变成模型能看懂的消息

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

![发请求前消息经过的变换](../images/lesson2-message-pipeline.svg)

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

## 2.2 第二段：调用 provider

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

## 2.3 第三段：partial 消息从哪来

![provider 的 output 对象被事件、上下文共享引用](../images/lesson2-shared-partial.svg)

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

## 2.4 第四段：事件循环和"上下文的最后一格"

![ai 层事件到 agent 事件的映射](../images/lesson2-event-mapping.svg)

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

## 检验问题

1. provider 每个事件的 `partial` 都是同一个 `output` 对象。如果 `message_update` 直接发 `message: partialMessage`（不拷贝），一个把收到的消息存进数组的订阅者最后会看到什么？
2. 用户用 `!!` 前缀直接跑了一条命令（`bashExecution` 且 `excludeFromContext` 为 true）。这条消息会出现在会话文件里吗？界面上能看到吗？模型能看到吗？分别是哪段代码决定的？
3. 请求还没发出就失败时，`streamAssistantResponse` 会发出哪几个事件？如果去掉 `if (!addedPartial)` 那一行，`protocol.Check` 会报什么？

---

[目录](../pi-source-tour.md) · [上一课](./lesson1-agent-loop.md) · [下一课](./lesson3-tool-execution.md)
