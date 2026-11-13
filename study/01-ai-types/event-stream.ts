/**
 * 【学习导读】packages/ai/src/utils/event-stream.ts —— 流式事件的"管道" → goPi `ai/`
 *
 * provider 一边从 HTTP 读 SSE 一边 push 事件，调用方一边 `for await` 消费事件。
 * 这个类同时提供两种用法：
 *   1. 逐个迭代事件：`for await (const e of stream)`，UI 用它实时显示；
 *   2. 只要最终结果：`await stream.result()`，拿到完整的 AssistantMessage。
 *
 * 在 Go 里的对应思路：
 *   - 生产者/消费者 → 一个 `chan Event`，provider 在 goroutine 里写，写完 close。
 *   - "最终结果" → 可以让最后一个事件（done/error）携带完整消息，或者额外返回一个只写一次的结果。
 *   - 也可以用 Go 1.23 的 `iter.Seq[Event]`，但 channel 更容易和 context 取消配合。
 * 注意 JS 是单线程的，这里不需要锁；Go 版本要考虑并发安全（channel 天然安全）。
 *
 * 带【注】的中文注释是 goPi 加的学习注释，其余英文注释是 pi 原文。
 */
import type { AssistantMessage, AssistantMessageEvent } from "../types.ts";

// 【注】用两个栈实现的队列：入队压 incoming，出队时如果 outgoing 空了就把 incoming 整体倒过去。
// 均摊 O(1)，避免 Array.shift() 的 O(n)。Go 里用 channel 或切片队列即可，不需要这个技巧。
class FifoQueue<T> {
	private incoming: T[] = [];
	private outgoing: T[] = [];

	get length(): number {
		return this.incoming.length + this.outgoing.length;
	}

	enqueue(value: T): void {
		this.incoming.push(value);
	}

	dequeue(): T | undefined {
		if (this.outgoing.length === 0) {
			while (this.incoming.length > 0) {
				this.outgoing.push(this.incoming.pop()!);
			}
		}
		return this.outgoing.pop();
	}
}

// Generic event stream class for async iteration
// 【注】T 是事件类型，R 是最终结果类型。
// queue 存"已产生但还没人取"的事件；waiting 存"已经在等但还没有事件"的消费者回调。
// 两者任一时刻至多一个非空 —— 这就是一个最小的异步 channel。
export class EventStream<T, R = T> implements AsyncIterable<T> {
	private queue = new FifoQueue<T>();
	private waiting = new FifoQueue<(value: IteratorResult<T>) => void>();
	protected done = false;
	private finalResultPromise: Promise<R>;
	private resolveFinalResult!: (result: R) => void;
	private isComplete: (event: T) => boolean;
	private extractResult: (event: T) => R;

	// 【注】isComplete 判断哪个事件是终止事件；extractResult 从终止事件里取出最终结果。
	constructor(isComplete: (event: T) => boolean, extractResult: (event: T) => R) {
		this.isComplete = isComplete;
		this.extractResult = extractResult;
		this.finalResultPromise = new Promise((resolve) => {
			this.resolveFinalResult = resolve;
		});
	}

	// 【注】生产者调用。遇到终止事件时先兑现 result() 的 Promise，再把事件本身也交给消费者。
	push(event: T): void {
		if (this.done) return;

		if (this.isComplete(event)) {
			this.done = true;
			this.resolveFinalResult(this.extractResult(event));
		}

		// Deliver to waiting consumer or queue it
		const waiter = this.waiting.dequeue();
		if (waiter) {
			waiter({ value: event, done: false });
		} else {
			this.queue.enqueue(event);
		}
	}

	// 【注】结束流：唤醒所有还在等待的消费者，告诉它们没有更多事件了（相当于 Go 的 close(ch)）。
	end(result?: R): void {
		this.done = true;
		if (result !== undefined) {
			this.resolveFinalResult(result);
		}
		// Notify all waiting consumers that we're done
		while (this.waiting.length > 0) {
			const waiter = this.waiting.dequeue()!;
			waiter({ value: undefined as any, done: true });
		}
	}

	// 【注】消费者侧：有积压就直接取；流已结束就返回；否则挂起，等 push 唤醒。
	async *[Symbol.asyncIterator](): AsyncIterator<T> {
		while (true) {
			if (this.queue.length > 0) {
				yield this.queue.dequeue()!;
			} else if (this.done) {
				return;
			} else {
				const result = await new Promise<IteratorResult<T>>((resolve) => this.waiting.enqueue(resolve));
				if (result.done) return;
				yield result.value;
			}
		}
	}

	// 【注】不关心中间过程、只要最终消息时用这个（例如生成压缩摘要）。
	result(): Promise<R> {
		return this.finalResultPromise;
	}
}

// 【注】具体化：事件是 AssistantMessageEvent，最终结果是 AssistantMessage。
// done 和 error 都是终止事件 —— 错误也会得到一条完整的 AssistantMessage（stopReason 为 error/aborted）。
// 顺便记录了耗时 durationMs。
/**
 * Event stream of one assistant response. It also times the response: the final message (`done` or `error` event, or
 * the result passed to `end()`) gets `durationMs`, measured with a monotonic clock from the stream's creation, unless
 * the message already has one or its `timestamp` predates the stream. A stream that forwards a response which started
 * elsewhere, such as a deferred result fetched later, therefore leaves it untimed.
 */
export class AssistantMessageEventStream extends EventStream<AssistantMessageEvent, AssistantMessage> {
	readonly #startedAt = Date.now();
	readonly #startedAtMonotonic = performance.now();

	constructor() {
		super(
			(event) => event.type === "done" || event.type === "error",
			(event) => {
				if (event.type === "done") {
					return event.message;
				} else if (event.type === "error") {
					return event.error;
				}
				throw new Error("Unexpected event type for final result");
			},
		);
	}

	override push(event: AssistantMessageEvent): void {
		if (event.type === "done") this.#time(event.message);
		else if (event.type === "error") this.#time(event.error);
		super.push(event);
	}

	override end(result?: AssistantMessage): void {
		if (result !== undefined) this.#time(result);
		super.end(result);
	}

	#time(message: AssistantMessage): void {
		if (this.done || message.durationMs !== undefined || message.timestamp < this.#startedAt) return;
		message.durationMs = Math.max(0, Math.round(performance.now() - this.#startedAtMonotonic));
	}
}

/** Factory function for AssistantMessageEventStream (for use in extensions) */
export function createAssistantMessageEventStream(): AssistantMessageEventStream {
	return new AssistantMessageEventStream();
}
