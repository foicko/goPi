// Inspector：把 agent 的内部变成可见的（路线图阶段 7，goPi 的学习核心）。放在右栏的"Inspector"页里。
//
// 三个小页，数据全部来自同一条事件流（useGopi 把收到的每个 Envelope 按顺序存在 log 里）：
//   - 事件：完整的事件流，按类型筛选、按文字搜索；message_update（delta）默认隐藏，连续的 delta 折叠成一行。
//     列表是虚拟的（只画看得见的几十行），点一行在下面看它的 JSON；
//   - 调用：一次模型调用一页，把同一次调用的三样东西放在一起——实际发出的请求体（request_sent，经过
//     convertToLlm 和 provider 转换之后，按 JSON 树折叠，每层标出大小）、收到的原始流（response_raw）、
//     这次回复的 usage 和耗时。以前请求和响应是两个小页、各有各的编号，对照起来要来回切（2026-11-16）；
//   - 用量：上面是当前上下文占了窗口的多少（GET stats，和自动压缩用的同一个估计），下面是每条 assistant
//     消息的 usage（input / cacheRead / cacheWrite / output）和会话累计消耗、缓存命中率。两者不是一回事：
//     累计消耗把每次请求的输入都算一遍，上下文只看"下一次请求要发多少"。
//
// 性能：log 是只追加的同一个数组（version 通知有新事件），所以事件行和调用列表都增量扫描（useLogScan），
// 不在每帧从头扫一遍。它们只记 log 里的下标，不留 Envelope 本身：useGopi 会把旧的请求体换成 omitted 占位
// 来省内存，留着旧对象就等于没省。

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ChevronLeft, ChevronRight, Copy } from "lucide-react";
import type { SessionStats } from "../api";
import type { AssistantMessage, Envelope, Message, Usage } from "../state/events";
import { cn } from "./beui/lib/utils";

export type InspectorTab = "events" | "calls" | "usage";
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
const smallBtn = "inline-flex items-center gap-1 rounded-md border border-border px-1.5 py-0.5 text-[11px] text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-40";

/**
 * 增量扫描只追加的 log（goPi 自己的）：记住扫到了第几个，新事件来了只处理新的那几个。
 * log 被清空重来（session_loaded 带着更小的 id，useGopi 会 length = 0）时第一个元素会换，或者长度变短，就从头再扫。
 * key 变了（例如筛选条件）也从头扫。state 是同一个对象原地修改，调用方靠 version 重渲染。
 */
function useLogScan<S>(log: Envelope[], version: number, key: string, init: () => S, step: (s: S, env: Envelope, index: number) => void): S {
  const ref = useRef<{ first?: Envelope; n: number; key: string; state: S }>(undefined);
  let c = ref.current;
  if (!c || c.key !== key || log.length < c.n || (c.n > 0 && log[0] !== c.first)) {
    c = ref.current = { first: log[0], n: 0, key, state: init() };
  }
  for (; c.n < log.length; c.n++) step(c.state, log[c.n], c.n);
  c.first = log[0];
  void version; // 只用来触发重渲染；扫描本身看 log.length
  return c.state;
}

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
  // 调用页选中的是哪一次：存那次请求或响应的 Envelope id；没选过（undefined）就跟着最新的一次。
  const [call, setCall] = useState<number>();
  const openCall = useCallback(
    (id: number) => {
      setCall(id);
      onTab("calls");
    },
    [onTab],
  );
  const tabs: { id: InspectorTab; label: string }[] = [
    { id: "events", label: `事件 ${log.length}` },
    { id: "calls", label: "调用" },
    { id: "usage", label: "用量" },
  ];
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div role="tablist" aria-label="Inspector" className="flex w-fit flex-none rounded-lg bg-muted p-0.5">
        {tabs.map((t) => (
          <button key={t.id} type="button" role="tab" aria-selected={tab === t.id} onClick={() => onTab(t.id)} className={segBtn(tab === t.id)}>
            {t.label}
          </button>
        ))}
      </div>
      {tab === "events" && <EventsPanel log={log} version={version} onOpenCall={openCall} />}
      {tab === "calls" && (
        <div className="min-h-0 flex-1 overflow-y-auto">
          <CallsPanel log={log} version={version} selected={call} onSelect={setCall} />
        </div>
      )}
      {tab === "usage" && (
        <div className="min-h-0 flex-1 overflow-y-auto">
          <UsagePanel log={log} version={version} stats={stats} statsKey={statsKey} />
        </div>
      )}
    </div>
  );
}

// ---------- 事件 ----------

/** 一行：事件（index 是它在 log 里的下标）或者一串被折叠的 delta。text 是搜索用的小写文字。 */
type Row = { kind: "event"; index: number; id: number; k: Kind; label: string; text: string } | { kind: "fold"; id: number; count: number };

const ROW_H = 24; // 每行固定高度，虚拟列表才能直接用 scrollTop / ROW_H 算出从哪一行开始画
const OVERSCAN = 12;

function EventsPanel({ log, version, onOpenCall }: { log: Envelope[]; version: number; onOpenCall: (id: number) => void }) {
  const [visible, setVisible] = useState<Set<Kind>>(() => new Set(KINDS.map((k) => k.kind).filter((k) => k !== "delta")));
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<number>(); // 选中行的 Envelope id
  const toggleKind = (k: Kind) =>
    setVisible((s) => {
      const n = new Set(s);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });

  // 隐藏 delta 时，连续的 delta 折叠成一行"… N 个 message_update"，序号的跳跃有交代。
  const filterKey = [...visible].sort().join(",");
  const all = useLogScan<Row[]>(log, version, filterKey, () => [], (out, env, index) => {
    const k = kindOf(env.event.type);
    if (!visible.has(k)) {
      if (k !== "delta") return;
      const last = out[out.length - 1];
      if (last?.kind === "fold") last.count++;
      else out.push({ kind: "fold", id: env.id, count: 1 });
      return;
    }
    const label = labelOf(env.event);
    const e = env.event as { toolCallId?: string };
    out.push({ kind: "event", index, id: env.id, k, label, text: `${label} ${e.toolCallId ?? ""} #${env.id}`.toLowerCase() });
  });
  const q = query.trim().toLowerCase();
  // 搜索时折叠行没有意义，去掉；没搜索时直接用增量扫描的结果（同一个数组，长度变了就是有新行）。
  const rows = useMemo(() => (q ? all.filter((r) => r.kind === "event" && r.text.includes(q)) : all), [all, q, all.length]);

  // ---- 虚拟列表 ----
  const box = useRef<HTMLDivElement>(null);
  const [scroll, setScroll] = useState({ top: 0, height: 400 });
  const follow = useRef(true); // 停在底部时跟着新事件往下走；往上翻了就不动
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setScroll({ top: el.scrollTop, height: el.clientHeight }));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  useLayoutEffect(() => {
    const el = box.current;
    if (el && follow.current) el.scrollTop = el.scrollHeight;
  }, [rows.length]);
  const onScroll = () => {
    const el = box.current!;
    follow.current = el.scrollTop + el.clientHeight >= el.scrollHeight - ROW_H;
    setScroll({ top: el.scrollTop, height: el.clientHeight });
  };
  const start = Math.max(0, Math.floor(scroll.top / ROW_H) - OVERSCAN);
  const end = Math.min(rows.length, Math.ceil((scroll.top + scroll.height) / ROW_H) + OVERSCAN);

  const sel = selected === undefined ? undefined : rows.find((r) => r.kind === "event" && r.id === selected);
  const selEnv = sel?.kind === "event" ? log[sel.index] : undefined;

  return (
    <section aria-label="事件" className="flex min-h-0 flex-1 flex-col gap-2">
      <div role="group" aria-label="按类型筛选事件" className="flex flex-none flex-wrap gap-1.5">
        {KINDS.map((k) => (
          <button
            key={k.kind}
            type="button"
            aria-pressed={visible.has(k.kind)}
            onClick={() => toggleKind(k.kind)}
            className={cn(
              "inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring",
              visible.has(k.kind) ? "border-border text-foreground" : "border-transparent text-muted-foreground opacity-60",
            )}
          >
            <i className="size-2 rounded-full" style={{ background: `var(${k.color})` }} />
            {k.label}
          </button>
        ))}
      </div>
      <input
        type="search"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="搜索：事件类型、工具名、toolCallId、#序号"
        aria-label="搜索事件"
        className="ws-input flex-none"
      />
      {log.length === 0 ? (
        <p className={note}>还没有事件。发一条消息，这里会按顺序列出 agent 发出的每个事件。</p>
      ) : (
        <div ref={box} onScroll={onScroll} className="relative min-h-[120px] flex-1 overflow-y-auto rounded-lg border border-border font-mono text-xs" role="list" aria-label="事件列表">
          <div style={{ height: rows.length * ROW_H }} />
          {rows.slice(start, end).map((r, i) => {
            const top = (start + i) * ROW_H;
            if (r.kind === "fold") {
              return (
                <button key={`f${r.id}`} type="button" role="listitem" title="显示 delta 事件" onClick={() => toggleKind("delta")} style={{ top, height: ROW_H }} className="ws-ev-row text-muted-foreground">
                  <span className="w-12 flex-none text-right">#{r.id}</span>
                  <span className="flex-1 truncate">… {r.count} 个 message_update（delta）</span>
                  <span className="text-[11px]">显示</span>
                </button>
              );
            }
            const env = log[r.index];
            return (
              <button
                key={r.id}
                type="button"
                role="listitem"
                aria-pressed={selected === r.id}
                onClick={() => setSelected((s) => (s === r.id ? undefined : r.id))}
                style={{ top, height: ROW_H }}
                className={cn("ws-ev-row", selected === r.id && "bg-muted")}
              >
                <span className="w-12 flex-none text-right text-muted-foreground">#{r.id}</span>
                <i className="size-1.5 flex-none rounded-full" style={{ background: `var(--k-${r.k})` }} />
                <span className="flex-1 truncate">{r.label}</span>
                <span className="flex-none text-[11px] text-muted-foreground">{env ? clock(env.at) : ""}</span>
              </button>
            );
          })}
          {q && rows.length === 0 && <p className="p-3 font-sans text-muted-foreground">没有匹配“{query}”的事件。</p>}
        </div>
      )}
      {selEnv && <EventDetail env={selEnv} onOpenCall={onOpenCall} onClose={() => setSelected(undefined)} />}
    </section>
  );
}

/** 选中事件的 JSON（只在选中时序列化一次）。请求 / 响应事件可以直接跳到调用页的那一次。 */
function EventDetail({ env, onOpenCall, onClose }: { env: Envelope; onOpenCall: (id: number) => void; onClose: () => void }) {
  const json = useMemo(() => JSON.stringify(env.event, null, 2), [env]);
  const isCall = env.event.type === "request_sent" || env.event.type === "response_raw";
  return (
    <div className="flex max-h-[45%] min-h-0 flex-none flex-col gap-1.5">
      <div className="flex flex-none items-center gap-1.5 text-xs">
        <span className="font-mono text-muted-foreground">#{env.id}</span>
        <span className="flex-1 truncate font-mono">{env.event.type}</span>
        {isCall && (
          <button type="button" className={smallBtn} onClick={() => onOpenCall(env.id)}>
            在“调用”里看
          </button>
        )}
        <CopyButton text={json} />
        <button type="button" className={smallBtn} onClick={onClose}>
          关闭
        </button>
      </div>
      <pre className={cn(pre, "max-h-none min-h-0 flex-1 rounded-md")}>{json}</pre>
    </div>
  );
}

function CopyButton({ text, label = "复制" }: { text: string | (() => string); label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className={smallBtn}
      onClick={() => {
        navigator.clipboard?.writeText(typeof text === "function" ? text() : text).then(() => {
          setDone(true);
          window.setTimeout(() => setDone(false), 1200);
        });
      }}
    >
      <Copy className="size-3" aria-hidden />
      {done ? "已复制" : label}
    </button>
  );
}

// ---------- 调用 ----------

type RequestEvent = { type: "request_sent"; turn: number; provider: string; body: unknown; omitted?: boolean };
type RawEvent = { type: "response_raw"; turn: number; provider: string; events: { event: string; data: string }[]; truncated?: boolean; omitted?: boolean };

/**
 * 一次模型调用：request_sent 开始一次；之后第一个同 turn 的 response_raw 是它收到的原始流，
 * 第一个 assistant 的 message_end 是它的回复（带 usage）。存的都是 log 下标（见文件头的说明）。
 */
type Call = { req: number; resp?: number; reply?: number };

function CallsPanel({ log, version, selected, onSelect }: { log: Envelope[]; version: number; selected?: number; onSelect: (id: number | undefined) => void }) {
  const calls = useLogScan<Call[]>(log, version, "", () => [], (out, env, index) => {
    const ev = env.event;
    if (ev.type === "request_sent") out.push({ req: index });
    const cur = out[out.length - 1];
    if (!cur) return;
    if (ev.type === "response_raw" && cur.resp === undefined && (log[cur.req].event as RequestEvent).turn === ev.turn) cur.resp = index;
    if (ev.type === "message_end" && ev.message.role === "assistant" && cur.reply === undefined) cur.reply = index;
  });
  const found = selected === undefined ? -1 : calls.findIndex((c) => [c.req, c.resp].some((i) => i !== undefined && log[i]?.id === selected));
  const i = found >= 0 ? found : calls.length - 1; // 没选过（或选的那次已不在 log 里）就看最新的一次
  const c = calls[i];
  if (!c) {
    return <p className={note}>还没有模型调用。发送一条消息后，这里一次调用一页：实际发出的请求体、收到的原始流和这次的用量（从这次打开服务算起；恢复的会话里更早的请求没有记录）。</p>;
  }
  const req = log[c.req];
  const reqEv = req.event as RequestEvent;
  const respEnv = c.resp !== undefined ? log[c.resp] : undefined;
  const replyEnv = c.reply !== undefined ? log[c.reply] : undefined;
  const reply = replyEnv?.event.type === "message_end" && replyEnv.event.message.role === "assistant" ? replyEnv.event.message : undefined;
  const go = (k: number) => onSelect(k === calls.length - 1 ? undefined : log[calls[k].req].id);
  return (
    <section aria-label="模型调用" className="flex flex-col gap-3">
      <div className="flex items-center gap-1.5">
        <button type="button" className={smallBtn} disabled={i === 0} onClick={() => go(i - 1)} aria-label="上一次调用">
          <ChevronLeft className="size-3.5" aria-hidden />
        </button>
        <span className="font-mono text-xs tabular-nums">
          第 {i + 1} / {calls.length} 次调用
        </span>
        <button type="button" className={smallBtn} disabled={i === calls.length - 1} onClick={() => go(i + 1)} aria-label="下一次调用">
          <ChevronRight className="size-3.5" aria-hidden />
        </button>
        <span className="flex-1" />
        {selected !== undefined && found >= 0 && i !== calls.length - 1 ? (
          <button type="button" className={smallBtn} onClick={() => onSelect(undefined)}>
            跟随最新
          </button>
        ) : (
          <span className="text-[11px] text-muted-foreground">跟随最新</span>
        )}
      </div>
      <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-xs">
        <dt className="text-muted-foreground">provider</dt>
        <dd className="font-mono">{reqEv.provider}</dd>
        <dt className="text-muted-foreground">回合</dt>
        <dd>本次运行的第 {reqEv.turn} 次请求 · 事件 #{req.id}</dd>
        <dt className="text-muted-foreground">时间</dt>
        <dd className="font-mono">
          {clock(req.at)}
          {replyEnv ? ` · 用时 ${((replyEnv.at - req.at) / 1000).toFixed(1)} 秒` : " · 进行中"}
        </dd>
        {reply && (
          <>
            <dt className="text-muted-foreground">结果</dt>
            <dd className="font-mono">
              {reply.stopReason || "—"}
              {reply.usage && ` · in ${fmtK(reply.usage.input)} · cacheRead ${fmtK(reply.usage.cacheRead)} · cacheWrite ${fmtK(reply.usage.cacheWrite)} · out ${fmtK(reply.usage.output)}`}
            </dd>
          </>
        )}
      </dl>

      <Section
        title="请求体"
        hint="消息经过 convertToLlm、transformMessages 和 provider 的转换之后，真正发出去的内容"
        defaultOpen
        actions={!reqEv.omitted && <CopyButton text={() => JSON.stringify(reqEv.body, null, 2)} label="复制 JSON" />}
      >
        {reqEv.omitted ? <p className={note}>这次的请求体太旧，为了省内存已经丢掉了（只保留最近 32 次 / 4 MB）。</p> : <JsonTree value={reqEv.body} />}
      </Section>

      <Section
        title="原始流"
        hint="provider 收到的原始事件，ai 层把它们翻译成 message_update"
        key={`raw-${c.req}`}
        actions={respEnv && !(respEnv.event as RawEvent).omitted && <CopyButton text={() => rawText(respEnv.event as RawEvent)} label="复制" />}
      >
        <RawStream env={respEnv} />
      </Section>
    </section>
  );
}

function rawText(r: RawEvent) {
  return r.events.map((e) => `event: ${e.event}\ndata: ${e.data}\n`).join("\n");
}

function RawStream({ env }: { env?: Envelope }) {
  const r = env?.event as RawEvent | undefined;
  const text = useMemo(() => (r && !r.omitted ? rawText(r) : ""), [r]);
  if (!r) return <p className={note}>还没有收到。回复结束后，这里显示它的原始流。</p>;
  if (r.omitted) return <p className={note}>这次的原始流太旧，为了省内存已经丢掉了。</p>;
  return <pre className={pre}>{`${r.events.length} 个事件${r.truncated ? "（太长，只保留了前面的部分）" : ""}\n\n${text}`}</pre>;
}

/** 可折叠的一节。内容只在展开时渲染：原始流和大请求体收着的时候不占任何渲染时间。 */
function Section({ title, hint, defaultOpen = false, actions, children }: { title: string; hint: string; defaultOpen?: boolean; actions?: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center gap-1.5">
        <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)} title={hint} className="inline-flex items-center gap-1 text-xs font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <ChevronRight className={cn("size-3.5 transition-transform", open && "rotate-90")} aria-hidden />
          {title}
        </button>
        <span className="min-w-0 flex-1 truncate text-[11px] text-muted-foreground">{hint}</span>
        {open && actions}
      </div>
      {open && children}
    </div>
  );
}

// ---------- JSON 树 ----------

const fmtBytes = (n: number) => (n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)} MB` : n >= 1024 ? `${(n / 1024).toFixed(1)} KB` : `${n} B`);
const LONG_STRING = 160;
const MANY = 100;

/**
 * 请求体的 JSON 树（goPi 自己的）：顶层展开，其余收着，每层标出条数和序列化后的大小。
 * 这样一眼能看出上下文花在哪里（system、tools、messages 各占多少），点开再看细节。
 * 子节点只在展开时才渲染；很长的字符串先显示开头；很长的数组一次显示 100 项。
 */
function JsonTree({ value }: { value: unknown }) {
  return (
    <div className="overflow-x-auto rounded-lg border border-border bg-muted/40 p-2 font-mono text-[11.5px] leading-relaxed">
      <JsonNode name={null} value={value} defaultOpen />
    </div>
  );
}

function JsonNode({ name, value, defaultOpen = false }: { name: string | null; value: unknown; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(defaultOpen);
  const [limit, setLimit] = useState(MANY);
  const isObj = value !== null && typeof value === "object";
  const size = useMemo(() => (isObj ? JSON.stringify(value).length : 0), [isObj, value]);
  const key = name !== null && <span className="text-[var(--k-tool)]">{name}: </span>;
  if (!isObj) return <JsonLeaf keyNode={key} value={value} />;

  const arr = Array.isArray(value);
  const entries: [string, unknown][] = arr ? (value as unknown[]).map((v, i) => [String(i), v]) : Object.entries(value as object);
  const o = value as Record<string, unknown>;
  // 数组里的消息、内容块、工具：标出 role / type / name，收着也认得出是什么。
  const tag = !arr && [o.role, o.type, o.name].filter((x) => typeof x === "string").join(" · ");
  return (
    <div>
      <button type="button" aria-expanded={open} onClick={() => setOpen((x) => !x)} className="inline-flex max-w-full items-baseline gap-1 rounded text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring">
        <ChevronRight className={cn("size-3 flex-none self-center transition-transform", open && "rotate-90")} aria-hidden />
        {key}
        <span className="text-muted-foreground">
          {arr ? `[${entries.length} 项]` : `{${entries.length} 键}`}
          {tag && <span className="text-foreground"> {tag}</span>} · {fmtBytes(size)}
        </span>
      </button>
      {open && (
        <div className="ml-[7px] border-l border-border pl-3">
          {entries.slice(0, limit).map(([k, v]) => (
            <JsonNode key={k} name={k} value={v} />
          ))}
          {entries.length > limit && (
            <button type="button" className="text-muted-foreground underline underline-offset-2" onClick={() => setLimit((l) => l + MANY)}>
              再显示 {Math.min(MANY, entries.length - limit)} 项（共 {entries.length}）
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function JsonLeaf({ keyNode, value }: { keyNode: ReactNode; value: unknown }) {
  const [full, setFull] = useState(false);
  if (typeof value === "string") {
    const long = value.length > LONG_STRING;
    return (
      <div className="whitespace-pre-wrap break-all pl-4">
        {keyNode}
        <span className="text-[var(--k-message)]">{JSON.stringify(long && !full ? value.slice(0, LONG_STRING) : value)}</span>
        {long && (
          <button type="button" className="ml-1 text-muted-foreground underline underline-offset-2" onClick={() => setFull((f) => !f)}>
            {full ? "收起" : `…共 ${value.length} 字，展开`}
          </button>
        )}
      </div>
    );
  }
  return (
    <div className="pl-4">
      {keyNode}
      <span className="text-[var(--k-turn)]">{JSON.stringify(value)}</span>
    </div>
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
      <div className="flex flex-wrap gap-3 font-mono text-xs text-muted-foreground">
        {parts.map(([k, c]) => (
          <span key={k} className="inline-flex items-center gap-1">
            <i className="size-2 rounded-sm" style={{ background: `var(${c})` }} />
            {k}
          </span>
        ))}
      </div>
      <div className="overflow-x-auto">
        <table className="w-full border-collapse font-mono text-xs tabular-nums">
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
        <span className="text-xs text-muted-foreground">上下文窗口</span>
        <span className="font-mono text-xs tabular-nums text-muted-foreground">{pct.toFixed(1)}%</span>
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
      <span className="text-[11px] leading-relaxed text-muted-foreground">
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
      <span className="text-xs text-muted-foreground">{label}</span>
      <b className="font-mono text-base tabular-nums">{value}</b>
      <span className="truncate text-[11px] text-muted-foreground" title={sub}>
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
