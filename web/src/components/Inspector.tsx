// Inspector：把 agent 的内部变成可见的（路线图阶段 7，goPi 的学习核心）。放在右栏的"Inspector"页里。
//
// 四个小页，数据全部来自同一条事件流（useGopi 把收到的每个 Envelope 按顺序存在 log 里）：
//   - 事件：完整的事件流，按类型筛选；message_update（delta）默认隐藏，连续的 delta 折叠成一行；
//   - 请求：每次请求模型时实际发出的请求体（request_sent，经过 convertToLlm 和 provider 转换之后）；
//   - 响应：每次请求收到的原始流（response_raw，Anthropic 的 SSE 事件；演示模式是假 provider 的事件）；
//   - 用量：上面是当前上下文占了窗口的多少（GET stats，和自动压缩用的同一个估计），下面是每条 assistant
//     消息的 usage（input / cacheRead / cacheWrite / output）和会话累计消耗、缓存命中率。两者不是一回事：
//     累计消耗把每次请求的输入都算一遍，上下文只看"下一次请求要发多少"。

import { useEffect, useMemo, useState } from "react";
import type { SessionStats } from "../api";
import type { AssistantMessage, Envelope, Message, Usage } from "../state/events";
import { cn } from "./beui/lib/utils";

export type InspectorTab = "events" | "request" | "response" | "usage";
type Kind = "agent" | "turn" | "message" | "delta" | "tool" | "session" | "gopi";

const KINDS: { kind: Kind; label: string; color: string }[] = [
  { kind: "agent", label: "agent", color: "--k-agent" },
  { kind: "turn", label: "turn", color: "--k-turn" },
  { kind: "message", label: "message", color: "--k-message" },
  { kind: "delta", label: "delta", color: "--k-delta" },
  { kind: "tool", label: "tool", color: "--k-tool" },
  { kind: "session", label: "会话", color: "--k-session" },
  { kind: "gopi", label: "goPi", color: "--k-gopi" },
];

// 会话层面的事件（由 AgentSession / 运行时发出，不属于某一个回合）。
const SESSION_EVENTS = new Set(["session_loaded", "compaction_start", "compaction_end", "auto_retry_start", "auto_retry_end", "queue_update"]);

function kindOf(type: string): Kind {
  if (type === "message_update") return "delta";
  if (SESSION_EVENTS.has(type)) return "session";
  if (type.startsWith("agent_")) return "agent";
  if (type.startsWith("turn_")) return "turn";
  if (type.startsWith("message_")) return "message";
  if (type.startsWith("tool_execution")) return "tool";
  return "gopi"; // request_sent、response_raw、tool_approval_*、agent_settled 以外的 goPi 扩展
}

/** 事件列表里一行的说明：类型，加上最有用的一个字段。 */
function labelOf(ev: Envelope["event"]): string {
  const e = ev as Record<string, unknown> & { type: string };
  if (e.type === "message_update") return `${e.type} · ${(e.assistantMessageEvent as { type: string }).type}`;
  const m = e.message as Message | undefined;
  if (m?.role) {
    const stop = m.role === "assistant" && m.stopReason ? ` (${m.stopReason})` : "";
    return `${e.type} · ${m.role}${stop}`;
  }
  if (typeof e.toolName === "string") return `${e.type} · ${e.toolName}${e.decision ? ` · ${e.decision}` : ""}`;
  if (typeof e.reason === "string") return `${e.type} · ${e.reason}`;
  if (typeof e.turn === "number") return `${e.type} · 第 ${e.turn} 次请求`;
  return e.type;
}

const segBtn = (on: boolean) =>
  cn(
    "rounded-md px-2.5 py-1 text-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring",
    on ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground",
  );
const note = "rounded-lg bg-muted/60 px-3 py-2 text-xs leading-relaxed text-muted-foreground";
const pre = "max-h-[60vh] overflow-auto whitespace-pre-wrap break-all rounded-lg border border-border bg-muted/40 p-3 font-mono text-[11.5px] leading-relaxed";

export function Inspector({
  log,
  version,
  tab,
  onTab,
  stats,
  statsKey,
}: {
  log: Envelope[];
  version: number;
  tab: InspectorTab;
  onTab: (t: InspectorTab) => void;
  /** 取当前会话的统计（上下文大小和窗口）；没有时不显示上下文窗口。 */
  stats?: () => Promise<SessionStats | undefined>;
  /** 变了就重新取统计（例如换了模型，窗口跟着变）。 */
  statsKey?: string;
}) {
  const tabs: { id: InspectorTab; label: string }[] = [
    { id: "events", label: `事件 ${log.length}` },
    { id: "request", label: "请求" },
    { id: "response", label: "响应" },
    { id: "usage", label: "用量" },
  ];
  return (
    <div className="flex flex-col gap-3">
      <div role="tablist" aria-label="Inspector" className="flex w-fit rounded-lg bg-muted p-0.5">
        {tabs.map((t) => (
          <button key={t.id} type="button" role="tab" aria-selected={tab === t.id} onClick={() => onTab(t.id)} className={segBtn(tab === t.id)}>
            {t.label}
          </button>
        ))}
      </div>
      {tab === "events" && <EventsPanel log={log} version={version} />}
      {tab === "request" && <RequestPanel log={log} version={version} />}
      {tab === "response" && <ResponsePanel log={log} version={version} />}
      {tab === "usage" && <UsagePanel log={log} version={version} stats={stats} statsKey={statsKey} />}
    </div>
  );
}

// ---------- 事件 ----------

type Row = { kind: "event"; env: Envelope; k: Kind } | { kind: "fold"; id: number; count: number };

function EventsPanel({ log, version }: { log: Envelope[]; version: number }) {
  const [visible, setVisible] = useState<Set<Kind>>(() => new Set(KINDS.map((k) => k.kind).filter((k) => k !== "delta")));
  const [open, setOpen] = useState<Set<number>>(new Set());
  const toggleKind = (k: Kind) =>
    setVisible((s) => {
      const n = new Set(s);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });

  // 隐藏 delta 时，连续的 delta 折叠成一行"… N 个 message_update"，序号的跳跃有交代。
  const rows = useMemo(() => {
    const out: Row[] = [];
    for (const env of log) {
      const k = kindOf(env.event.type);
      if (!visible.has(k)) {
        if (k !== "delta") continue;
        const last = out[out.length - 1];
        if (last?.kind === "fold") last.count++;
        else out.push({ kind: "fold", id: env.id, count: 1 });
        continue;
      }
      out.push({ kind: "event", env, k });
    }
    return out;
    // version：log 是同一个数组（原地追加），靠它通知"有新事件了"。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [log, version, visible]);

  return (
    <section aria-label="事件" className="flex flex-col gap-2">
      <div role="group" aria-label="按类型筛选事件" className="flex flex-wrap gap-1.5">
        {KINDS.map((k) => (
          <button
            key={k.kind}
            type="button"
            aria-pressed={visible.has(k.kind)}
            onClick={() => toggleKind(k.kind)}
            className={cn(
              "inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-[11px] outline-none focus-visible:ring-2 focus-visible:ring-ring",
              visible.has(k.kind) ? "border-border text-foreground" : "border-transparent text-muted-foreground opacity-60",
            )}
          >
            <i className="size-2 rounded-full" style={{ background: `var(${k.color})` }} />
            {k.label}
          </button>
        ))}
      </div>
      {log.length === 0 && <p className={note}>还没有事件。发一条消息，这里会按顺序列出 agent 发出的每个事件。</p>}
      <ol className="flex flex-col font-mono text-xs">
        {rows.map((r) =>
          r.kind === "fold" ? (
            <li key={`f${r.id}`} className="border-b border-border/60">
              <button type="button" title="显示 delta 事件" onClick={() => toggleKind("delta")} className="flex w-full items-baseline gap-2 px-1 py-1 text-left text-muted-foreground hover:bg-muted">
                <span className="w-12 flex-none text-right">#{r.id}</span>
                <span className="flex-1 truncate">… {r.count} 个 message_update（delta）</span>
                <span className="text-[10px]">显示</span>
              </button>
            </li>
          ) : (
            <li key={r.env.id} className="border-b border-border/60">
              <button
                type="button"
                aria-expanded={open.has(r.env.id)}
                onClick={() =>
                  setOpen((s) => {
                    const n = new Set(s);
                    if (n.has(r.env.id)) n.delete(r.env.id);
                    else n.add(r.env.id);
                    return n;
                  })
                }
                className="flex w-full items-baseline gap-2 px-1 py-1 text-left outline-none hover:bg-muted focus-visible:bg-muted"
              >
                <span className="w-12 flex-none text-right text-muted-foreground">#{r.env.id}</span>
                <i className="size-1.5 flex-none self-center rounded-full" style={{ background: `var(--k-${r.k})` }} />
                <span className="flex-1 truncate">{labelOf(r.env.event)}</span>
                <span className="flex-none text-[10px] text-muted-foreground">{clock(r.env.at)}</span>
              </button>
              {open.has(r.env.id) && <pre className={cn(pre, "mb-1 max-h-72 rounded-md")}>{JSON.stringify(r.env.event, null, 2)}</pre>}
            </li>
          ),
        )}
      </ol>
    </section>
  );
}

// ---------- 请求和响应 ----------

type RequestEvent = { type: "request_sent"; turn: number; provider: string; body: unknown };
type RawEvent = { type: "response_raw"; turn: number; provider: string; events: { event: string; data: string }[]; truncated?: boolean };

/** 取出某种事件，连同它的 Envelope id（用来在两个小页之间对应同一次请求）。被裁掉的（omitted）不算。 */
function pick<T>(log: Envelope[], type: string): { id: number; ev: T }[] {
  return log.filter((e) => e.event.type === type && !("omitted" in e.event && e.event.omitted)).map((e) => ({ id: e.id, ev: e.event as unknown as T }));
}

function Picker({ count, selected, onSelect }: { count: number; selected: number; onSelect: (i: number) => void }) {
  if (count === 0) return null;
  return (
    <div className="flex flex-wrap gap-1" role="group" aria-label="选择第几次请求">
      {Array.from({ length: count }, (_, i) => (
        <button
          key={i}
          type="button"
          aria-pressed={i === selected}
          onClick={() => onSelect(i)}
          className={cn("min-w-7 rounded-md border px-1.5 py-0.5 font-mono text-xs", i === selected ? "border-primary text-primary" : "border-border text-muted-foreground hover:text-foreground")}
        >
          {i + 1}
        </button>
      ))}
    </div>
  );
}

function RequestPanel({ log, version }: { log: Envelope[]; version: number }) {
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const reqs = useMemo(() => pick<RequestEvent>(log, "request_sent"), [log, version]);
  const [sel, setSel] = useState<number>();
  const i = sel ?? reqs.length - 1; // 没选过就看最新的一次
  const r = reqs[i];
  return (
    <section aria-label="请求" className="flex flex-col gap-2">
      <p className={note}>
        每次请求模型时真正发出去的内容：消息经过 <code>convertToLlm</code>、<code>transformMessages</code> 和 provider 的转换之后的请求体。
      </p>
      <Picker count={reqs.length} selected={i} onSelect={setSel} />
      {r ? (
        <pre className={pre}>{`#${r.id} · ${r.ev.provider} · 本次运行的第 ${r.ev.turn} 次请求\n\n${JSON.stringify(r.ev.body, null, 2)}`}</pre>
      ) : (
        <p className={note}>还没有请求。发送一条消息后，这里会显示每次实际发给模型的请求体（从这次打开服务算起；恢复的会话里更早的请求没有记录）。</p>
      )}
    </section>
  );
}

function ResponsePanel({ log, version }: { log: Envelope[]; version: number }) {
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const resps = useMemo(() => pick<RawEvent>(log, "response_raw"), [log, version]);
  const [sel, setSel] = useState<number>();
  const i = sel ?? resps.length - 1;
  const r = resps[i];
  const text = useMemo(() => (r ? r.ev.events.map((e) => `event: ${e.event}\ndata: ${e.data}\n`).join("\n") : ""), [r]);
  return (
    <section aria-label="响应" className="flex flex-col gap-2">
      <p className={note}>
        provider 收到的原始流，一个事件一段（Anthropic 是 SSE 的 <code>event</code> 和 <code>data</code>）。<code>ai</code> 层把它们翻译成 <code>message_update</code>。
      </p>
      <Picker count={resps.length} selected={i} onSelect={setSel} />
      {r ? (
        <pre className={pre}>{`#${r.id} · ${r.ev.provider} · 本次运行的第 ${r.ev.turn} 次请求 · ${r.ev.events.length} 个事件${r.ev.truncated ? "（太长，只保留了前面的部分）" : ""}\n\n${text}`}</pre>
      ) : (
        <p className={note}>还没有响应。每次回复结束后，这里会显示它的原始流。</p>
      )}
    </section>
  );
}

// ---------- 用量 ----------

const fmtTok = (n: number) => n.toLocaleString("en-US");
const fmtK = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(n >= 100000 ? 0 : 1)}k` : String(n));

function UsagePanel({
  log,
  version,
  stats,
  statsKey,
}: {
  log: Envelope[];
  version: number;
  stats?: () => Promise<SessionStats | undefined>;
  statsKey?: string;
}) {
  // 每条 assistant 消息一行：恢复的会话里的（session_loaded 带来的）也算，标上"恢复"。
  const { rows, sum } = useMemo(() => {
    const out: { id: string; restored: boolean; model: string; u: Usage }[] = [];
    let sum = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 };
    const accumulate = (u: Usage) => {
      sum.input += u.input;
      sum.output += u.output;
      sum.cacheRead += u.cacheRead;
      sum.cacheWrite += u.cacheWrite;
    };
    for (const env of log) {
      const ev = env.event;
      const add = (m: AssistantMessage, restored: boolean, id: string) => {
        if (!m.usage || (m.stopReason === "aborted" && m.usage.input + m.usage.output === 0)) return;
        out.push({ id, restored, model: m.model, u: m.usage });
      };
      if (ev.type === "session_loaded") {
        out.length = 0; // session_loaded 之后的界面从它带来的消息重建，用量也一样
        sum = ev.usage ? { ...ev.usage } : { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 };
        ev.messages.forEach((m, k) => m.role === "assistant" && add(m, true, `${env.id}-${k}`));
        ev.compactionUsage?.forEach((u, k) => out.push({ id: `${env.id}-c${k}`, restored: true, model: "压缩摘要", u }));
        if (!ev.usage) out.forEach((row) => accumulate(row.u));
      } else if (ev.type === "message_end" && ev.message.role === "assistant") {
        add(ev.message, false, String(env.id));
        if (ev.message.usage) accumulate(ev.message.usage);
      } else if (ev.type === "compaction_end" && ev.result?.usage) {
        accumulate(ev.result.usage);
        out.push({ id: String(env.id), restored: false, model: "压缩摘要", u: ev.result.usage });
      }
    }
    return { rows: out, sum };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [log, version]);
  // 上下文会变的时刻（消息写进会话文件、压缩、重载、一次运行结束）：数一数，数字变了就重新取统计。
  const changes = useMemo(
    () => log.filter((e) => ["message_end", "compaction_end", "session_loaded", "agent_settled"].includes(e.event.type)).length,
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [log, version],
  );
  const context = stats && <ContextMeter stats={stats} refresh={`${statsKey ?? ""}|${changes}`} />;

  if (rows.length === 0 && sum.input + sum.output + sum.cacheRead + sum.cacheWrite === 0) {
    return (
      <section aria-label="用量" className="flex flex-col gap-3">
        {context}
        <p className={note}>还没有回复。每次回复结束后，这里会累计 token 用量。</p>
      </section>
    );
  }
  const prompt = sum.input + sum.cacheRead + sum.cacheWrite;
  const total = prompt + sum.output || 1;
  const parts: [keyof typeof sum, string][] = [
    ["input", "--c-input"],
    ["cacheRead", "--c-cache-read"],
    ["cacheWrite", "--c-cache-write"],
    ["output", "--c-output"],
  ];
  return (
    <section aria-label="用量" className="flex flex-col gap-3">
      {context}
      <h3 className="text-xs font-medium text-muted-foreground">累计消耗（每次请求的输入都算一遍）</h3>
      <div className="grid grid-cols-3 gap-2">
        <Kpi label="输入" value={fmtK(prompt)} sub="会话累计" />
        <Kpi label="缓存命中" value={`${prompt ? ((sum.cacheRead / prompt) * 100).toFixed(1) : 0}%`} sub="输入中读缓存的比例" />
        <Kpi label="输出" value={fmtK(sum.output)} sub={`合计 ${fmtK(prompt + sum.output)}`} />
      </div>
      <div className="flex h-2 overflow-hidden rounded-full bg-muted">
        {parts.map(([k, c]) => (
          <i key={k} style={{ width: `${(sum[k] / total) * 100}%`, background: `var(${c})` }} title={`${k}: ${fmtTok(sum[k])}`} />
        ))}
      </div>
      <div className="flex flex-wrap gap-3 font-mono text-[11px] text-muted-foreground">
        {parts.map(([k, c]) => (
          <span key={k} className="inline-flex items-center gap-1">
            <i className="size-2 rounded-sm" style={{ background: `var(${c})` }} />
            {k}
          </span>
        ))}
      </div>
      <div className="overflow-x-auto">
        <table className="w-full border-collapse font-mono text-[11px] tabular-nums">
          <thead className="text-muted-foreground">
            <tr className="border-b border-border">
              {["请求", "input", "cacheRead", "cacheWrite", "output"].map((h, i) => (
                <th key={h} className={cn("px-1.5 py-1 font-normal", i === 0 ? "text-left" : "text-right")}>
                  {h}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={r.id} title={r.model} className="border-b border-border/50">
                <td className="px-1.5 py-1">
                  {i + 1}
                  {r.model === "压缩摘要" && " · 压缩"}
                  {r.restored && " · 恢复"}
                </td>
                <td className="px-1.5 py-1 text-right">{fmtTok(r.u.input)}</td>
                <td className="px-1.5 py-1 text-right">{fmtTok(r.u.cacheRead)}</td>
                <td className="px-1.5 py-1 text-right">{fmtTok(r.u.cacheWrite)}</td>
                <td className="px-1.5 py-1 text-right">{fmtTok(r.u.output)}</td>
              </tr>
            ))}
          </tbody>
          <tfoot className="font-semibold">
            <tr>
              <td className="px-1.5 py-1">会话累计</td>
              <td className="px-1.5 py-1 text-right">{fmtTok(sum.input)}</td>
              <td className="px-1.5 py-1 text-right">{fmtTok(sum.cacheRead)}</td>
              <td className="px-1.5 py-1 text-right">{fmtTok(sum.cacheWrite)}</td>
              <td className="px-1.5 py-1 text-right">{fmtTok(sum.output)}</td>
            </tr>
          </tfoot>
        </table>
      </div>
      <p className={note}>goPi 没有模型价格表，所以不算费用。从第二次请求起，cacheRead 是命中缓存的前缀（system、工具定义、之前的消息）。</p>
    </section>
  );
}

/**
 * 上下文窗口：下一次请求大约要发多少 token，占模型窗口的多少，离自动压缩还有多远。
 * 数字来自 GET /api/sessions/{id}/stats，也就是 compaction.EstimateSessionContextTokens（最近一次可信的
 * assistant usage，加上它之后的消息按 字符数/4 估计）——和自动压缩判断阈值用的是同一个数（pi 的 estimateProjectedContextTokens）。
 */
function ContextMeter({ stats, refresh }: { stats: () => Promise<SessionStats | undefined>; refresh: string }) {
  const [st, setSt] = useState<SessionStats>();
  useEffect(() => {
    let stale = false;
    stats().then((s) => !stale && setSt(s));
    return () => {
      stale = true; // 换了会话或又有新变化：旧请求的结果不要覆盖新的
    };
  }, [stats, refresh]);

  if (!st) return null;
  const { contextTokens: used, contextWindow: win, reserveTokens: reserve } = st;
  if (!win) {
    return <Kpi label="上下文" value={fmtK(used)} sub="模型的上下文窗口未知" />;
  }
  const pct = (used / win) * 100;
  const threshold = win - reserve; // 超过它就自动压缩（compaction.ShouldCompact）
  const over = used > threshold;
  const color = over ? "var(--destructive, #dc2626)" : pct >= 60 ? "var(--c-cache-write)" : "var(--c-input)";
  return (
    <div className="flex flex-col gap-1.5 rounded-lg border border-border px-2.5 py-2">
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-[11px] text-muted-foreground">上下文窗口</span>
        <span className="font-mono text-[11px] tabular-nums text-muted-foreground">{pct.toFixed(1)}%</span>
      </div>
      <b className="font-mono text-base tabular-nums">
        {fmtK(used)} <span className="font-normal text-muted-foreground">/ {fmtK(win)}</span>
      </b>
      <div className="relative h-2 overflow-hidden rounded-full bg-muted" role="meter" aria-valuemin={0} aria-valuemax={win} aria-valuenow={used} aria-label="上下文占用">
        <i className="absolute inset-y-0 left-0" style={{ width: `${Math.min(pct, 100)}%`, background: color }} />
        {reserve > 0 && threshold > 0 && (
          <i className="absolute inset-y-0 w-px bg-foreground/60" style={{ left: `${(threshold / win) * 100}%` }} title={`自动压缩阈值：${fmtTok(threshold)}`} />
        )}
      </div>
      <span className="text-[10px] leading-relaxed text-muted-foreground">
        {st.autoCompaction
          ? over
            ? `已超过自动压缩阈值 ${fmtK(threshold)}，下一次发消息前会先压缩`
            : `竖线是自动压缩阈值（窗口 − ${fmtK(reserve)}），还剩约 ${fmtK(threshold - used)}`
          : "自动压缩已关闭，快满时请手动压缩"}
        {" · 估计值：最近一次回复的 usage，加上之后的消息按 字符数/4"}
      </span>
    </div>
  );
}

function Kpi({ label, value, sub }: { label: string; value: string; sub: string }) {
  return (
    <div className="flex flex-col gap-0.5 rounded-lg border border-border px-2.5 py-2">
      <span className="text-[11px] text-muted-foreground">{label}</span>
      <b className="font-mono text-base tabular-nums">{value}</b>
      <span className="truncate text-[10px] text-muted-foreground" title={sub}>
        {sub}
      </span>
    </div>
  );
}

/** 事件的时间：时:分:秒.毫秒（本地时间）。 */
function clock(at: number): string {
  const d = new Date(at);
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}
