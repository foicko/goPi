# 第 3 课：工具执行链——一个工具调用从开始到结果

[目录](../pi-source-tour.md) · [上一课](./lesson2-stream-assistant-response.md) · [下一课](./lesson4-errors-and-abort.md)

> 2026-11-13 · 来源：用户说"开始第 3 课"

**读**：`study/03-agent-loop/agent-loop.ts` 的 `executeToolCalls`、`executeToolCallsSequential`、`prepareToolCall`、`executePreparedToolCall`、`finalizeExecutedToolCall`、`createErrorToolResult`、`emitToolExecutionEnd`、`createToolResultMessage`、`emitToolResultMessage`，最后 `executeToolCallsParallel`；`study/03-agent-loop/types.ts` 的 `AgentTool`、`AgentToolResult`、`BeforeToolCallResult`。先跳过 `runToolCall`（工具调用工具，给 codemode 用）、`structuredContent` / `outputSchema`、`replay`。

## 3.1 一次工具调用走过的路

![pi 中一次工具调用的处理流程](../images/lesson3-tool-call-pipeline.svg)

## 3.2 工具和结果的形状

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

## 3.3 分派：默认并行；一个"必须串行"的工具让整批串行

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

## 3.4 串行：一个接一个，被中断就停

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

## 3.5 prepareToolCall：四道检查，任何一道失败都变成立即结果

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

## 3.6 executePreparedToolCall：执行，并把进度变成事件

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

## 3.7 finalize 和最后四个小函数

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

## 3.8 并行：审批串行，执行并发，结果按原顺序

![pi 串行和并行执行工具的时间线](../images/lesson3-sequential-vs-parallel.svg)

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

## 3.9 和 goPi 契约的差别：中断后剩下的调用

串行和并行都在中断后 `break`，剩下的调用**没有任何事件，也没有 toolResult**。随后 `runLoop` 因为 `terminate` 为 false 再进一轮，provider 立刻以 aborted 返回，运行硬退出；缺的结果要到下次请求时由 `transformMessages` 合成 "No result provided"。

goPi 的契约更严格（规则 15，`abort.jsonl`）：当轮给剩下的每个调用补上 start / end（`isError: true`）和 toolResult。会话文件和界面上不会留下没有结局的调用，`TransformMessages` 退为最后一道保险。这条差别已写进 [docs/event-contract.md](../../docs/event-contract.md) 的"和 pi 的关系"表。

## 3.10 对应 goPi（次要）

`prepareToolCall` ≈ `ai.ValidateToolCall` + `io.Approve`；`executePreparedToolCall` ≈ 调工具的 `Execute(ctx, args, onUpdate)` 并把所有失败变成 `isError` 结果；`createToolResultMessage` ≈ 构造 `ai.ToolResultMessage`。阶段 2 只写串行，阶段 6 加并行。

## 检验问题

1. 工具 `execute` 返回之后，它启动的子进程还在往 `onUpdate` 写最后一段输出。pi 用哪两处代码保证它不会出现在 `tool_execution_end` 之后？
2. 模型一次调用了 `read`、`bash`、`read`，其中 `bash` 声明了 `executionMode: "sequential"`。三个调用怎么执行？审批框依次弹出几次？
3. 并行模式下，用户在第 2 个工具的审批框前按了"停止"。第 1、2、3 个调用各自得到什么（有没有 start、end、toolResult）？

---

[目录](../pi-source-tour.md) · [上一课](./lesson2-stream-assistant-response.md) · [下一课](./lesson4-errors-and-abort.md)
