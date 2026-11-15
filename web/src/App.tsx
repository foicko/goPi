// goPi 的 Web 界面。设计来自 UI Hub 原型（web/prototype-hub，2026-11-14 定稿），骨架是 UI Hub 配方 agent-workspace：
//
//   ┌ 左栏 nav ──────────┬ 中栏 main ───────────────────────────┬ 右栏 work ─────────────┐
//   │ 工作区、新会话       │ 标题 + beui:agent-progress            │ beui:tabs               │
//   │ beui:ai-sidebar     │ beui:message-scroller（对话 Thread）   │  活动  agent-activity    │
//   │  会话 / 碰过的文件   │ 排队的插话 / 追加                      │  改动  file-diff         │
//   │ 设置、连接状态       │ beui:prompt-input                     │  Inspector（事件/请求/…）│
//   └─────────────────────┴───────────────────────────────────────┴─────────────────────────┘
//   beui:animated-toast-stack：只用于短暂的确认（已允许、已回退……）；需要处理的错误显示在输入框上方，不用 toast。
//
// 状态从哪来见 useGopi.ts（界面 = reduce(事件)）；goPi 概念到组件 props 的映射见 components/adapters.ts。
// 组件源码（components/beui）不改，换肤只在 theme.css。
//
// 快捷键用 Alt（Ctrl+N 之类被浏览器占用）：Alt+N 新会话，Alt+B 开关右栏，Alt+I 打开 Inspector；运行中 Esc 中断。

import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { CornerDownLeft, FileText, FlaskConical, FolderTree, MessageSquare, Microscope, PanelRight, Plus, Settings } from "lucide-react";
import { AISidebar, type SidebarResource } from "./components/beui/components/agents/ai-sidebar";
import { MessageScroller } from "./components/beui/components/agents/message-scroller";
import { PromptInput, type PromptAction, type PromptModel } from "./components/beui/components/agents/prompt-input";
import { AgentProgress } from "./components/beui/components/agents/loading-states/agent-progress";
import { AnimatedToastStack, useAnimatedToastStack } from "./components/beui/components/motion/animated-toast-stack";
import { cn } from "./components/beui/lib/utils";
import { useGopi } from "./useGopi";
import { Thread } from "./components/Thread";
import { SidePanel, type PanelTab } from "./components/SidePanel";
import { SettingsPage, useModelOptions } from "./components/SettingsPage";
import type { ThinkingLevel } from "./api";
import type { InspectorTab } from "./components/Inspector";
import { progressLabel, touchedFiles } from "./components/adapters";
import type { ToolView } from "./state/reducer";
import type { Decision } from "./state/events";

const DECISION_TEXT: Record<Decision, string> = { once: "已允许一次", always: "本会话总是允许", deny: "已拒绝" };
const OPEN_SETTINGS = "__settings";
const THINKING_CYCLE: ThinkingLevel[] = ["off", "low", "medium", "high", "xhigh"];

/** 右栏开没开、在哪一页，记在 localStorage（只是这个浏览器的偏好；隐私模式下读写会失败，就用默认值）。 */
function loadPref<T extends string>(key: string, fallback: T): T {
  try {
    return (localStorage.getItem(key) as T | null) ?? fallback;
  } catch {
    return fallback;
  }
}
function savePref(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // 存不下就算了：下次打开页面用默认值
  }
}

export function App() {
  const g = useGopi();
  const { view } = g;
  const { toasts, showToast, dismissToast } = useAnimatedToastStack({ defaultDuration: 2600, limit: 3 });

  // 主区显示对话还是设置页。设置页不影响会话：切回来时对话还在（事件订阅一直开着）。还没有 API key 时先打开设置页。
  const [page, setPage] = useState<"chat" | "settings">("chat");
  useEffect(() => {
    if (g.info.hasApiKey === false) setPage("settings");
  }, [g.info.hasApiKey]);

  // 右栏：宽屏默认打开（窄屏上它会盖住对话）。
  const [panel, setPanelState] = useState(() => loadPref("gopi.panel", window.matchMedia("(min-width: 1101px)").matches ? "open" : "closed") === "open");
  const setPanel = useCallback((open: boolean | ((o: boolean) => boolean)) => {
    setPanelState((prev) => {
      const next = typeof open === "function" ? open(prev) : open;
      savePref("gopi.panel", next ? "open" : "closed");
      return next;
    });
  }, []);
  const [panelTab, setPanelTabState] = useState<PanelTab>(() => loadPref<PanelTab>("gopi.panelTab", "activity"));
  const setPanelTab = useCallback((t: PanelTab) => {
    setPanelTabState(t);
    savePref("gopi.panelTab", t);
  }, []);
  const [inspectorTab, setInspectorTab] = useState<InspectorTab>("events");
  const openInspector = useCallback(() => {
    if (panel && panelTab === "inspector") setPanel(false);
    else {
      setPanel(true);
      setPanelTab("inspector");
    }
  }, [panel, panelTab, setPanel, setPanelTab]);

  // 每个会话一份草稿：切走再切回来，没发出去的字还在。
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const draft = g.current ? drafts[g.current] ?? "" : "";
  const setDraft = useCallback(
    (text: string) => {
      if (g.current) setDrafts((all) => ({ ...all, [g.current!]: text }));
    },
    [g.current],
  );
  // 运行中发出的消息是插话（这一轮的工具做完就交给模型）还是追加（全部做完再处理）。
  const [mode, setMode] = useState<"steer" | "followUp">("steer");

  // 运行中每秒刷新一次：进度条的计时、重试倒计时、活动面板的时长。
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!view.running) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [view.running]);

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (!e.altKey || e.ctrlKey || e.metaKey) return;
      const k = e.key.toLowerCase();
      if (k === "n") {
        e.preventDefault();
        g.newSession().then((id) => id && setPage("chat"));
      } else if (k === "b") {
        e.preventDefault();
        setPanel((p) => !p);
      } else if (k === "i") {
        e.preventDefault();
        openInspector();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [g.newSession, setPanel, openInspector]);

  // 左栏：会话 + 本会话读过（R）/ 改过（M）的文件。树由宿主拥有（选中和展开状态放在这里，不放在组件里）。
  const files = useMemo(() => touchedFiles(view), [view]);
  const modelOptions = useModelOptions(g.settings);
  const sidebarItems = useMemo<SidebarResource[]>(
    () => [
      {
        id: "sessions",
        label: "会话",
        kind: "folder",
        children: g.sessions.map((s) => ({ id: `s:${s.id}`, label: `${s.running ? "● " : ""}${s.title || "新会话"} · ${when(s.updatedAt || s.createdAt)}`, kind: "file" as const })),
      },
      {
        id: "files",
        label: `本会话的文件${files.length ? `（${files.length}）` : ""}`,
        kind: "folder",
        children: files.map((f) => ({ id: `f:${f.path}`, label: `${f.mark} · ${f.path}`, kind: "file" as const, disabled: true })),
      },
    ],
    [g.sessions, files],
  );

  const sending = useRef(false);
  const send = async (text: string, followUp = false) => {
    const t = text.trim();
    if (!t || sending.current) return;
    sending.current = true;
    const kind = view.running ? (followUp ? "followUp" : mode) : undefined;
    setDraft("");
    try {
      await g.send(t, kind);
      if (kind) showToast({ title: kind === "steer" ? "已插话" : "已追加", description: kind === "steer" ? "这一轮的工具做完后交给模型" : "agent 全部做完后再处理", status: "info" });
    } catch {
      setDraft(t); // 没送出去：放回输入框（错误显示在输入框上方）
    } finally {
      sending.current = false;
    }
  };

  const decide = useCallback(
    (tool: ToolView, d: Decision) => {
      g.decide(tool.id, d);
      showToast({ title: DECISION_TEXT[d], description: tool.name, status: d === "deny" ? "neutral" : "success" });
    },
    [g.decide, showToast],
  );

  const branch = async (timestamp: number) => {
    const text = await g.branch(timestamp);
    if (text === undefined) return;
    setDraft(text);
    showToast({ title: "已回到这条消息之前", description: "原来的内容仍保存在会话文件里", status: "success" });
  };

  const canCompact = view.items.some((i) => i.kind === "assistant");
  const actions: PromptAction[] = [
    { value: "compact", label: "压缩上下文", description: "把较早的对话总结成摘要，腾出上下文（pi 的 /compact）", disabled: !canCompact },
    { value: "reload", label: "重新读取项目说明", description: "AGENTS.md / CLAUDE.md 改过之后用" },
    { value: "new", label: "新会话", description: "Alt+N" },
    { value: "settings", label: "模型设置", description: "模型、接口、API key、思考强度" },
  ];
  const onAction = async (action: string) => {
    if (action === "compact") g.compact();
    else if (action === "new") g.newSession();
    else if (action === "settings") setPage("settings");
    else if (action === "reload") {
      const loaded = await g.reloadContext();
      if (loaded) showToast({ title: loaded.length ? `已重载 ${loaded.length} 份项目说明` : "当前会话没有项目说明", status: "success" });
    }
  };

  // 模型选择器：所有服务商下的模型，选中的只改这个会话（同时存成新会话的默认值，pi 的 setModel + persist）。
  // 服务商没有 key 的模型不能选；最后一项打开设置页。演示模式用的是固定的假模型，只显示它。
  const session = g.sessions.find((s) => s.id === g.current);
  const sessionModel = session?.model;
  const selected = modelOptions.find((m) => sessionModel && m.provider === sessionModel.provider && m.model === sessionModel.model);
  const models: PromptModel[] =
    g.info.demo || !modelOptions.length
      ? g.info.model
        ? [{ value: g.info.model, label: g.info.model }, { value: OPEN_SETTINGS, label: "管理模型…" }]
        : [{ value: OPEN_SETTINGS, label: "添加模型…" }]
      : [
          ...modelOptions.map((m) => ({
            value: m.value,
            disabled: !m.usable,
            label: (
              <span className="flex min-w-0 items-baseline gap-1.5" title={m.usable ? undefined : `${m.providerName} 还没有 API key`}>
                <span className="truncate">{m.label}</span>
                <span className="flex-none text-[11px] text-muted-foreground">{m.usable ? m.providerName : "缺 key"}</span>
              </span>
            ),
          })),
          { value: OPEN_SETTINGS, label: "管理模型…" },
        ];
  const modelValue = g.info.demo ? g.info.model : selected?.value;
  // 思考强度：这个会话的。点一下换到下一档（pi 的 Shift+Tab 循环）；模型不支持思考时不显示。
  const thinking = g.info.demo ? g.info.thinkingLevel : sessionModel?.thinkingLevel;
  const canThink = !g.info.demo && (selected?.reasoning ?? false);
  const cycleThinking = () => {
    const i = THINKING_CYCLE.indexOf((thinking ?? "off") as ThinkingLevel);
    g.selectModel({ thinkingLevel: THINKING_CYCLE[(i + 1) % THINKING_CYCLE.length] });
  };

  // 键盘：运行中 Alt+Enter 追加、Esc 中断；输入法组字时都不算。
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing || !view.running) return;
    if (e.key === "Enter" && e.altKey) {
      e.preventDefault();
      send(draft, true);
    } else if (e.key === "Escape") {
      e.preventDefault();
      g.abort();
    }
  };

  if (g.unauthorized) {
    return (
      <div className="flex min-h-screen items-center justify-center p-6">
        <div className="max-w-md rounded-2xl border border-border p-6 text-sm leading-relaxed">
          <h1 className="mb-2 text-base font-semibold">需要启动 token</h1>
          <p className="text-muted-foreground">
            请打开 gopi 启动时在终端里打印的网址（形如 <code className="font-mono">http://127.0.0.1:8787/api/auth?token=…</code>）。
          </p>
        </div>
      </div>
    );
  }

  const current = g.sessions.find((s) => s.id === g.current);
  const placeholder = view.compacting
    ? "正在压缩上下文…（现在发的消息会在压缩结束后发出）"
    : view.running
      ? mode === "steer"
        ? "插话：这一轮的工具做完后交给模型（Alt+Enter 追加）"
        : "追加：agent 全部做完后再处理"
      : "让 goPi 做点什么…";

  return (
    <div className={cn("ws", panel && "ws-with-panel")}>
      <aside className="ws-side" aria-label="会话和文件">
        <div className="flex items-center justify-between gap-2 px-3 pb-2 pt-3">
          <div className="flex min-w-0 items-center gap-2">
            <span className="inline-flex size-7 flex-none items-center justify-center rounded-lg bg-primary text-sm font-semibold text-primary-foreground" aria-hidden>
              π
            </span>
            <div className="min-w-0">
              <p className="flex items-center gap-1.5 text-sm font-semibold">
                {baseName(g.info.cwd)}
                {g.info.demo && <span className="rounded bg-muted px-1 text-[10px] font-normal text-muted-foreground">演示</span>}
              </p>
              <p className="truncate font-mono text-[11px] text-muted-foreground" title={g.info.cwd}>
                {g.info.cwd ?? "…"}
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={() => g.newSession().then((id) => id && setPage("chat"))}
            aria-label="新会话（Alt+N）"
            title="新会话（Alt+N）"
            className="ws-icon-btn flex-none"
          >
            <Plus className="size-4" aria-hidden />
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-1.5" data-hub-component="beui:ai-sidebar">
          <AISidebar
            items={sidebarItems}
            activeId={page === "chat" && g.current ? `s:${g.current}` : null}
            defaultExpandedIds={["sessions", "files"]}
            onActiveChange={(id) => {
              if (!id.startsWith("s:")) return;
              g.setCurrent(id.slice(2));
              setPage("chat");
            }}
            renderIcon={(item) => (item.id.startsWith("f:") ? <FileText className="size-4" /> : item.id.startsWith("s:") ? <MessageSquare className="size-4" /> : undefined)}
            // 组件默认的行菜单是"重命名 / 移动"，goPi 的会话不支持这两件事，换成 goPi 自己的操作。
            renderMenu={(item, { close }) => (
              <SidebarMenu
                item={item}
                close={close}
                onOpen={(id) => {
                  g.setCurrent(id);
                  setPage("chat");
                }}
                onNew={() => g.newSession().then((id) => id && setPage("chat"))}
                onCopied={() => showToast({ title: "已复制会话 ID", status: "success" })}
                onChanges={() => {
                  setPanel(true);
                  setPanelTab("changes");
                }}
              />
            )}
            ariaLabel="会话和文件"
          />
        </div>
        <div className="flex flex-col gap-1 border-t border-border p-2">
          <button
            type="button"
            aria-current={page === "settings" ? "page" : undefined}
            onClick={() => setPage(page === "settings" ? "chat" : "settings")}
            className={cn("ws-icon-btn w-full justify-start px-2", page === "settings" && "bg-muted text-foreground")}
          >
            <Settings className="size-4" aria-hidden />
            设置
            {g.info.hasApiKey === false && <span className="ml-auto rounded bg-warning/15 px-1.5 text-[11px] text-warning">缺 API key</span>}
          </button>
          <p className="flex items-center gap-2 px-2 text-[11px] text-muted-foreground">
            <span className={cn("size-1.5 rounded-full", g.connected ? "bg-success" : "bg-warning")} aria-hidden />
            {g.connected ? "SSE 已连接" : "连接中…"}
            <span className="ml-auto font-mono">{location.host}</span>
          </p>
        </div>
      </aside>

      <main className="ws-main">
        <header className="ws-head">
          <div className="min-w-0">
            <h1 className="truncate text-sm font-semibold">{page === "settings" ? "设置" : current?.title || "新会话"}</h1>
            <p className="truncate font-mono text-[11px] text-muted-foreground">
              {(page === "chat" && current?.model?.label) || g.info.model || "…"}
              {page === "chat" && thinking ? ` · 思考 ${thinking}` : ""}
            </p>
          </div>
          <div className="flex items-center gap-2">
            {page === "chat" && view.running && (
              <div data-hub-component="beui:agent-progress" role="status" aria-live="polite">
                <AgentProgress label={progressLabel(view, now)} running elapsedSeconds={view.startedAt ? Math.max(0, (now - view.startedAt) / 1000) : 0} className="text-sm" />
              </div>
            )}
            <button
              type="button"
              onClick={openInspector}
              aria-pressed={panel && panelTab === "inspector"}
              title="Inspector：事件、请求、原始响应、用量（Alt+I）"
              className="ws-icon-btn"
            >
              <Microscope className="size-4" aria-hidden />
              <span className="hidden sm:inline">Inspector</span>
            </button>
            <button type="button" onClick={() => setPanel((p) => !p)} aria-pressed={panel} aria-label="右栏（Alt+B）" title="右栏：活动、改动、Inspector（Alt+B）" className="ws-icon-btn">
              <PanelRight className="size-4" aria-hidden />
            </button>
          </div>
        </header>

        {page === "settings" ? (
          <SettingsPage demo={g.info.demo} onSaved={g.settingsChanged} onClose={() => setPage("chat")} />
        ) : (
          <>
            <MessageScroller
              busy={view.running}
              label="对话"
              className="min-h-0 flex-1"
              // relative：让对话里绝对定位的元素（比如 file-diff 里给读屏用的 sr-only 文字）以滚动区域为参照、被它裁掉。
              // 不加的话它们以 body 为参照，停在长对话的末尾，把整个页面撑高，浏览器出现页面级滚动条，整页会偏移。
              viewportClassName="relative px-6 py-6"
              contentClassName="min-h-full"
              data-hub-component="beui:message-scroller"
            >
              {view.items.length === 0 && !view.running ? (
                <Welcome
                  model={current?.model?.label ?? g.info.model}
                  cwd={g.info.cwd}
                  onPick={(text) => {
                    setDraft(text);
                    // 填进去之后把光标放到输入框里，直接按 Enter 就能发（PromptInput 不转发 ref，只好按位置找）。
                    requestAnimationFrame(() => document.querySelector<HTMLTextAreaElement>(".ws-compose textarea")?.focus());
                  }}
                />
              ) : (
                <Thread view={view} onDecide={decide} onBranch={branch} onRestore={setDraft} />
              )}
            </MessageScroller>

            <div className="ws-compose" data-hub-component="beui:prompt-input">
              {(view.queue.steering.length > 0 || view.queue.followUp.length > 0) && (
                <ul className="mb-2 flex flex-wrap gap-1.5" aria-label="等待送出的消息">
                  {view.queue.steering.map((t, i) => (
                    <li key={`s${i}`} className="ws-chip" title={t}>
                      <b>插话</b> {t}
                    </li>
                  ))}
                  {view.queue.followUp.map((t, i) => (
                    <li key={`f${i}`} className="ws-chip" title={t}>
                      <b>追加</b> {t}
                    </li>
                  ))}
                </ul>
              )}
              {g.error && (
                <p role="alert" className="mb-2 flex items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-1.5 text-sm text-destructive">
                  <span className="min-w-0 break-words">{g.error}</span>
                  <button type="button" onClick={g.clearError} className="flex-none text-xs underline">
                    知道了
                  </button>
                </p>
              )}
              <PromptInput
                key={g.current}
                aria-label="消息"
                value={draft}
                onValueChange={setDraft}
                models={models}
                model={modelValue}
                onModelChange={(m) => {
                  if (m === OPEN_SETTINGS) return setPage("settings");
                  const opt = modelOptions.find((x) => x.value === m);
                  if (opt) g.selectModel({ provider: opt.provider, model: opt.model });
                }}
                actions={actions}
                onAction={onAction}
                onSubmit={(text) => send(text)}
                loading={view.running && !draft.trim()}
                onStop={() => g.abort()}
                onKeyDown={onKeyDown}
                minRows={1}
                maxRows={10}
                placeholder={placeholder}
                leadingAction={
                  view.running ? (
                    <div role="group" aria-label="运行中发送的方式" className="flex rounded-lg bg-muted p-0.5 text-xs">
                      {(["steer", "followUp"] as const).map((m) => (
                        <button
                          key={m}
                          type="button"
                          aria-pressed={mode === m}
                          onClick={() => setMode(m)}
                          className={cn("rounded-md px-2 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring", mode === m ? "bg-background text-foreground shadow-sm" : "text-muted-foreground")}
                        >
                          {m === "steer" ? "插话" : "追加"}
                        </button>
                      ))}
                    </div>
                  ) : canThink && thinking ? (
                    <button
                      type="button"
                      onClick={cycleThinking}
                      title="这个会话的思考强度：点一下换到下一档"
                      className="rounded-md px-2 py-1 text-xs text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      思考 {thinking}
                    </button>
                  ) : g.info.demo && thinking ? (
                    <span className="px-2 py-1 text-xs text-muted-foreground">思考 {thinking}</span>
                  ) : undefined
                }
              />
              <p className="ws-hint">
                {view.running ? (
                  <>
                    <kbd>Enter</kbd> {mode === "steer" ? "插话" : "追加"} · <kbd>Alt+Enter</kbd> 追加 · <kbd>Esc</kbd> 中断 · 输入框为空时按钮是停止
                  </>
                ) : (
                  <>
                    <kbd>Enter</kbd> 发送 · <kbd>Shift+Enter</kbd> 换行 · <kbd>Alt+N</kbd> 新会话 · <kbd>Alt+B</kbd> 右栏 · <kbd>Alt+I</kbd> Inspector
                  </>
                )}
              </p>
            </div>
          </>
        )}
      </main>

      {/* 窄屏上右栏盖在对话上：点外面的遮罩关掉它（宽屏时 layout.css 把遮罩隐藏）。 */}
      {panel && <div className="ws-backdrop" aria-hidden onClick={() => setPanel(false)} />}
      {panel && (
        <aside className="ws-panel" aria-label="活动、改动和 Inspector" data-hub-component="beui:tabs">
          <SidePanel
            view={view}
            log={g.log}
            logVersion={g.logVersion}
            now={now}
            tab={panelTab}
            onTab={setPanelTab}
            inspectorTab={inspectorTab}
            onInspectorTab={setInspectorTab}
            onClose={() => setPanel(false)}
          />
        </aside>
      )}

      <AnimatedToastStack toasts={toasts} onDismiss={dismissToast} position="bottom-right" placement="fixed" />
    </div>
  );
}

/** 左栏的行菜单（AISidebar 的 renderMenu）。 */
function SidebarMenu({
  item,
  close,
  onOpen,
  onNew,
  onCopied,
  onChanges,
}: {
  item: SidebarResource;
  close: () => void;
  onOpen: (id: string) => void;
  onNew: () => void;
  onCopied: () => void;
  onChanges: () => void;
}) {
  const run = (f: () => void) => () => {
    close();
    f();
  };
  const cls = "flex w-full items-center rounded-lg px-2.5 py-1.5 text-left text-sm outline-none hover:bg-muted focus-visible:bg-muted";
  if (item.id.startsWith("s:")) {
    const id = item.id.slice(2);
    return (
      <>
        <button type="button" className={cls} onClick={run(() => onOpen(id))}>
          打开
        </button>
        <button type="button" className={cls} onClick={run(() => navigator.clipboard?.writeText(id).then(onCopied))}>
          复制会话 ID
        </button>
      </>
    );
  }
  if (item.id === "sessions") {
    return (
      <button type="button" className={cls} onClick={run(onNew)}>
        新会话
      </button>
    );
  }
  return (
    <button type="button" className={cls} onClick={run(onChanges)}>
      在右栏查看改动
    </button>
  );
}

// 欢迎页的示例：点一下填进输入框（不直接发出去，可以先改）。
const EXAMPLES: { icon: ReactNode; text: string }[] = [
  { icon: <FolderTree className="size-4" aria-hidden />, text: "看看这个项目的结构，用几句话介绍它" },
  { icon: <FlaskConical className="size-4" aria-hidden />, text: "运行测试；有失败的话，找出原因" },
  { icon: <FileText className="size-4" aria-hidden />, text: "检查 README 里有没有和代码对不上的地方" },
];

function Welcome({ model, cwd, onPick }: { model?: string; cwd?: string; onPick: (text: string) => void }) {
  return (
    <div className="mx-auto flex min-h-full max-w-[560px] flex-col justify-center gap-6 py-10">
      <div className="flex flex-col gap-3">
        <span className="inline-flex size-10 items-center justify-center rounded-xl bg-primary text-lg font-semibold text-primary-foreground" aria-hidden>
          π
        </span>
        <h2 className="text-2xl font-semibold tracking-tight">让 goPi 做点什么</h2>
        <p className="text-sm leading-relaxed text-muted-foreground">
          它可以读文件、改代码、运行命令。会改动东西的工具（write、edit、bash）运行前会在对话里问你；右栏记录它做的每一步和改过的每个文件，Inspector 里能看到每次实际发给模型的请求。
        </p>
      </div>
      <ul className="flex flex-col gap-2" aria-label="试试这些">
        {EXAMPLES.map((e) => (
          <li key={e.text}>
            <button
              type="button"
              onClick={() => onPick(e.text)}
              className="group flex w-full items-center gap-3 rounded-xl border border-border px-3.5 py-2.5 text-left text-sm text-foreground/85 outline-none transition-colors hover:border-(--color-border-strong) hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring"
            >
              <span className="text-muted-foreground group-hover:text-foreground">{e.icon}</span>
              <span className="min-w-0 flex-1">{e.text}</span>
              <CornerDownLeft className="size-3.5 text-muted-foreground/0 transition-colors group-hover:text-muted-foreground" aria-hidden />
            </button>
          </li>
        ))}
      </ul>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs text-muted-foreground">
        <dt>模型</dt>
        <dd className="truncate font-mono text-foreground/80">{model || "未知"}</dd>
        <dt>工作目录</dt>
        <dd className="truncate font-mono text-foreground/80" title={cwd}>
          {cwd || "…"}
        </dd>
      </dl>
    </div>
  );
}

/** 会话列表里的时间：今天的只显示时刻，更早的显示日期。 */
function when(ms: number) {
  const d = new Date(ms);
  const today = new Date();
  return d.toDateString() === today.toDateString()
    ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : `${d.toLocaleDateString([], { month: "numeric", day: "numeric" })} ${d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`;
}

function baseName(p?: string) {
  if (!p) return "goPi";
  const parts = p.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] ?? p;
}
