/**
 * 【学习导读】packages/coding-agent/src/modes/json-event.ts —— 事件"上线"前的瘦身 → goPi Web 层
 *
 * 问题：agent 内部的 message_update 事件每次都带着完整的 partial 消息（到目前为止的全部内容）。
 * 进程内传引用没有成本，但序列化到 stdout / SSE 时，每个 delta 都附一份完整快照，数据量是 O(n²)。
 * 解法：上线前去掉 partial，只保留 delta。接收方按 message_start（初始消息）+ 若干 delta
 * 自己拼出消息，message_end 再给出权威的最终版本。
 * 保留的只有体积恒定的信息：累计 usage，以及 toolcall_start 时的工具调用 id 和名字。
 *
 * goPi 的 Web 原型做了同样的选择（见 docs/webui-prototype.md 的"事件契约"）。
 * 带来的问题：浏览器断线重连时，需要"当前完整状态 + 之后的增量"，这一点在 goPi 阶段 4 解决。
 *
 * 带【注】的中文注释是 goPi 加的学习注释，其余英文注释是 pi 原文。
 */
import type { Usage } from "@earendil-works/pi-ai";
import type { AgentSessionEvent } from "../core/agent-session.ts";

type WithoutPartial<T> = T extends { partial: unknown } ? Omit<T, "partial"> : T;

type ToJsonAssistantMessageEvent<T> = T extends { type: "toolcall_start"; partial: unknown }
	? WithoutPartial<T> & { id: string; toolName: string }
	: WithoutPartial<T>;

type MessageUpdateEvent = Extract<AgentSessionEvent, { type: "message_update" }>;
type JsonMessageUpdateEvent = {
	type: "message_update";
	usage: Usage;
	assistantMessageEvent: ToJsonAssistantMessageEvent<MessageUpdateEvent["assistantMessageEvent"]>;
};

/** Session event shape emitted by the JSON and RPC stdout protocols. */
export type JsonAgentSessionEvent = Exclude<AgentSessionEvent, { type: "message_update" }> | JsonMessageUpdateEvent;

// 【注】toolcall_start 时补上 id 和 toolName：去掉 partial 以后，接收方就没处知道这个工具调用是谁了。
function toJsonAssistantMessageEvent(
	event: MessageUpdateEvent["assistantMessageEvent"],
): JsonMessageUpdateEvent["assistantMessageEvent"] {
	if (event.type === "toolcall_start") {
		const toolCall = event.partial.content[event.contentIndex];
		if (toolCall?.type !== "toolCall") {
			throw new Error(`toolcall_start content at index ${event.contentIndex} is not a tool call`);
		}
		const { partial: _partial, ...deltaEvent } = event;
		return { ...deltaEvent, id: toolCall.id, toolName: toolCall.name };
	}

	if (!("partial" in event)) {
		return event;
	}

	const { partial: _partial, ...deltaEvent } = event;
	return deltaEvent;
}

// 【注】只有 message_update 需要瘦身，其他事件原样输出。
/**
 * Remove cumulative assistant snapshots from streaming wire events.
 * `message_start` provides the initial message, deltas build it, and
 * `message_end` provides the final authoritative message. Cumulative usage,
 * tool-call ids, and tool names remain available because their size is constant.
 */
export function toJsonEvent(event: MessageUpdateEvent): JsonMessageUpdateEvent;
export function toJsonEvent(event: AgentSessionEvent): JsonAgentSessionEvent;
export function toJsonEvent(event: AgentSessionEvent): JsonAgentSessionEvent {
	if (event.type !== "message_update") {
		return event;
	}
	if (event.message.role !== "assistant") {
		throw new Error("message_update message is not an assistant message");
	}

	return {
		type: "message_update",
		usage: event.message.usage,
		assistantMessageEvent: toJsonAssistantMessageEvent(event.assistantMessageEvent),
	};
}
