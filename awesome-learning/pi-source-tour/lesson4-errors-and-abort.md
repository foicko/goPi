# 第 4 课：出错、截断和中断——每条失败路径上发生了什么

[目录](../pi-source-tour.md) · [上一课](./lesson3-tool-execution.md) · [下一课](./lesson5-tools.md)

> 2026-11-13 · 来源：用户说"提交并开始下一课"

**读**：
- `study/02-anthropic-provider/anthropic-messages.ts`：流结束后的收尾检查和最后的 `catch`（`streamAnthropic` 末尾），以及 `mapStopReason`。
- `study/01-ai-types/types.ts`：`StreamFunction` 上方的 Contract 注释，以及 `StopReason`。
- `study/03-agent-loop/agent-loop.ts`：`runLoop` 里的 `error` / `aborted` 硬退出、`length` 分支，以及 `failToolCallsFromTruncatedMessage`。
- `study/03-agent-loop/faux.ts`：`streamWithDeltas` 里每一步的 `signal?.aborted` 检查，以及 `createAbortedMessage`。
- `study/07-openai-provider/transform-messages.ts`：第二遍循环（`closePendingToolCalls`）。
- `study/03-agent-loop/agent.ts`：`abort`、`runWithLifecycle`、`handleRunFailure`，以及 `processEvents` 的 `turn_end` 分支。

**先跳过**：provider 的重试和 thread 逻辑（`sendThreadRequest`）、`withCauseDetail`，以及 transform-messages 的第一遍（跨模型的 thinking 和 id 处理）。

## 4.1 全景：失败最后都变成"一条消息"

![pi 的 runLoop 怎样处理各种失败](../images/lesson4-failure-paths.svg)

pi 的设计核心是：**失败不是异常，而是一条 `stopReason` 为 `error` 或 `aborted` 的 AssistantMessage**。这样一来：
- 循环只需要处理"一条消息"这一种结果；
- 失败的回复照样有 `message_start` 和 `message_end`，照样存进会话，照样显示在界面上；
- 真正的异常只剩一个兜底口子，就是 `Agent.handleRunFailure`（4.7）。

## 4.2 provider 的约定：拿到流以后不再抛异常

```ts
// types.ts，StreamFunction 上方
// - Direct streamSimple() calls may throw synchronously when request auth is missing.
//   Once a stream is returned, request/model/runtime failures should be encoded in that stream.
// - Error termination must produce an AssistantMessage with stopReason "error" or "aborted"
//   and errorMessage, emitted via the stream protocol.
```

Anthropic provider 的收尾，整个请求包在一个 `try` 里：

```ts
	// 流正常读完后的检查：这几种情况都"抛"给下面的 catch
	if (options?.signal?.aborted) throw new Error("Request was aborted");
	if (output.stopReason === "pending") throw new Error("Anthropic stream ended without a stop reason");
	if (output.stopReason === "aborted" || output.stopReason === "error")
		throw new Error(output.errorMessage || "An unknown error occurred");
	stream.push({ type: "done", reason: output.stopReason, message: output });
	stream.end();
} catch (error) {
	output.stopReason = options?.signal?.aborted ? "aborted" : "error";   // 区分中断和出错只看 signal
	output.errorMessage = error instanceof Error ? withCauseDetail(error) : JSON.stringify(error);
	stream.push({ type: "error", reason: output.stopReason, error: output });
	stream.end();
}
```

- **一个出口**：网络断开、HTTP 4xx/5xx、SSE 解析错误、被中断，都走同一个 `catch`。连"正常读完但有问题"的情况，也故意 `throw` 进这个 `catch`，免得写两份收尾代码。
- **中断还是出错，只看 `signal.aborted`**，不看异常的类型。用户按停止后，SDK 抛出的异常各种各样（AbortError、连接被关闭……），只有 signal 的状态是可靠的。
- **`output` 保留了已收到的内容**：被中断的消息里有已经流出来的文字，界面可以继续显示它。
- `stopReason === "pending"` 的检查：流"正常"结束了，却从没收到 `message_delta.stop_reason`（例如代理把连接提前关了）。pi 不会把它当成正常结束，而是当作错误。

`mapStopReason` 把服务端的停止原因映射成 pi 的 `StopReason`：

```ts
case "end_turn":      return { stopReason: "stop" };
case "max_tokens":    return { stopReason: "length" };     // 被截断，见 4.4
case "tool_use":      return { stopReason: "toolUse" };
case "refusal":       return { stopReason: "error", errorMessage: stopDetails?.explanation || … };
case "pause_turn":    return { stopReason: "stop" };      // 服务端工具暂停：当成结束，重新提交即可
case "sensitive":     return { stopReason: "error", errorMessage: "Provider stopped with: sensitive" };
default:              throw new Error(`Unhandled stop reason: ${reason}`);   // 不认识就报错，不静默当成 stop
```

拒绝回答和安全过滤也算 `error`：它们和网络错误一样，都是"这条回复不能用"。

**faux provider** 演示了"正确地"响应中断：每发一块内容之前都检查一次 `signal?.aborted`，一旦中断就用 `createAbortedMessage(partial)` 带上已有内容，发出 `error` 事件（`reason: "aborted"`）。如果请求开始前就已中断，它连 `start` 都不发，循环就走第 2 课讲过的 `addedPartial === false` 路径，补发 `message_start`。

## 4.3 循环收到 error / aborted：硬退出

```ts
const message = await streamAssistantResponse(currentContext, config, signal, emit, streamFunction);
newMessages.push(message);

if (message.stopReason === "error" || message.stopReason === "aborted") {
	lastCompletedTurn = { message, toolResults: [], context: currentContext, newMessages };
	await config.finishTurn?.(lastCompletedTurn, signal);     // 照样调用，但返回值被忽略
	await emit({ type: "turn_end", message, toolResults: [] });
	await emit({ type: "agent_end", messages: newMessages });
	return;                                                    // 不看 steering，不看 follow-up
}
```

- **工具调用不执行**：被中断的回复里可能有 `toolCall`，参数还可能只有半截。执行它们很危险，用户也已经说了"停"。
- **不用补 toolResult**：下次请求时，`transformMessages` 会把这条 error/aborted 消息**整条丢掉**，里面的 tool_use 也一起消失（4.6）。
- **也不检查 steering 和 follow-up**：出错以后不再自动接着跑，等用户决定。排队的消息留在队列里，下一次运行再处理。
- `finishTurn` 仍然被调用（扩展可能要记录这一轮），但它返回的 `continue` 或 `end` 都不起作用。

这条路径上的完整事件序列：`message_start` →（可能有几个 `message_update`）→ `message_end`（stopReason 为 aborted 或 error）→ `turn_end`（`toolResults: []`）→ `agent_end`。

## 4.4 截断（length）：工具调用全部判失败，然后继续

```ts
const executedToolBatch =
	message.stopReason === "length"
		? await failToolCallsFromTruncatedMessage(toolCalls, emit)
		: await executeToolCalls(currentContext, message, config, signal, emit);
```

```ts
async function failToolCallsFromTruncatedMessage(toolCalls, emit) {
	const messages: ToolResultMessage[] = [];
	for (const toolCall of toolCalls) {
		await emit({ type: "tool_execution_start", toolCallId: toolCall.id, toolName: toolCall.name, args: toolCall.arguments });
		const finalized = {
			toolCall,
			result: createErrorToolResult(
				`Tool call "${toolCall.name}" was not executed: the response hit the output token limit, so its arguments may be truncated. Re-issue the tool call with complete arguments.`),
			isError: true,
		};
		await emitToolExecutionEnd(finalized, emit);
		const toolResultMessage = createToolResultMessage(finalized);
		await emitToolResultMessage(toolResultMessage, emit);
		messages.push(toolResultMessage);
	}
	return { messages, terminate: false };      // terminate 为 false → 循环继续，模型会重发
}
```

- **为什么能解析也不执行**：流式工具参数在结束时由一个"尽力而为"的 JSON 修复解析器（第 2 课的 `streaming-json.ts`）补全。截断的 `{"path":"a.txt","content":"前半段` 可能被修成合法 JSON，能通过校验，但内容是残缺的。用残缺的内容 `write` 一个文件，后果比报错严重得多。
- **为什么和 aborted 处理方式不同**：`length` 的消息是一条"有效"的回复，会保留在历史里（transformMessages 不丢它），所以每个 tool_use 都**必须**有 toolResult，否则下次请求 400。aborted 的消息会被整条丢掉，所以不用补。
- 事件仍然完整：每个调用都有 start、end 和 toolResult，界面上是一张张"失败"卡片。
- 错误文字是写给模型的：它说明了原因（输出到上限了），也告诉模型该怎么做（重发完整的调用）。
- `length` 但**没有**工具调用（只是文字被截断）：`toolCalls.length === 0`，不进这个分支，`hasMoreToolCalls` 为 false，运行正常结束。截断的文字就这样留着。

## 4.5 执行工具时被中断：break，然后在下一轮退出

第 3 课讲过工具执行链里的中断检查：`prepareToolCall` 里两次（审批之后、返回之前），串行循环每个调用之后一次，并行模式在准备阶段和闭包开始时各一次。`signal` 也传进了 `tool.execute`，bash 工具收到信号会杀掉进程树（第 5 课）。

假设串行执行 A、B、C，用户在 B 执行时按了停止。接下来依次发生的是：

```
B:  工具收到 signal，杀进程，返回（或抛出）→ 错误结果
    tool_execution_end(B, isError) → toolResult B 的 message_start / message_end
    signal.aborted 为 true → break                 C 没有任何事件
turn_end(toolResults: [A, B])
    hasMoreToolCalls = !terminate = true → 内层循环再转一圈
    getSteeringMessages()                          照常检查插话
    prepareNextTurn 钩子 → turn_start              新的一轮照常开始（有插话就先发插话消息）
streamAssistantResponse → provider 看到 signal 已中断
    message_start / message_end(aborted，空内容)
turn_end(toolResults: []) → agent_end              4.3 的硬退出
```

- 中断以后**还会多一轮**：循环本身不检查 signal，它靠下一次调用模型时 provider 返回 aborted 来退出。好处是退出路径只有 4.3 这一条；代价是会多出一条空的 aborted assistant 消息。
- 这一轮的历史里 C 没有结果，就靠下一节的 `transformMessages` 收尾。

## 4.6 transformMessages：下次请求前清理历史

![transformMessages 清理中断后的历史](../images/lesson4-transform-history.svg)

```ts
const closePendingToolCalls = () => {
	for (const tc of pendingToolCalls) {
		if (!existingToolResultIds.has(tc.id)) {
			result.push({ role: "toolResult", toolCallId: tc.id, toolName: tc.name,
				content: [{ type: "text", text: "No result provided" }], isError: true, timestamp: Date.now() });
		}
	}
	pendingToolCalls = [];
	existingToolResultIds = new Set();
	…
};

for (const msg of transformed) {
	if (msg.role === "assistant") {
		closePendingToolCalls();                         // 先结算上一条 assistant 的调用
		if (msg.stopReason === "error" || msg.stopReason === "aborted") continue;   // 整条丢掉
		const toolCalls = msg.content.filter((b) => b.type === "toolCall");
		if (toolCalls.length > 0) { pendingToolCalls = toolCalls; existingToolResultIds = new Set(); }
		result.push(msg);
	} else if (msg.role === "toolResult") {
		existingToolResultIds.add(msg.toolCallId);
		result.push(msg);
	} else if (msg.role === "user") {
		closePendingToolCalls();                         // 新的用户消息也打断工具流程
		result.push(msg);
	} …
}
closePendingToolCalls();                                 // 历史以没结果的调用结尾时
```

- **结算时机**：遇到下一条 assistant、下一条 user，或者历史结束时。这些都是"再也不会有结果"的位置。
- **丢弃 error/aborted 的理由**（源码注释）：这些回复可能只有一半内容（只有 reasoning 没有正文、工具调用不完整），重放会导致 API 报错；模型应该从最后一个有效状态重新开始。
- 先 `closePendingToolCalls()` 再 `continue`：所以图里合成的 C 结果，正好出现在被丢掉的 aborted 消息原来的位置。
- 这一步发生在**发请求之前、只针对这次请求**：会话文件里的历史不变，aborted 消息仍然保存在会话里，界面上也还看得到。

**更正**：之前 `study/03-agent-loop/agent-loop.ts` 硬退出处的【注】写的是"被中断回复里的 tool_use 由 transformMessages 补结果"，这不对。那条消息会被整条丢掉，不用补结果。注释已改正。

## 4.7 最后一道保险：Agent.handleRunFailure

```ts
private async runWithLifecycle(executor) {
	…
	try {
		await executor(abortController.signal);
	} catch (error) {
		await this.handleRunFailure(error, abortController.signal.aborted);
	} finally {
		this.finishRun();                  // isStreaming = false，清空 pendingToolCalls，resolve waitForIdle
	}
}

private async handleRunFailure(error: unknown, aborted: boolean) {
	const failureMessage = {
		role: "assistant", content: [{ type: "text", text: "" }],
		api: …, provider: …, model: …, usage: EMPTY_USAGE,
		stopReason: aborted ? "aborted" : "error",
		errorMessage: error instanceof Error ? error.message : String(error),
		timestamp: Date.now(),
	};
	await this.processEvents({ type: "message_start", message: failureMessage });
	await this.processEvents({ type: "message_end", message: failureMessage });
	await this.processEvents({ type: "turn_end", message: failureMessage, toolResults: [] });
	await this.processEvents({ type: "agent_end", messages: [failureMessage] });
}
```

- 什么时候会走到这里：`transformContext`、`convertToLlm`、`getApiKey` 抛异常；`streamFunction` 同步抛异常（例如缺少认证）；处理事件时（`processEvents` 或订阅者）抛异常。这些都在 provider 的流之外，provider 的约定管不到。
- 它**伪造**一段和 4.3 一样形状的结尾，订阅者（界面、会话保存）不需要为"循环崩溃"写特殊代码。
- 注意它直接调用 `processEvents`，不经过循环的 `emit`；而且可能缺 `agent_start` 或 `turn_start`（取决于在哪里崩溃）。这是兜底，不保证事件序列完整。
- 错误怎么到界面：`processEvents` 处理 `turn_end` 时，如果消息带 `errorMessage`，就写进 `state.errorMessage`。界面读这个字段显示错误条。
- `abort()` 只有一行：`this.activeRun?.abortController.abort()`。中断是**信号**，不是命令：它不直接停止任何东西，只是让每个检查 `signal` 的地方（provider 的 HTTP 请求、工具的子进程、循环里的检查点）各自收尾，最后还是走上面的正常路径结束。

## 4.8 对应 goPi（次要）

- provider 的约定 = `ai/provider.go` 的注释：`Stream` 返回后所有失败都编码成 `StopReason` 为 error / aborted 的最终消息；区分两者看 `ctx.Err() != nil`。`ai/stream.go` 还兜住了 provider panic 和"没有返回消息"。
- 4.3 和 4.4 = 契约规则 16、17；`ai.TransformMessages`（`ai/transform.go`）= 4.6，已经实现。
- 4.5 是 goPi 和 pi 的差别：goPi 要在中断的当轮给剩下的调用补上事件和结果（规则 15，`abort.jsonl`）。第 3 课 3.9 已讲。
- 4.7 在 Go 里对应 `Runner.Run` 外层的 `recover` 和错误处理：不论哪里失败，事件流都以 `agent_end`、`agent_settled` 结尾（规则 1、23）。

## 检验问题

1. 模型正在流式输出第二段文字（还没有工具调用），用户按了停止。界面收到哪些事件？这段半截的文字存进 `state.messages` 了吗？下一次请求时模型能看到它吗？
2. 回复因为 `max_tokens` 停止，里面有两个工具调用，参数 JSON 都能解析、也能通过校验。pi 为什么还是不执行？为什么这里必须给每个调用补 toolResult，而 4.3 的 aborted 回复不用补？
3. 串行执行 A、B、C，用户在 B 的审批框前按了停止（B 还没执行）。写出从这一刻到 `agent_end` 的事件序列。再经过 `transformMessages` 后，发给模型的历史是什么样的？

---

[目录](../pi-source-tour.md) · [上一课](./lesson3-tool-execution.md) · [下一课](./lesson5-tools.md)
