// 整个页面：侧栏（会话列表）| 主区（顶栏、对话、输入框）| Inspector（可以关掉）。
//
// 数据流只有一条：SSE 事件 → reduce → view → 渲染。用户的操作（发消息、中断、审批）只发 POST，
// 不直接改 view；它们的效果会以事件的形式从 SSE 回来。

import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { api, subscribe, UnauthorizedError, type ServerInfo, type SessionInfo } from "./api";
import { Icon } from "./components/Icon";
import { Inspector } from "./components/Inspector";
import { SettingsPage } from "./components/SettingsPage";
import { Thread } from "./components/Thread";
import type { Decision, Envelope } from "./state/events";
import { initialView, reduce, type SessionView } from "./state/reducer";

type Action = { type: "reset" } | { type: "event"; env: Envelope };

function viewReducer(s: SessionView, a: Action): SessionView {
  return a.type === "reset" ? initialView : reduce(s, a.env);
}

export function App() {
  const [info, setInfo] = useState<ServerInfo>({});
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [current, setCurrent] = useState<string>();
  const [view, dispatch] = useReducer(viewReducer, initialView);
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState<string>();
  const [unauthorized, setUnauthorized] = useState(false);
  // 主区显示对话还是设置页。设置页不影响会话：切回来时对话还在（事件订阅一直开着）。
  const [page, setPage] = useState<"chat" | "settings">("chat");
  // Inspector 开着还是关着，记在 localStorage 里（只是这个浏览器的偏好；隐私模式下读写会失败，就用默认值）。
  const [inspector, setInspector] = useState(() => {
    try {
      return localStorage.getItem("gopi.inspector") === "open";
    } catch {
      return false;
    }
  });
  const toggleInspector = useCallback(() => {
    setInspector((open) => {
      try {
        localStorage.setItem("gopi.inspector", open ? "closed" : "open");
      } catch {
        // 存不下就算了：下次打开页面用默认值
      }
      return !open;
    });
  }, []);
  useEffect(() => {
    // Alt+I 开关 Inspector（和原型一样；Ctrl 组合键多半被浏览器占用）。
    const onKey = (e: KeyboardEvent) => {
      if (e.altKey && !e.ctrlKey && !e.metaKey && e.key.toLowerCase() === "i") {
        e.preventDefault();
        toggleInspector();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [toggleInspector]);
  // Inspector 的事件日志：当前会话收到的每个 Envelope，按 id 去重（重连补发的会重复）。
  // 存在 ref 里原地追加，再用 logVersion 通知重新渲染：流式输出时每秒几百个事件，每次都复制数组太慢；
  // 通知也合并到下一帧（requestAnimationFrame），一帧最多渲染一次。
  const log = useRef<Envelope[]>([]);
  const [logVersion, setLogVersion] = useState(0);
  const frame = useRef(0);
  const record = useCallback((env: Envelope) => {
    const l = log.current;
    if (l.length > 0 && env.id <= l[l.length - 1].id) return;
    l.push(env);
    if (!frame.current) {
      frame.current = requestAnimationFrame(() => {
        frame.current = 0;
        setLogVersion((v) => v + 1);
      });
    }
  }, []);

  const fail = useCallback((e: unknown) => {
    if (e instanceof UnauthorizedError) setUnauthorized(true);
    else setError(e instanceof Error ? e.message : String(e));
  }, []);

  const refreshSessions = useCallback(async () => {
    try {
      setSessions(await api.sessions());
    } catch (e) {
      fail(e);
    }
  }, [fail]);

  // 启动：取服务器信息和会话列表；一个会话都没有时新建一个。还没有 API key 时先打开设置页。
  useEffect(() => {
    (async () => {
      try {
        const i = await api.info();
        setInfo(i);
        if (i.hasApiKey === false) setPage("settings");
        let list = await api.sessions();
        if (list.length === 0) list = [await api.createSession()];
        setSessions(list);
        setCurrent(list[0].id);
      } catch (e) {
        fail(e);
      }
    })();
  }, [fail]);

  // 切换会话：清空 view，从第 1 个事件开始重新订阅（服务器会把历史全部补发，reduce 一遍就还原了对话）。
  useEffect(() => {
    if (!current) return;
    dispatch({ type: "reset" });
    log.current = [];
    setLogVersion((v) => v + 1);
    return subscribe(
      current,
      (env) => {
        dispatch({ type: "event", env });
        record(env);
        if (env.event.type === "agent_settled") refreshSessions();
      },
      setConnected,
      // 连接被服务器拒绝（例如 404）：服务重启后，一个从没说过话、因此没有存盘的会话就不存在了。
      // 重新取列表，换到最近的会话；一个都没有就新建一个。
      async () => {
        try {
          let list = await api.sessions();
          if (list.length === 0) list = [await api.createSession()];
          setSessions(list);
          setCurrent(list.some((s) => s.id === current) ? current : list[0].id);
        } catch (e) {
          fail(e);
        }
      },
    );
  }, [current, refreshSessions, fail, record]);

  const newSession = async () => {
    try {
      const s = await api.createSession();
      setSessions((list) => [s, ...list]);
      setCurrent(s.id);
      setPage("chat");
    } catch (e) {
      fail(e);
    }
  };

  // mode：没在运行时是普通的 prompt；运行中按 Enter 是插话（steer），Alt+Enter 是追加（followUp）。
  const send = async (text: string, mode?: "steer" | "followUp") => {
    if (!current) return;
    setError(undefined);
    try {
      if (mode === "steer") await api.steer(current, text);
      else if (mode === "followUp") await api.followUp(current, text);
      else await api.prompt(current, text);
      refreshSessions();
    } catch (e) {
      fail(e);
    }
  };
  const abort = () => current && api.abort(current).catch(fail);
  const compact = () => current && api.compact(current).catch(fail);
  // 分支：服务器把会话退回到这条消息之前（发 session_loaded，界面随之重建），文字放回输入框。
  const [draft, setDraft] = useState<{ text: string; n: number }>({ text: "", n: 0 });
  const branch = async (timestamp: number) => {
    if (!current) return;
    try {
      const { text } = await api.branch(current, timestamp);
      setDraft((d) => ({ text, n: d.n + 1 }));
    } catch (e) {
      fail(e);
    }
  };
  const decide = (toolCallId: string, d: Decision) => current && api.approve(current, toolCallId, d).catch(fail);

  if (unauthorized) {
    return (
      <div className="auth-gate">
        <h2>需要启动 token</h2>
        <p>请打开 gopi 启动时在终端里打印的网址（形如 <code>http://127.0.0.1:8787/api/auth?token=…</code>）。</p>
      </div>
    );
  }

  const title = sessions.find((s) => s.id === current)?.title || "新会话";
  return (
    <div className="app" data-inspector={inspector ? "open" : "closed"}>
      <aside className="sidebar" aria-label="会话">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">π</span> goPi
          {info.demo && <span className="demo-badge">演示</span>}
        </div>
        <div className="ws-switch" title={info.cwd}>
          <span className="ws-icon" aria-hidden="true"><Icon name="folder" /></span>
          <span className="ws-text">
            <span className="ws-name">{baseName(info.cwd)}</span>
            <span className="ws-path">{info.cwd}</span>
          </span>
        </div>
        <button className="new-session" type="button" onClick={newSession}>
          <Icon name="plus" /> 新会话
        </button>
        <ul className="session-list">
          {sessions.map((s) => (
            <li key={s.id} className="session-item" aria-current={s.id === current}>
              <button type="button" onClick={() => { setCurrent(s.id); setPage("chat"); }}>
                <span className="session-title">{s.title || "新会话"}</span>
                <span className="session-meta">
                  {s.running && <span className="dot live" aria-hidden="true" />}
                  {when(s.updatedAt || s.createdAt)}
                </span>
              </button>
            </li>
          ))}
        </ul>
        <button className="new-session settings-link" type="button" aria-current={page === "settings"} onClick={() => setPage(page === "settings" ? "chat" : "settings")}>
          <Icon name="settings" /> 设置
          {info.hasApiKey === false && <span className="settings-warn">缺 API key</span>}
        </button>
        <div className="sidebar-foot">
          <span className={`dot${connected ? " live" : ""}`} aria-hidden="true" />
          <span>{connected ? "SSE 已连接" : "连接中…"}</span>
          <span className="foot-addr">{location.host}</span>
        </div>
      </aside>

      <main className="main">
        <header className="topbar">
          <div className="title-wrap">
            <h1>{page === "settings" ? "设置" : title}</h1>
            <span className="crumb">{info.model}</span>
          </div>
          <Progress view={view} />
          <span className="spacer" />
          <button className="icon-btn" type="button" aria-pressed={inspector} aria-controls="inspector" title="Inspector：事件、请求、原始响应、用量（Alt+I）" onClick={toggleInspector}>
            <Icon name="panel" /><span className="label-long">Inspector</span>
          </button>
        </header>

        {page === "settings" ? (
          <SettingsPage
            demo={info.demo}
            onSaved={() => api.info().then(setInfo).catch(fail)}
            onClose={() => setPage("chat")}
          />
        ) : (
          <>
            <Thread view={view} model={info.model ?? ""} onDecide={decide} onBranch={branch} onRestore={(text) => setDraft((d) => ({ text, n: d.n + 1 }))} />
            <Composer
              running={view.running}
              compacting={!!view.compacting}
              queue={view.queue}
              draft={draft}
              onSend={send}
              onAbort={abort}
              onCompact={compact}
              canCompact={view.items.some((i) => i.kind === "assistant")}
              onOpenSettings={() => setPage("settings")}
              model={info.model}
              thinking={info.thinkingLevel}
              error={error}
            />
          </>
        )}
      </main>
      {inspector && <Inspector log={log.current} version={logVersion} onClose={toggleInspector} />}
    </div>
  );
}

/** 会话列表里的时间：今天的只显示时刻，更早的显示日期。 */
function when(ms: number) {
  const d = new Date(ms);
  const today = new Date();
  return d.toDateString() === today.toDateString()
    ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : d.toLocaleDateString([], { month: "numeric", day: "numeric" }) + " " + d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

function baseName(p?: string) {
  if (!p) return "goPi";
  const parts = p.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] ?? p;
}

/** 进度指示：只在真实的运行期间出现（agent_start … agent_settled），等审批时如实显示在等你。 */
function Progress({ view }: { view: SessionView }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!view.running) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [view.running]);
  if (!view.running) return null;

  const tools = Object.values(view.tools);
  const waiting = tools.some((t) => t.approval === "pending");
  const runningTool = tools.find((t) => t.status === "running");
  const retryLeft = view.retry ? Math.max(0, Math.ceil((view.retry.until - now) / 1000)) : 0;
  const verb = view.compacting
    ? "压缩上下文中"
    : view.retry
    ? `等待重试 ${retryLeft} 秒（第 ${view.retry.attempt}/${view.retry.maxAttempts} 次）`
    : waiting
    ? "等待你的审批"
    : view.streaming === "thinking"
      ? "思考中"
      : view.streaming === "text"
        ? "回复中"
        : view.streaming === "tool"
          ? "准备调用工具"
          : runningTool
            ? `运行 ${runningTool.name}`
            : "等待模型";
  const secs = Math.max(0, Math.floor((now - (view.startedAt ?? now)) / 1000));
  return (
    <div className={`progress${waiting ? " waiting" : ""}`} role="status" aria-live="polite">
      <span className="glyph" aria-hidden="true"><i /><i /><i /><i /><i /><i /></span>
      <span className="verb">{verb}</span>
      {view.turn > 0 && <span className="turn-no">第 {view.turn} 轮</span>}
      <span className="elapsed">{Math.floor(secs / 60)}:{String(secs % 60).padStart(2, "0")}</span>
    </div>
  );
}

function Composer({
  running,
  compacting,
  queue,
  draft,
  onSend,
  onAbort,
  onCompact,
  canCompact,
  onOpenSettings,
  model,
  thinking,
  error,
}: {
  running: boolean;
  compacting: boolean;
  queue: { steering: string[]; followUp: string[] };
  /** 外部放进输入框的文字（分支、放回没送出的消息时）；n 变了才替换，用户正在输入的内容不会被覆盖两次。 */
  draft: { text: string; n: number };
  onSend: (text: string, mode?: "steer" | "followUp") => void;
  onAbort: () => void;
  onCompact: () => void;
  canCompact: boolean;
  onOpenSettings: () => void;
  model?: string;
  thinking?: string;
  error?: string;
}) {
  const [text, setText] = useState("");
  const ref = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (draft.n === 0) return;
    setText(draft.text);
    ref.current?.focus();
  }, [draft]);

  // 输入框随内容长高，最多 220px。
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 220)}px`;
  }, [text]);

  // 运行中发的消息进队列：Enter 插话，Alt+Enter 追加（和 pi 的终端界面一样）。
  // 手动压缩时也可以发：服务器等压缩结束后把它当作普通的消息发出。
  const submit = (followUp = false) => {
    const t = text.trim();
    if (!t) return;
    onSend(t, running ? (followUp ? "followUp" : "steer") : undefined);
    setText("");
  };
  const queued = [
    ...queue.steering.map((t) => ({ kind: "插话", t })),
    ...queue.followUp.map((t) => ({ kind: "追加", t })),
  ];

  return (
    <div className="composer-wrap">
      {queued.length > 0 && (
        <div className="queue" aria-label="等待送出的消息">
          {queued.map((q, i) => (
            <span className="chip" key={i} title={q.t}><b>{q.kind}</b><span>{q.t}</span></span>
          ))}
        </div>
      )}
      <form
        className="composer"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <label className="sr-only" htmlFor="prompt">消息</label>
        <textarea
          id="prompt"
          ref={ref}
          rows={1}
          value={text}
          placeholder={
            compacting ? "正在压缩上下文…（现在发的消息会在压缩结束后发出）"
            : running ? "运行中…可以接着打字：Enter 插话（这一轮做完就交给它），Alt+Enter 追加（全部做完再处理）"
            : "让 goPi 做点什么…"
          }
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            // Enter 发送（运行中是插话，Alt+Enter 追加），Shift+Enter 换行；输入法正在组字时（isComposing）不算。
            if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              submit(e.altKey);
            } else if (e.key === "Escape" && running && !e.nativeEvent.isComposing) {
              e.preventDefault();
              onAbort(); // Esc 中断（和原型、pi 的终端界面一样）
            }
          }}
        />
        <div className="composer-bar">
          {/* 模型和思考强度的小标签：点一下打开设置页修改。 */}
          <button className="pill" type="button" title="模型（点击修改）" onClick={onOpenSettings}><Icon name="cpu" /><span>{model ?? "…"}</span></button>
          {thinking && <button className="pill" type="button" title="思考强度（点击修改）" onClick={onOpenSettings}><span>思考 {thinking}</span></button>}
          <button className="pill" type="button" title="把较早的对话总结成一段摘要，腾出上下文空间" disabled={running || !canCompact} onClick={onCompact}>
            <span>压缩</span>
          </button>
          <span className="spacer" />
          {running && (
            <button className="send" type="button" data-mode="stop" aria-label="中断" title="中断" onClick={onAbort}><Icon name="stop" /></button>
          )}
          {(!running || text.trim()) && (
            <button className="send" type="submit" aria-label={running ? "插话" : "发送"} title={running ? "插话（Alt+Enter 追加）" : "发送"} disabled={!text.trim()}><Icon name="arrow-up" /></button>
          )}
        </div>
      </form>
      <div className="composer-foot">
        {error ? (
          <span className="composer-error">{error}</span>
        ) : running ? (
          <span><kbd>Enter</kbd> 插话 · <kbd>Alt+Enter</kbd> 追加 · <kbd>Esc</kbd> 中断</span>
        ) : (
          <span><kbd>Enter</kbd> 发送 · <kbd>Shift+Enter</kbd> 换行</span>
        )}
      </div>
    </div>
  );
}
