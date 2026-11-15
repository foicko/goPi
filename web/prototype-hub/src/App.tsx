// goPi 工作台原型（第二版）：在现有 Web UI 的基础上，用 UI Hub 的真组件重新搭。
//
// 骨架来自 UI Hub 配方 agent-workspace（ui_hub_compose）：
//
//   ┌ 左栏 nav ─────┬ 中栏 main ───────────────────────┬ 右栏 work ──────┐
//   │ beui:ai-sidebar │ 标题 + beui:agent-progress        │ beui:tabs        │
//   │ 会话 / 碰过的文件│ beui:message-scroller（对话）      │  活动 agent-activity│
//   │                │ 排队的插话 / 追加                  │  改动 file-diff   │
//   │                │ beui:prompt-input                 │  事件（线上事件流）│
//   └────────────────┴──────────────────────────────────┴─────────────────┘
//   beui:animated-toast-stack：只用于短暂的确认（已允许、已回退……），需要处理的错误不用 toast。
//
// 数据层和正式前端相同（useGopi：api.ts + reducer.ts），所以它连的是真实的 gopi 后端。

import { useCallback, useEffect, useMemo, useState, type KeyboardEvent } from "react";
import { FileText, MessageSquare, PanelRight, Plus } from "lucide-react";
import { AISidebar, type SidebarResource } from "./components/beui/components/agents/ai-sidebar";
import { MessageScroller } from "./components/beui/components/agents/message-scroller";
import { PromptInput, type PromptAction } from "./components/beui/components/agents/prompt-input";
import { AgentProgress } from "./components/beui/components/agents/loading-states/agent-progress";
import { AnimatedToastStack, useAnimatedToastStack } from "./components/beui/components/motion/animated-toast-stack";
import { cn } from "./components/beui/lib/utils";
import { useGopi } from "./gopi/useGopi";
import { ThreadItems } from "./gopi/Thread";
import { SidePanel } from "./gopi/SidePanel";
import { progressLabel, touchedFiles } from "./gopi/adapters";
import type { ToolView } from "../../src/state/reducer";
import type { Decision } from "../../src/state/events";

const DECISION_TEXT: Record<Decision, string> = { once: "已允许一次", always: "本会话总是允许", deny: "已拒绝" };

export default function App() {
  const g = useGopi();
  const { view } = g;
  const { toasts, showToast, dismissToast } = useAnimatedToastStack({ defaultDuration: 2600, limit: 3 });
  // 右栏默认只在宽屏打开；窄屏上它会盖住对话，所以要用户自己点开（Alt+B）。
  const [panel, setPanel] = useState(() => window.matchMedia("(min-width: 1101px)").matches);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [mode, setMode] = useState<"steer" | "followUp">("steer");
  const draft = g.current ? drafts[g.current] ?? "" : "";
  const setDraft = useCallback(
    (text: string) => {
      if (g.current) setDrafts((all) => ({ ...all, [g.current!]: text }));
    },
    [g.current],
  );

  // 运行中每秒刷新一次，给进度条和活动面板算已用时间。
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!view.running) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [view.running]);

  // Alt+N 新会话、Alt+B 开关右栏（和正式前端一样用 Alt：Ctrl 组合键多半被浏览器占用）。
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (!e.altKey || e.ctrlKey || e.metaKey) return;
      const k = e.key.toLowerCase();
      if (k === "n") {
        e.preventDefault();
        g.newSession();
      } else if (k === "b") {
        e.preventDefault();
        setPanel((p) => !p);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [g.newSession]);

  // 左栏：会话 + 本会话读过（R）/改过（M）的文件。树由宿主拥有（hub 的 gotcha：选中和展开状态放在宿主里）。
  const files = useMemo(() => touchedFiles(view), [view]);
  const sidebarItems = useMemo<SidebarResource[]>(
    () => [
      {
        id: "sessions",
        label: "会话",
        kind: "folder",
        children: g.sessions.map((s) => ({ id: `s:${s.id}`, label: (s.running ? "● " : "") + (s.title || "新会话"), kind: "file" as const })),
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

  const send = async (text: string) => {
    const t = text.trim();
    if (!t) return;
    setDraft("");
    try {
      await g.send(t, view.running ? mode : undefined);
      if (view.running) showToast({ title: mode === "steer" ? "已插话" : "已追加", description: "会在合适的时机送给模型", status: "info" });
    } catch {
      setDraft(t); // 没送出去：放回输入框
    }
  };

  const decide = useCallback(
    (tool: ToolView, d: Decision) => {
      g.decide(tool.id, d);
      showToast({ title: DECISION_TEXT[d], description: tool.name, status: d === "deny" ? "neutral" : "success" });
    },
    [g.decide, showToast],
  );

  const actions: PromptAction[] = [
    { value: "compact", label: "压缩上下文", description: "把较早的对话总结成摘要（pi 的 /compact）" },
    { value: "reload", label: "重新读取项目说明", description: "AGENTS.md / CLAUDE.md 改过之后用" },
    { value: "new", label: "新会话", description: "Alt+N" },
  ];
  const onAction = async (action: string) => {
    if (action === "compact") g.compact();
    else if (action === "new") g.newSession();
    else if (action === "reload") {
      const files = await g.reloadContext();
      if (files) showToast({ title: files.length ? `已重载 ${files.length} 份项目说明` : "当前会话没有项目说明", status: "success" });
    }
  };

  // 运行中：输入框有字时按钮是"发送"（按当前模式插话 / 追加），空的时候是"停止"。Alt+Enter 总是追加。
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && e.altKey && view.running && !e.nativeEvent.isComposing) {
      e.preventDefault();
      const t = draft.trim();
      if (!t) return;
      setDraft("");
      g.send(t, "followUp")
        .then(() => showToast({ title: "已追加", description: "agent 做完当前的事之后处理", status: "info" }))
        .catch(() => setDraft(t));
    }
  };

  const current = g.sessions.find((s) => s.id === g.current);

  if (g.unauthorized) {
    return (
      <div className="flex min-h-screen items-center justify-center p-6">
        <div className="max-w-md rounded-2xl border border-border p-6 text-sm leading-relaxed">
          <h1 className="mb-2 text-base font-semibold">需要登录</h1>
          <p className="text-muted-foreground">
            打开 gopi 启动时打印的"开发模式（Vite）"那个网址，例如 <code className="font-mono">http://127.0.0.1:5174/api/auth?token=…</code>。
          </p>
        </div>
      </div>
    );
  }

  return (
    <div className={cn("ws", panel && "ws-with-panel")}>
      <aside className="ws-side" aria-label="会话和文件">
        <div className="flex items-center justify-between px-3 pb-2 pt-3">
          <div className="min-w-0">
            <p className="text-sm font-semibold">goPi</p>
            <p className="truncate font-mono text-[11px] text-muted-foreground" title={g.info.cwd}>
              {g.info.cwd ?? "…"}
            </p>
          </div>
          <button type="button" onClick={g.newSession} aria-label="新会话（Alt+N）" title="新会话（Alt+N）" className="ws-icon-btn">
            <Plus className="size-4" aria-hidden />
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-1.5" data-hub-component="beui:ai-sidebar">
          <AISidebar
            items={sidebarItems}
            activeId={g.current ? `s:${g.current}` : null}
            defaultExpandedIds={["sessions", "files"]}
            onActiveChange={(id) => id.startsWith("s:") && g.setCurrent(id.slice(2))}
            renderIcon={(item) => (item.id.startsWith("f:") ? <FileText className="size-4" /> : item.id.startsWith("s:") ? <MessageSquare className="size-4" /> : undefined)}
            // 组件默认的行菜单是"重命名 / 移动"，goPi 的会话不支持这两件事，换成 goPi 自己的操作。
            renderMenu={(item, { close }) => (
              <SidebarMenu
                item={item}
                close={close}
                onOpen={(id) => g.setCurrent(id)}
                onNew={g.newSession}
                onCopied={() => showToast({ title: "已复制会话 ID", status: "success" })}
                onPanel={() => setPanel(true)}
              />
            )}
            ariaLabel="会话和文件"
          />
        </div>
        <div className="flex items-center gap-2 border-t border-border px-3 py-2 text-[11px] text-muted-foreground">
          <span className={cn("size-1.5 rounded-full", g.connected ? "bg-success" : "bg-warning")} aria-hidden />
          {g.connected ? "已连接" : "连接中…"}
          {g.info.demo && <span className="rounded bg-muted px-1">演示</span>}
        </div>
      </aside>

      <main className="ws-main">
        <header className="ws-head">
          <div className="min-w-0">
            <h1 className="truncate text-sm font-semibold">{current?.title || "新会话"}</h1>
            <p className="font-mono text-[11px] text-muted-foreground">
              {g.info.model ?? "…"}
              {g.info.thinkingLevel ? ` · 思考 ${g.info.thinkingLevel}` : ""}
            </p>
          </div>
          <div className="flex items-center gap-3">
            {view.running && (
              <div data-hub-component="beui:agent-progress">
              <AgentProgress
                label={progressLabel(view)}
                running
                elapsedSeconds={view.startedAt ? Math.max(0, (now - view.startedAt) / 1000) : 0}
                className="text-sm"
              />
              </div>
            )}
            <button
              type="button"
              onClick={() => setPanel((p) => !p)}
              aria-pressed={panel}
              aria-label="活动面板（Alt+B）"
              title="活动面板（Alt+B）"
              className="ws-icon-btn"
            >
              <PanelRight className="size-4" aria-hidden />
            </button>
          </div>
        </header>

        <MessageScroller
          busy={view.running}
          label="对话"
          className="min-h-0 flex-1"
          viewportClassName="px-6 py-6"
          contentClassName="min-h-full"
          data-hub-component="beui:message-scroller"
        >
          {view.items.length === 0 && !view.running ? (
            <Welcome model={g.info.model} />
          ) : (
            <ThreadItems
              view={view}
              onDecide={decide}
              onBranch={async (ts) => {
                const text = await g.branch(ts);
                if (text !== undefined) {
                  setDraft(text);
                  showToast({ title: "已回到这条消息之前", description: "原来的内容仍保存在会话文件里", status: "success" });
                }
              }}
              onRestore={setDraft}
            />
          )}
        </MessageScroller>

        <div className="ws-compose" data-hub-component="beui:prompt-input">
          {(view.queue.steering.length > 0 || view.queue.followUp.length > 0) && (
            <ul className="mb-2 flex flex-wrap gap-1.5" aria-label="排队的消息">
              {view.queue.steering.map((t, i) => (
                <li key={`s${i}`} className="ws-chip">
                  <b>插话</b> {t}
                </li>
              ))}
              {view.queue.followUp.map((t, i) => (
                <li key={`f${i}`} className="ws-chip">
                  <b>追加</b> {t}
                </li>
              ))}
            </ul>
          )}
          {g.error && (
            <p role="alert" className="mb-2 flex items-center justify-between rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-1.5 text-sm text-destructive">
              {g.error}
              <button type="button" onClick={g.clearError} className="text-xs underline">
                知道了
              </button>
            </p>
          )}
          <PromptInput
            value={draft}
            onValueChange={setDraft}
            models={g.info.model ? [{ value: g.info.model, label: g.info.model }] : []}
            model={g.info.model}
            actions={actions}
            onAction={onAction}
            onSubmit={send}
            loading={view.running && !draft.trim()}
            onStop={() => g.abort()}
            onKeyDown={onKeyDown}
            minRows={1}
            maxRows={10}
            placeholder={view.running ? (mode === "steer" ? "插话：这一轮的工具做完后送给模型" : "追加：agent 全部做完后再处理") : "让 goPi 做点什么…"}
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
              ) : undefined
            }
          />
          <p className="ws-hint">
            {view.running ? (
              <>
                <kbd>Enter</kbd> {mode === "steer" ? "插话" : "追加"} · <kbd>Alt+Enter</kbd> 追加 · 输入框为空时按钮是停止
              </>
            ) : (
              <>
                <kbd>Enter</kbd> 发送 · <kbd>Shift+Enter</kbd> 换行 · <kbd>Alt+N</kbd> 新会话 · <kbd>Alt+B</kbd> 活动面板
              </>
            )}
          </p>
        </div>
      </main>

      {panel && (
        <aside className="ws-panel" aria-label="活动、改动和事件" data-hub-component="beui:tabs">
          <SidePanel view={view} log={g.log} logVersion={g.logVersion} now={now} />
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
  onPanel,
}: {
  item: SidebarResource;
  close: () => void;
  onOpen: (id: string) => void;
  onNew: () => void;
  onCopied: () => void;
  onPanel: () => void;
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
    <button type="button" className={cls} onClick={run(onPanel)}>
      在右栏查看改动
    </button>
  );
}

function Welcome({ model }: { model?: string }) {
  return (
    <div className="mx-auto flex max-w-[560px] flex-col gap-3 py-16">
      <h2 className="text-xl font-semibold">让 goPi 做点什么</h2>
      <p className="text-sm leading-relaxed text-muted-foreground">
        它可以读文件、改代码、运行命令。会改动东西的工具（write、edit、bash）运行前会在对话里问你；右边的面板记录它做的每一步和改过的每个文件。
      </p>
      {model && <p className="font-mono text-xs text-muted-foreground">当前模型：{model}</p>}
    </div>
  );
}
