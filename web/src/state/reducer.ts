// 界面 = reduce(事件)：界面上显示的一切都由事件流算出来，前端从不去问 agent "你现在是什么状态"。
//
// reduce 是纯函数：同样的事件序列永远得到同样的界面状态。所以
//   - 刷新页面后，从头回放事件（SSE 从第 1 个事件开始补发）就能还原整个对话；
//   - 测试只要把 protocol/testdata 里的 golden 事件流喂进来，检查结果（reducer.test.ts）。
//
// 状态是不可变的：每个事件返回一个新对象（只复制改动到的那部分），React 用引用比较就知道哪里要重绘。

import type { AgentEvent, AssistantMessage, BlockEvent, Content, Envelope, ToolResult } from "./events";

export type ToolStatus = "pending" | "waiting" | "running" | "success" | "error";

export type ToolView = {
  id: string;
  name: string;
  argsText: string; // 流式拼起来的参数原文；结束后换成格式化的 JSON
  args?: unknown;
  status: ToolStatus;
  approval?: "pending" | "once" | "always" | "deny" | "aborted";
  partial?: ToolResult;
  result?: ToolResult;
  durationMs?: number;
};

export type Block =
  | { kind: "text"; text: string; done: boolean }
  | { kind: "thinking"; text: string; done: boolean }
  | { kind: "tool"; toolCallId: string };

export type UserItem = { kind: "user"; key: string; text: string };
export type AssistantItem = {
  kind: "assistant";
  key: string;
  model: string;
  blocks: Block[];
  stopReason?: string;
  errorMessage?: string;
  usage?: AssistantMessage["usage"];
};
export type Item = UserItem | AssistantItem;

export type SessionView = {
  items: Item[];
  tools: Record<string, ToolView>;
  running: boolean; // agent_start … agent_settled 之间
  turn: number; // 本次运行的第几个回合
  startedAt?: number; // 本次运行开始的时间（事件里的 at）
  streaming?: "thinking" | "text" | "tool"; // 正在流式输出的块类型（顶部的进度提示用）
  lastEventId: number;
  lastSettled?: { aborted: boolean; errorMessage?: string };
};

export const initialView: SessionView = { items: [], tools: {}, running: false, turn: 0, lastEventId: 0 };

const textOf = (content: Content[]) =>
  content.map((c) => (c.type === "text" ? c.text : "")).join("");

const pretty = (v: unknown) => {
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
};

/** 替换最后一个 item（必须是正在流式输出的 assistant 消息）。 */
function updateLastAssistant(s: SessionView, f: (a: AssistantItem) => AssistantItem): SessionView {
  const last = s.items[s.items.length - 1];
  if (!last || last.kind !== "assistant") return s;
  return { ...s, items: [...s.items.slice(0, -1), f(last)] };
}

function updateTool(s: SessionView, id: string, f: (t: ToolView) => ToolView): SessionView {
  const t = s.tools[id];
  if (!t) return s;
  return { ...s, tools: { ...s.tools, [id]: f(t) } };
}

/** 处理 message_update 里的块事件。块按 contentIndex 0、1、2… 依次出现，所以 blocks[contentIndex] 就是它。 */
function applyBlockEvent(s: SessionView, ev: BlockEvent): SessionView {
  const i = ev.contentIndex;
  switch (ev.type) {
    case "text_start":
    case "thinking_start": {
      const kind = ev.type === "text_start" ? "text" : "thinking";
      const next = updateLastAssistant(s, (a) => {
        const blocks = a.blocks.slice();
        blocks[i] = { kind, text: "", done: false };
        return { ...a, blocks };
      });
      return { ...next, streaming: kind };
    }
    case "text_delta":
    case "thinking_delta":
      return updateLastAssistant(s, (a) => {
        const b = a.blocks[i];
        if (!b || b.kind === "tool") return a;
        const blocks = a.blocks.slice();
        blocks[i] = { ...b, text: b.text + (ev.delta ?? "") };
        return { ...a, blocks };
      });
    case "text_end":
    case "thinking_end":
      return updateLastAssistant(s, (a) => {
        const b = a.blocks[i];
        if (!b || b.kind === "tool") return a;
        const blocks = a.blocks.slice();
        blocks[i] = { ...b, text: ev.content ?? b.text, done: true };
        return { ...a, blocks };
      });
    case "toolcall_start": {
      const id = ev.toolCall?.id ?? `call-${i}`;
      const next = updateLastAssistant(s, (a) => {
        const blocks = a.blocks.slice();
        blocks[i] = { kind: "tool", toolCallId: id };
        return { ...a, blocks };
      });
      return {
        ...next,
        streaming: "tool",
        tools: { ...next.tools, [id]: { id, name: ev.toolCall?.name ?? "?", argsText: "", status: "pending" } },
      };
    }
    case "toolcall_delta": {
      const last = s.items[s.items.length - 1];
      const b = last?.kind === "assistant" ? last.blocks[i] : undefined;
      if (!b || b.kind !== "tool") return s;
      return updateTool(s, b.toolCallId, (t) => ({ ...t, argsText: t.argsText + (ev.delta ?? "") }));
    }
    case "toolcall_end": {
      const tc = ev.toolCall;
      if (!tc) return s;
      return updateTool(s, tc.id, (t) => ({ ...t, args: tc.arguments, argsText: pretty(tc.arguments) }));
    }
  }
}

/** message_end 带的是消息的最终权威版本：用它整个替换流式拼出来的内容（契约里的要求）。 */
function finalizeAssistant(s: SessionView, m: AssistantMessage): SessionView {
  let tools = s.tools;
  const blocks: Block[] = m.content.flatMap((c): Block[] => {
    switch (c.type) {
      case "text":
        return [{ kind: "text", text: c.text, done: true }];
      case "thinking":
        return [{ kind: "thinking", text: c.thinking, done: true }];
      case "toolCall": {
        const prev: ToolView = tools[c.id] ?? { id: c.id, name: c.name, status: "pending", argsText: "" };
        tools = { ...tools, [c.id]: { ...prev, args: c.arguments, argsText: pretty(c.arguments) } };
        return [{ kind: "tool", toolCallId: c.id }];
      }
      default:
        return [];
    }
  });
  const next = updateLastAssistant({ ...s, tools }, (a) => ({
    ...a,
    blocks,
    stopReason: m.stopReason,
    errorMessage: m.errorMessage,
    usage: m.usage,
  }));
  return { ...next, streaming: undefined };
}

function reduceEvent(s: SessionView, ev: AgentEvent, at: number, key: string): SessionView {
  switch (ev.type) {
    case "agent_start":
      return { ...s, running: true, turn: 0, startedAt: at, lastSettled: undefined };
    case "turn_start":
      return { ...s, turn: s.turn + 1 };
    case "message_start": {
      const m = ev.message;
      if (m.role === "user") return { ...s, items: [...s.items, { kind: "user", key, text: textOf(m.content) }] };
      if (m.role === "assistant") return { ...s, items: [...s.items, { kind: "assistant", key, model: m.model, blocks: [] }] };
      return s; // toolResult：工具卡片已经由 tool_execution_* 事件画好了
    }
    case "message_update":
      return applyBlockEvent(s, ev.assistantMessageEvent);
    case "message_end":
      return ev.message.role === "assistant" ? finalizeAssistant(s, ev.message) : s;
    case "tool_execution_start":
      return updateTool(s, ev.toolCallId, (t) => ({ ...t, status: "running", args: ev.args, argsText: pretty(ev.args) }));
    case "tool_approval_request":
      return updateTool(s, ev.toolCallId, (t) => ({ ...t, status: "waiting", approval: "pending" }));
    case "tool_approval_resolved":
      return updateTool(s, ev.toolCallId, (t) => ({
        ...t,
        approval: ev.decision,
        status: ev.decision === "once" || ev.decision === "always" ? "running" : t.status,
      }));
    case "tool_execution_update":
      return updateTool(s, ev.toolCallId, (t) => ({ ...t, partial: ev.partialResult }));
    case "tool_execution_end":
      return updateTool(s, ev.toolCallId, (t) => ({
        ...t,
        status: ev.isError ? "error" : "success",
        result: ev.result,
        durationMs: ev.durationMs,
        partial: undefined,
      }));
    case "agent_end":
      return { ...s, streaming: undefined };
    case "agent_settled":
      return { ...s, running: false, streaming: undefined, lastSettled: { aborted: ev.aborted, errorMessage: ev.errorMessage } };
    case "turn_end":
    case "request_sent":
      return s;
    default:
      return s; // 不认识的事件（以后的阶段新增的）：忽略，而不是报错
  }
}

/** reduce 处理一个 Envelope。id 不大于已处理的最后一个时直接忽略：断线重连时可能收到重复的事件。 */
export function reduce(s: SessionView, env: Envelope): SessionView {
  if (env.id <= s.lastEventId) return s;
  const next = reduceEvent(s, env.event, env.at, `e${env.id}`);
  return { ...next, lastEventId: env.id };
}

/** 工具结果的文字部分。 */
export function resultText(r?: ToolResult): string {
  return r ? textOf(r.content ?? []) : "";
}
