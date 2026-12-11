// 界面 = reduce(事件)：界面上显示的一切都由事件流算出来，前端从不去问 agent "你现在是什么状态"。
//
// reduce 是纯函数：同样的事件序列永远得到同样的界面状态。所以
//   - 刷新页面后，从头回放事件（SSE 从第 1 个事件开始补发）就能还原整个对话；
//   - 测试只要把 protocol/testdata 里的 golden 事件流喂进来，检查结果（reducer.test.ts）。
//
// 状态是不可变的：每个事件返回一个新对象（只复制改动到的那部分），React 用引用比较就知道哪里要重绘。
//
// 从磁盘恢复的会话，第一个事件是 session_loaded：它带的是消息（结果），不是生成消息的过程，
// fromMessages 把消息直接变成界面状态。之后的事件照常增量处理。

import { COMPACTION_SUMMARY_PREFIX, COMPACTION_SUMMARY_SUFFIX, type AgentEvent, type AssistantMessage, type BlockEvent, type Content, type Envelope, type HistoryPage, type ImageContent, type Message, type ToolResult, type UserMessage } from "./events";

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

/** timestamp 是消息自己的时间戳：分支（"从这里重新编辑"）时用它指明是哪一条。 */
/** images 只在消息带图片时才有（服务器缩放过的版本）。 */
export type UserItem = { kind: "user"; key: string; text: string; timestamp: number; images?: ImageContent[] };
export type AssistantItem = {
  kind: "assistant";
  key: string;
  model: string;
  blocks: Block[];
  stopReason?: string;
  errorMessage?: string;
  usage?: AssistantMessage["usage"];
};
/** 对话里的一行提示（目前只有自动重试用）。 */
/** detail：可以展开看的全文（压缩摘要）；restore：可以放回输入框的文字（没送出去的排队消息）。 */
export type NoticeItem = { kind: "notice"; key: string; tone: "warn" | "ok" | "error"; text: string; detail?: string; restore?: string; retry?: boolean };
/**
 * 一个任务（一次运行：agent_start 到 agent_settled，中间的自动重试、插话、追加都算在内）用了多久，
 * 显示在任务最后面。实时的从事件的 at 算；恢复的会话从 session_loaded 的 taskDurations 来。
 * outcome：任务被中断或出错结束（只有实时的知道；恢复的会话看不出来）。
 */
/** waitMs：其中等用户审批的时间（实时的任务才有；恢复的会话只知道总时长）。 */
export type DurationItem = { kind: "duration"; key: string; ms: number; outcome?: "aborted" | "error"; waitMs?: number };
export type Item = UserItem | AssistantItem | NoticeItem | DurationItem;

/** 正在等待的自动重试（auto_retry_start 之后、重试的那次运行开始之前）。 */
export type RetryView = { attempt: number; maxAttempts: number; until: number; errorMessage: string };

export type SessionView = {
  items: Item[];
  tools: Record<string, ToolView>;
  running: boolean; // agent_start … agent_settled 之间
  turn: number; // 本次运行的第几个回合
  startedAt?: number; // 本次运行开始的时间（事件里的 at）
  taskStartedAt?: number; // 本次任务开始的时间：和 startedAt 不同，自动重试的 agent_start 不会重置它
  // 本次任务里等审批的时间：审批一次只问一个（ApprovalGate），所以一个起点就够。"用时"里把它单独标出来，
  // 不然一个 2 秒的任务等了 5 分钟审批，看起来就像跑了 5 分钟（2026-11-15 设计检查）。
  approvalWaitMs?: number;
  approvalSince?: number;
  streaming?: "thinking" | "text" | "tool"; // 正在流式输出的块类型（顶部的进度提示用）
  lastEventId: number;
  before?: string;
  historyRevision?: number;
  lastSettled?: { aborted: boolean; errorMessage?: string };
  retry?: RetryView; // 正在等待重试
  compacting?: string; // 正在压缩（值是原因）
  queue: { steering: string[]; followUp: string[] }; // 等着送进对话的插话和追加（输入框上方显示）
};

export const initialView: SessionView = { items: [], tools: {}, running: false, turn: 0, lastEventId: 0, queue: { steering: [], followUp: [] } };

/** 结束一段审批等待：把从 approvalSince 到 at 的时间加进 approvalWaitMs。 */
function waited(s: SessionView, at: number): SessionView {
  if (s.approvalSince === undefined) return s;
  return { ...s, approvalWaitMs: (s.approvalWaitMs ?? 0) + Math.max(0, at - s.approvalSince), approvalSince: undefined };
}

const textOf = (content: Content[]) =>
  content.map((c) => (c.type === "text" ? c.text : "")).join("");

const pretty = (v: unknown) => {
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
};

/** 压缩摘要消息里的摘要；不是摘要消息时返回 undefined。 */
export function summaryOf(text: string): string | undefined {
  if (!text.startsWith(COMPACTION_SUMMARY_PREFIX) || !text.endsWith(COMPACTION_SUMMARY_SUFFIX)) return undefined;
  return text.slice(COMPACTION_SUMMARY_PREFIX.length, text.length - COMPACTION_SUMMARY_SUFFIX.length);
}

const seconds = (ms: number) => (ms / 1000).toFixed(ms % 1000 === 0 ? 0 : 1);

/** 把一条 assistant 消息的内容变成块；toolCall 块同时登记到 tools 里。 */
function blocksOf(m: AssistantMessage, tools: Record<string, ToolView>): { blocks: Block[]; tools: Record<string, ToolView> } {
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
  return { blocks, tools };
}

/** userItem 把用户消息变成界面上的一条：文字，加上带着的图片（没有图片时不写 images）。 */
function userItem(key: string, m: UserMessage): UserItem {
  const images = m.content.filter((c): c is ImageContent => c.type === "image");
  const item: UserItem = { kind: "user", key, text: textOf(m.content), timestamp: m.timestamp };
  if (images.length) item.images = images;
  return item;
}

/**
 * fromMessages 从一组消息直接得到界面状态（session_loaded 用）：用户消息、assistant 回复按顺序排开，
 * 工具卡片的结果从对应的 toolResult 消息里取。恢复出来的工具都已经结束了：有结果的按 isError 显示成功或失败，
 * 没有结果的（那条回复出错或被中断了，工具根本没执行）显示为失败。
 */
export function fromMessages(
  messages: Message[],
  durations: Record<string, number> = {},
  messageIds?: string[],
  durationAfter?: Record<string, number>,
): Pick<SessionView, "items" | "tools"> {
  const items: Item[] = [];
  let tools: Record<string, ToolView> = {};
  // 用时显示在一个任务的最后面，也就是下一个开始任务的用户消息之前（或者全部消息之后）。
  // durations 的键是开始任务的用户消息的 timestamp；插话、追加的用户消息不在里面，所以不会打断任务。
  // 值为 0 的（还没有回复的任务）不显示，但仍然标出新任务的开始。
  let pending: { key: string; ms: number } | undefined;
  const flush = () => {
    if (pending && pending.ms > 0) items.push({ kind: "duration", key: `${pending.key}-t`, ms: pending.ms });
    pending = undefined;
  };
  messages.forEach((m, i) => {
    const id = messageIds?.[i];
    const key = id === undefined ? `h${i}` : `h:${id}`;
    if (m.role === "user") {
      const text = textOf(m.content);
      const summary = summaryOf(text);
      const ms = durations[String(m.timestamp)];
      if (summary === undefined && ms !== undefined) {
        flush();
        pending = { key, ms };
      }
      if (summary !== undefined) items.push({ kind: "notice", key, tone: "ok", text: "之前的对话已压缩成摘要", detail: summary });
      else items.push(userItem(key, m));
    } else if (m.role === "assistant") {
      const r = blocksOf(m, tools);
      tools = r.tools;
      items.push({ kind: "assistant", key, model: m.model, blocks: r.blocks, stopReason: m.stopReason, errorMessage: m.errorMessage, usage: m.usage });
    } else {
      const t = tools[m.toolCallId];
      if (t) tools = { ...tools, [t.id]: { ...t, status: m.isError ? "error" : "success", result: { content: m.content, details: m.details } } };
    }
    if (id !== undefined && durationAfter?.[id]) {
      items.push({ kind: "duration", key: `${key}-t`, ms: durationAfter[id] });
    }
  });
  flush();
  for (const [id, t] of Object.entries(tools)) {
    if (t.status === "pending") tools = { ...tools, [id]: { ...t, status: "error" } };
  }
  return { items, tools };
}

export function prependHistory(s: SessionView, before: string, page: HistoryPage): SessionView {
  if (s.before !== before) return s;
  const older = fromMessages(page.messages, undefined, page.messageIds, page.durationAfter);
  return { ...s, before: page.before, items: [...older.items, ...s.items], tools: { ...older.tools, ...s.tools } };
}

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
  const { blocks, tools } = blocksOf(m, s.tools);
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
    case "session_loaded":
      return {
        ...initialView,
        ...fromMessages(ev.messages, ev.taskDurations, ev.messageIds, ev.durationAfter),
        before: ev.before,
        historyRevision: (s.historyRevision ?? 0) + 1,
      };
    case "agent_start":
      // 自动重试会再发一次 agent_start（同一个任务里），所以任务的开始时间只在第一次记。
      return { ...s, running: true, turn: 0, startedAt: at, taskStartedAt: s.taskStartedAt ?? at, lastSettled: undefined, retry: undefined };
    case "turn_start":
      return { ...s, turn: s.turn + 1 };
    case "message_start": {
      const m = ev.message;
      if (m.role === "user") return { ...s, items: [...s.items, userItem(key, m)] };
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
      return updateTool({ ...s, approvalSince: s.approvalSince ?? at }, ev.toolCallId, (t) => ({ ...t, status: "waiting", approval: "pending" }));
    case "tool_approval_resolved":
      return updateTool(waited(s, at), ev.toolCallId, (t) => ({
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
    case "agent_settled": {
      const wait = waited(s, at).approvalWaitMs ?? 0; // 中断时可能还停在审批上
      const settled = { ...s, running: false, streaming: undefined, retry: undefined, compacting: undefined, taskStartedAt: undefined, approvalWaitMs: undefined, approvalSince: undefined, lastSettled: { aborted: ev.aborted, errorMessage: ev.errorMessage } };
      // 只有真的跑过 agent 的操作才算任务（单独的手动压缩没有 agent_start，不显示用时）。
      if (s.taskStartedAt === undefined) return settled;
      const item: DurationItem = { kind: "duration", key, ms: Math.max(0, at - s.taskStartedAt) };
      if (wait >= 1000) item.waitMs = wait;
      if (ev.aborted) item.outcome = "aborted";
      else if (ev.errorMessage) item.outcome = "error";
      return { ...settled, items: [...settled.items, item] };
    }
    case "compaction_start":
      // 手动压缩是一次单独的操作（没有 agent_start），所以这里也要标成"运行中"。
      return { ...s, running: true, compacting: ev.reason, startedAt: s.running ? s.startedAt : at, lastSettled: undefined };
    case "compaction_end": {
      const why = ev.reason === "overflow" ? "上下文超长" : ev.reason === "threshold" ? "上下文快满了" : "手动";
      let item: NoticeItem;
      if (ev.result) {
        const tail = ev.willRetry ? "，接着重试刚才那一轮" : "";
        item = { kind: "notice", key, tone: "ok", text: `已压缩上下文（${why}，压缩前约 ${ev.result.tokensBefore} token）：较早的对话换成了摘要${tail}`, detail: ev.result.summary };
      } else if (ev.aborted) {
        item = { kind: "notice", key, tone: "error", text: "压缩被中断" };
      } else {
        item = { kind: "notice", key, tone: "error", text: `压缩失败：${ev.errorMessage ?? ""}` };
      }
      return { ...s, compacting: undefined, items: [...s.items, item] };
    }
    case "auto_retry_start": {
      // 失败的回复已经显示了"出错"，这里在它下面加一行说明接下来会怎样，顶部的进度条显示倒计时。
      const text = `请求失败，${seconds(ev.delayMs)} 秒后自动重试（第 ${ev.attempt}/${ev.maxAttempts} 次）`;
      return {
        ...s,
        items: [...s.items, { kind: "notice", key, tone: "warn", text, retry: true }],
        retry: { attempt: ev.attempt, maxAttempts: ev.maxAttempts, until: at + ev.delayMs, errorMessage: ev.errorMessage },
      };
    }
    case "auto_retry_end": {
      // 成功时 auto_retry_end 要等重试的那次运行跑完才到，那时后面已经有工具调用和回复了；
      // 追加在最后会让"重试成功"出现在一串工具之后。所以改写最近那条"请求失败，…自动重试"，
      // 让结局写在失败的地方。失败和取消就是运行的结尾，照常追加。
      if (ev.success) {
        let i = s.items.length - 1;
        while (i >= 0 && !(s.items[i].kind === "notice" && (s.items[i] as NoticeItem).retry)) i--;
        if (i >= 0) {
          const items = [...s.items];
          items[i] = { ...(items[i] as NoticeItem), tone: "ok", text: `请求失败，已自动重试，第 ${ev.attempt} 次成功` };
          return { ...s, items, retry: undefined };
        }
      }
      const text = ev.success
        ? `第 ${ev.attempt} 次重试成功`
        : ev.finalError === "Retry cancelled"
          ? "已取消重试"
          : `重试 ${ev.attempt} 次后仍然失败：${ev.finalError ?? ""}`;
      const tone = ev.success ? "ok" : "error";
      return { ...s, items: [...s.items, { kind: "notice", key, tone, text }], retry: undefined };
    }
    case "queue_update": {
      const queue = { steering: ev.steering, followUp: ev.followUp };
      if (!ev.discarded?.length) return { ...s, queue };
      // 没送出去的消息：加一行提示，带"放回输入框"按钮（重放事件时不会自动改输入框）。
      const restore = ev.discarded.join("\n\n");
      const text = `${ev.discarded.length} 条排队的消息没有送出（运行被中断或出错）`;
      return { ...s, queue, items: [...s.items, { kind: "notice", key, tone: "warn", text, restore }] };
    }
    case "turn_end":
    case "request_sent":
    case "response_raw":
      return s; // 只有 Inspector 用
    default:
      return s; // 不认识的事件（以后的阶段新增的）：忽略，而不是报错
  }
}

/**
 * reduce 处理一个 Envelope。id 不大于已处理的最后一个时直接忽略：断线重连时可能收到重复的事件。
 * session_loaded 例外：它总是第 1 个事件，收到它说明服务器重启过、事件重新编号了
 * （浏览器带着上一次启动的 Last-Event-ID 重连，服务器从头补发），这时整个界面按它重建。
 */
export function reduce(s: SessionView, env: Envelope): SessionView {
  if (env.event.type !== "session_loaded" && env.id <= s.lastEventId) return s;
  const next = reduceEvent(s, env.event, env.at, `e${env.id}`);
  return { ...next, lastEventId: env.id };
}

/** 工具结果的文字部分。 */
export function resultText(r?: ToolResult): string {
  return r ? textOf(r.content ?? []) : "";
}
