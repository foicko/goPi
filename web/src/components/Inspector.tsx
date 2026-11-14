// Inspector：把 agent 的内部变成可见的（路线图阶段 7，goPi 的学习核心）。
//
// 四个页签，数据全部来自同一条事件流（App 收到的每个 Envelope 都按顺序存在 log 里）：
//   - 事件：完整的事件流，按类型筛选；message_update（delta）默认隐藏，连续的 delta 折叠成一行；
//   - 请求：每次请求模型时实际发出的请求体（request_sent，经过 convertToLlm 和 provider 转换之后）；
//   - 响应：每次请求收到的原始流（response_raw，Anthropic 的 SSE 事件；演示模式是假 provider 的事件）；
//   - 用量：每条 assistant 消息的 usage（input / cacheRead / cacheWrite / output），缓存命中率。
// 布局和样式沿用原型（web/prototype 的 Inspector）。

import { useMemo, useState } from "react";
import type { AssistantMessage, Envelope, Message, Usage } from "../state/events";
import { Icon } from "./Icon";

type Tab = "events" | "request" | "response" | "usage";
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
  return "gopi"; // request_sent、response_raw、tool_approval_*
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

export function Inspector({ log, version, onClose }: { log: Envelope[]; version: number; onClose: () => void }) {
  const [tab, setTab] = useState<Tab>("events");
  const tabs: { id: Tab; label: string; count?: number }[] = [
    { id: "events", label: "事件", count: log.length },
    { id: "request", label: "请求" },
    { id: "response", label: "响应" },
    { id: "usage", label: "用量" },
  ];
  return (
    <aside className="inspector" id="inspector" aria-label="Inspector">
      <div className="tabs" role="tablist">
        {tabs.map((t) => (
          <button key={t.id} className="tab" role="tab" aria-selected={tab === t.id} tabIndex={tab === t.id ? 0 : -1} onClick={() => setTab(t.id)}>
            {t.label}
            {t.count !== undefined && <span className="count">{t.count}</span>}
          </button>
        ))}
        <span className="spacer" />
        <button className="icon-btn" type="button" aria-label="关闭 Inspector" title="关闭（Alt+I）" onClick={onClose}><Icon name="x" /></button>
      </div>
      {tab === "events" && <EventsPanel log={log} version={version} />}
      {tab === "request" && <RequestPanel log={log} version={version} />}
      {tab === "response" && <ResponsePanel log={log} version={version} />}
      {tab === "usage" && <UsagePanel log={log} version={version} />}
    </aside>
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
  }, [log, version, visible]);

  return (
    <section className="panel" role="tabpanel" aria-label="事件">
      <div className="ev-filter" role="group" aria-label="按类型筛选事件">
        {KINDS.map((k) => (
          <button key={k.kind} type="button" className="fchip" aria-pressed={visible.has(k.kind)} onClick={() => toggleKind(k.kind)}>
            <i style={{ ["--c" as string]: `var(${k.color})` }} />
            {k.label}
          </button>
        ))}
      </div>
      {log.length === 0 && <div className="panel-note">还没有事件。发一条消息，这里会按顺序列出 agent 发出的每个事件。</div>}
      <ol className="ev-list">
        {rows.map((r) =>
          r.kind === "fold" ? (
            <li key={`f${r.id}`} className="ev ev-fold">
              <button type="button" title="显示 delta 事件" onClick={() => toggleKind("delta")}>
                <span className="seq">#{r.id}</span>
                <span className="etype">… {r.count} 个 message_update（delta）</span>
                <span className="etime">显示</span>
              </button>
            </li>
          ) : (
            <li key={r.env.id} className="ev" data-kind={r.k}>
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
              >
                <span className="seq">#{r.env.id}</span>
                <span className="etype">{labelOf(r.env.event)}</span>
                <span className="etime">{clock(r.env.at)}</span>
              </button>
              {open.has(r.env.id) && <pre>{JSON.stringify(r.env.event, null, 2)}</pre>}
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

/** 取出某种事件，连同它的 Envelope id（用来在两个页签之间对应同一次请求）。 */
function pick<T>(log: Envelope[], type: string): { id: number; ev: T }[] {
  return log.filter((e) => e.event.type === type).map((e) => ({ id: e.id, ev: e.event as unknown as T }));
}

function Picker({ count, selected, onSelect, label }: { count: number; selected: number; onSelect: (i: number) => void; label: (i: number) => string }) {
  return (
    <div className="req-turns">
      {Array.from({ length: count }, (_, i) => (
        <button key={i} type="button" aria-pressed={i === selected} onClick={() => onSelect(i)}>{label(i)}</button>
      ))}
    </div>
  );
}

function RequestPanel({ log, version }: { log: Envelope[]; version: number }) {
  const reqs = useMemo(() => pick<RequestEvent>(log, "request_sent"), [log, version]);
  const [sel, setSel] = useState<number>();
  const i = sel ?? reqs.length - 1; // 没选过就看最新的一次
  const r = reqs[i];
  return (
    <section className="panel" role="tabpanel" aria-label="请求">
      <div className="panel-note">每次请求模型时真正发出去的内容：消息经过 <code>convertToLlm</code>、<code>transformMessages</code> 和 provider 的转换之后的请求体。</div>
      <Picker count={reqs.length} selected={i} onSelect={setSel} label={(k) => `${k + 1}`} />
      {r ? (
        <pre className="req">{`#${r.id} · ${r.ev.provider} · 本次运行的第 ${r.ev.turn} 次请求\n\n${JSON.stringify(r.ev.body, null, 2)}`}</pre>
      ) : (
        <p className="panel-foot">还没有请求。发送一条消息后，这里会显示每次实际发给模型的请求体（从这次打开服务算起；恢复的会话里更早的请求没有记录）。</p>
      )}
    </section>
  );
}

function ResponsePanel({ log, version }: { log: Envelope[]; version: number }) {
  const resps = useMemo(() => pick<RawEvent>(log, "response_raw"), [log, version]);
  const [sel, setSel] = useState<number>();
  const i = sel ?? resps.length - 1;
  const r = resps[i];
  const text = useMemo(() => (r ? r.ev.events.map((e) => `event: ${e.event}\ndata: ${e.data}\n`).join("\n") : ""), [r]);
  return (
    <section className="panel" role="tabpanel" aria-label="响应">
      <div className="panel-note">provider 收到的原始流，一个事件一段（Anthropic 是 SSE 的 <code>event</code> 和 <code>data</code>）。<code>ai</code> 层把它们翻译成 <code>message_update</code>。</div>
      <Picker count={resps.length} selected={i} onSelect={setSel} label={(k) => `${k + 1}`} />
      {r ? (
        <pre className="req">{`#${r.id} · ${r.ev.provider} · 本次运行的第 ${r.ev.turn} 次请求 · ${r.ev.events.length} 个事件${r.ev.truncated ? "（太长，只保留了前面的部分）" : ""}\n\n${text}`}</pre>
      ) : (
        <p className="panel-foot">还没有响应。每次回复结束后，这里会显示它的原始流。</p>
      )}
    </section>
  );
}

// ---------- 用量 ----------

const fmtTok = (n: number) => n.toLocaleString("en-US");
const fmtK = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(n >= 100000 ? 0 : 1)}k` : String(n));

function UsagePanel({ log, version }: { log: Envelope[]; version: number }) {
  // 每条 assistant 消息一行：恢复的会话里的（session_loaded 带来的）也算，标上"恢复"。
  const rows = useMemo(() => {
    const out: { id: string; restored: boolean; model: string; u: Usage }[] = [];
    for (const env of log) {
      const ev = env.event;
      const add = (m: AssistantMessage, restored: boolean, id: string) => {
        if (!m.usage || (m.stopReason === "aborted" && m.usage.input + m.usage.output === 0)) return;
        out.push({ id, restored, model: m.model, u: m.usage });
      };
      if (ev.type === "session_loaded") {
        out.length = 0; // session_loaded 之后的界面从它带来的消息重建，用量也一样
        ev.messages.forEach((m, k) => m.role === "assistant" && add(m, true, `${env.id}-${k}`));
      } else if (ev.type === "message_end" && ev.message.role === "assistant") {
        add(ev.message, false, String(env.id));
      }
    }
    return out;
  }, [log, version]);

  if (rows.length === 0) {
    return (
      <section className="panel" role="tabpanel" aria-label="用量">
        <div className="kpis"><p className="kpi-empty">还没有回复。每次回复结束后，这里会累计 token 用量。</p></div>
      </section>
    );
  }
  const sum = rows.reduce(
    (a, r) => ({ input: a.input + r.u.input, cacheRead: a.cacheRead + r.u.cacheRead, cacheWrite: a.cacheWrite + r.u.cacheWrite, output: a.output + r.u.output }),
    { input: 0, cacheRead: 0, cacheWrite: 0, output: 0 },
  );
  const prompt = sum.input + sum.cacheRead + sum.cacheWrite;
  const total = prompt + sum.output || 1;
  const parts: [keyof typeof sum, string][] = [["input", "--c-input"], ["cacheRead", "--c-cache-read"], ["cacheWrite", "--c-cache-write"], ["output", "--c-output"]];
  const last = rows[rows.length - 1].u;
  const lastPrompt = last.input + last.cacheRead + last.cacheWrite;
  return (
    <section className="panel" role="tabpanel" aria-label="用量">
      <div className="kpis">
        <Kpi label="输入" value={fmtK(prompt)} sub={`${rows.length} 次回复，最近一次 ${fmtK(lastPrompt)}`} />
        <Kpi label="缓存命中" value={`${prompt ? ((sum.cacheRead / prompt) * 100).toFixed(1) : 0}%`} sub="输入中读缓存的比例" />
        <Kpi label="输出" value={fmtK(sum.output)} sub={`合计 ${fmtK(prompt + sum.output)}`} />
      </div>
      <div className="bar">
        {parts.map(([k, c]) => <i key={k} style={{ width: `${(sum[k] / total) * 100}%`, background: `var(${c})` }} title={`${k}: ${fmtTok(sum[k])}`} />)}
      </div>
      <div className="legend">
        {parts.map(([k, c]) => <span key={k} style={{ ["--c" as string]: `var(${c})` }}>{k}</span>)}
      </div>
      <div className="table-scroll">
        <table className="usage">
          <thead><tr><th>回复</th><th>input</th><th>cacheRead</th><th>cacheWrite</th><th>output</th></tr></thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={r.id} title={r.model}>
                <td>{i + 1}{r.restored ? " · 恢复" : ""}</td>
                <td>{fmtTok(r.u.input)}</td>
                <td>{fmtTok(r.u.cacheRead)}</td>
                <td>{fmtTok(r.u.cacheWrite)}</td>
                <td>{fmtTok(r.u.output)}</td>
              </tr>
            ))}
          </tbody>
          <tfoot>
            <tr><td>合计</td><td>{fmtTok(sum.input)}</td><td>{fmtTok(sum.cacheRead)}</td><td>{fmtTok(sum.cacheWrite)}</td><td>{fmtTok(sum.output)}</td></tr>
          </tfoot>
        </table>
      </div>
      <p className="panel-foot">goPi 没有模型价格表，所以不算费用。从第二次请求起，cacheRead 是命中缓存的前缀（system、工具定义、之前的消息）。</p>
    </section>
  );
}

function Kpi({ label, value, sub }: { label: string; value: string; sub: string }) {
  return (
    <div className="kpi">
      <span className="kpi-l">{label}</span>
      <b>{value}</b>
      <span className="kpi-s">{sub}</span>
    </div>
  );
}

/** 事件的时间：时:分:秒.毫秒（本地时间）。 */
function clock(at: number): string {
  const d = new Date(at);
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}
