// 右栏：答案旁边的"工作与证据"（UI Hub 配方 agent-workspace 的 activity / artifact 槽位），加上 goPi 的 Inspector。
//
//   活动       beui:agent-activity  每次运行一段，只追加的执行轨迹：思考、回答、读 / 改 / 运行了什么；点一步，对话滚到那里
//   改动       beui:file-diff       本会话改过的文件，一个文件一项（多次 write / edit 合在一起），上面一行总览
//   Inspector （goPi 自己的）        事件、模型调用（请求 + 原始流 + 用量）、累计用量（学习用，见 Inspector.tsx）
//
// 三页用 beui:tabs 切换；当前页由 App 控制（Alt+I 直接跳到 Inspector）。右栏和对话并排，不用弹窗。
//
// 性能（2026-11-16 检查）：beui 的 TabsContent 不卸载隐藏的页，只加 hidden，于是看"活动"时 Inspector
// 的事件列表也每帧重算。这里只给当前页传内容，另外两页是空的。活动页每段运行单独 memo（见 RunBlock），
// 改动页的合并结果在输入没变时复用（见 useChangesByFile）。

import { memo, useMemo, useRef, useState, type MouseEvent, type ReactNode } from "react";
import { Activity, FileDiff as FileDiffIcon, Microscope, X } from "lucide-react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./beui/components/motion/tabs";
import { AgentActivity, type AgentActivityItem } from "./beui/components/agents/agent-activity";
import { FileDiff } from "./beui/components/agents/file-diff";
import type { SessionView, ToolView } from "../state/reducer";
import type { Envelope } from "../state/events";
import { fileChange, runsOf, type FileChange, type Run } from "./adapters";
import { FileLabel, splitPath } from "./FileLabel";
import type { FileDiffLine } from "./beui/components/agents/file-diff";
import { Inspector, type InspectorTab } from "./Inspector";
import type { SessionStats } from "../api";

export type PanelTab = "activity" | "changes" | "inspector";

export function SidePanel({
  view,
  log,
  logVersion,
  now,
  tab,
  onTab,
  inspectorTab,
  onInspectorTab,
  stats,
  statsKey,
  onClose,
  onJump,
}: {
  view: SessionView;
  log: Envelope[];
  logVersion: number;
  now: number;
  tab: PanelTab;
  onTab: (t: PanelTab) => void;
  inspectorTab: InspectorTab;
  onInspectorTab: (t: InspectorTab) => void;
  /** Inspector 用量页的上下文窗口：取统计的函数，和变了就重取的键。 */
  stats?: () => Promise<SessionStats | undefined>;
  statsKey?: string;
  /** 关闭右栏。窄屏上右栏盖在对话上面，没有这个按钮就只能按 Alt+B。 */
  onClose: () => void;
  /** 活动页点了一步：对话滚到它（"item:<key>" 或 "tool:<id>"，对应 Thread 里的 data-anchor）。 */
  onJump: (anchor: string) => void;
}) {
  // 只依赖 view：运行中每秒一次的 now 只影响最后一段的秒数（在下面单独算）。
  const runs = useMemo(() => runsOf(view), [view]);
  const changes = useChangesByFile(view.tools);
  const started = view.taskStartedAt ?? view.startedAt;
  const liveSeconds = view.running && started ? Math.max(0, (now - started) / 1000) : undefined;
  // 活动页的点击都走这里（事件委托）：条目里的按钮带 data-jump。
  const onActivityClick = (e: MouseEvent) => {
    const el = (e.target as HTMLElement).closest<HTMLElement>("[data-jump]");
    if (el?.dataset.jump) onJump(el.dataset.jump);
  };
  return (
    <Tabs value={tab} onValueChange={(v) => onTab(v as PanelTab)} variant="pill" className="flex h-full min-h-0 flex-col">
      <div className="flex min-h-[52px] flex-none items-center justify-between gap-2 border-b border-border px-3 py-2">
        <TabsList aria-label="工作区面板">
          <TabsTrigger value="activity" icon={<Activity className="size-3.5" aria-hidden />}>
            活动
            {view.running && <span className="ws-live-dot" aria-label="正在运行" />}
          </TabsTrigger>
          <TabsTrigger value="changes" icon={<FileDiffIcon className="size-3.5" aria-hidden />}>
            改动{changes.length ? ` ${changes.length}` : ""}
          </TabsTrigger>
          <TabsTrigger value="inspector" icon={<Microscope className="size-3.5" aria-hidden />}>
            Inspector
          </TabsTrigger>
        </TabsList>
        <button type="button" onClick={onClose} aria-label="关闭右栏（Alt+B）" title="关闭右栏（Alt+B）" className="ws-icon-btn flex-none">
          <X className="size-4" aria-hidden />
        </button>
      </div>
      {/* Inspector 的事件列表自己滚动（虚拟列表），所以那一页外层不滚。 */}
      <div className={tab === "inspector" ? "flex min-h-0 flex-1 flex-col p-3" : "min-h-0 flex-1 overflow-y-auto p-3"} data-panel-scroll>
        <TabsContent value="activity">
          {tab === "activity" &&
            (runs.length === 0 ? (
              <Empty icon={<Activity className="size-4" aria-hidden />}>发一条消息后，这里按时间记录 agent 做的每一步。点一步，对话会滚到那里。</Empty>
            ) : (
              <ol className="flex flex-col gap-4" data-hub-component="beui:agent-activity" onClick={onActivityClick}>
                {runs.map((run, i) => (
                  <RunBlock key={run.key} run={run} last={i === runs.length - 1} seconds={run.working ? liveSeconds : run.seconds} />
                ))}
              </ol>
            ))}
        </TabsContent>
        <TabsContent value="changes">{tab === "changes" && <ChangesPage changes={changes} />}</TabsContent>
        <TabsContent value="inspector" className="flex min-h-0 flex-1 flex-col">
          {tab === "inspector" && <Inspector log={log} version={logVersion} tab={inspectorTab} onTab={onInspectorTab} stats={stats} statsKey={statsKey} />}
        </TabsContent>
      </div>
    </Tabs>
  );
}

/**
 * 一段运行。memo 的比较用 run.deps（这段用到的 Item 和 ToolView 对象）：reducer 不可变，对象都没换就是没变，
 * 已经结束的运行在流式输出和每秒计时时都不重绘。条目的 target / label 包成带 data-jump 的按钮，点了滚到对话里。
 */
const RunBlock = memo(
  function RunBlock({ run, last, seconds }: { run: Run; last: boolean; seconds?: number }) {
    const items = useMemo(() => run.items.map(withJump), [run.items]);
    const summary = [`${run.items.length} 步`, run.tools ? `${run.tools} 个工具` : "", run.files ? `改了 ${run.files} 个文件` : ""].filter(Boolean).join(" · ");
    return (
      <li className="flex flex-col gap-1.5">
        <button type="button" data-jump={`item:${run.key}`} className="ws-jump truncate text-left text-xs font-medium text-muted-foreground" title={`${run.prompt}（点击在对话中定位）`}>
          {run.prompt}
        </button>
        <AgentActivity
          items={items}
          contentType="mixed"
          status={run.working ? "working" : "complete"}
          duration={seconds}
          defaultOpen={last}
          activeLabel="正在工作"
          summary={summary}
        />
      </li>
    );
  },
  (a, b) => a.last === b.last && a.seconds === b.seconds && a.run.working === b.run.working && sameList(a.run.deps, b.run.deps),
);

function withJump(e: Run["items"][number]): AgentActivityItem {
  const { jump, ...item } = e;
  const wrap = (node: ReactNode) => (
    <button type="button" data-jump={jump} className="ws-jump" title="在对话中定位">
      {node}
    </button>
  );
  if (item.type === "tool") return { ...item, target: wrap(item.target) };
  if (item.type === "trace") return { ...item, label: wrap(item.label) };
  return item;
}

const sameList = (a: unknown[], b: unknown[]) => a.length === b.length && a.every((x, i) => x === b[i]);

function Empty({ icon, children }: { icon: ReactNode; children: string }) {
  return (
    <div className="flex flex-col items-center gap-3 px-6 py-12 text-center">
      <span className="grid size-9 place-items-center rounded-xl bg-muted text-muted-foreground">{icon}</span>
      <p className="max-w-[240px] text-sm leading-relaxed text-muted-foreground">{children}</p>
    </div>
  );
}

// ---------- 改动 ----------

type FileChanges = { key: string; path: string; lines: FileDiffLine[]; edits: number; added: number; removed: number; streaming: boolean; last: number };

/**
 * 改动页：上面一行总览（几个文件、合计增删，每个文件一个按钮），下面一个文件一张 diff。
 * 点总览里的文件：展开它的 diff 并滚过去。展开状态由这里管，默认只展开最近改的那个。
 */
function ChangesPage({ changes }: { changes: FileChanges[] }) {
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const root = useRef<HTMLDivElement>(null);
  if (changes.length === 0) {
    return <Empty icon={<FileDiffIcon className="size-4" aria-hidden />}>本会话还没有修改文件。write 和 edit 的改动会出现在这里。</Empty>;
  }
  const lastKey = changes[changes.length - 1].key;
  const isOpen = (k: string) => open[k] ?? k === lastKey;
  const added = changes.reduce((n, f) => n + f.added, 0);
  const removed = changes.reduce((n, f) => n + f.removed, 0);
  const reveal = (k: string) => {
    setOpen((o) => ({ ...o, [k]: true }));
    requestAnimationFrame(() => root.current?.querySelector(`[data-file="${CSS.escape(k)}"]`)?.scrollIntoView({ block: "start", behavior: "smooth" }));
  };
  return (
    <div ref={root} className="flex flex-col gap-3">
      <div className="flex flex-col gap-2 rounded-lg border border-border px-2.5 py-2">
        <p className="flex items-baseline gap-2 text-xs text-muted-foreground">
          <span>
            {changes.length} 个文件
          </span>
          <span className="font-mono tabular-nums">
            <span className="text-success">+{added}</span> <span className="text-destructive">−{removed}</span>
          </span>
          <span className="ml-auto flex gap-2">
            <button type="button" className="ws-jump" onClick={() => setOpen(Object.fromEntries(changes.map((f) => [f.key, true])))}>
              全部展开
            </button>
            <button type="button" className="ws-jump" onClick={() => setOpen(Object.fromEntries(changes.map((f) => [f.key, false])))}>
              全部收起
            </button>
          </span>
        </p>
        <ul className="flex flex-wrap gap-1.5">
          {changes.map((f) => (
            <li key={f.key}>
              <button type="button" onClick={() => reveal(f.key)} title={f.path} className="ws-file-chip">
                <span className="truncate">{splitPath(f.path).name}</span>
                <span className="font-mono tabular-nums text-success">+{f.added}</span>
                {f.removed > 0 && <span className="font-mono tabular-nums text-destructive">−{f.removed}</span>}
              </button>
            </li>
          ))}
        </ul>
      </div>
      {changes.map((f) => (
        <div key={f.key} data-file={f.key} className="scroll-mt-1">
          <FileDiff
            file={<FileLabel path={f.path} note={f.edits > 1 ? `${f.edits} 次` : undefined} />}
            lines={f.lines}
            status={f.streaming ? "streaming" : "complete"}
            language="text"
            open={isOpen(f.key)}
            onOpenChange={(v) => setOpen((o) => ({ ...o, [f.key]: v }))}
            maxHeight={360}
          />
        </div>
      ))}
    </div>
  );
}

/**
 * 改动页的数据：按文件合并本会话的 write / edit（goPi 自己的）。以前一次改动一项，同一个文件改四次就是四个
 * 一模一样的标题（2026-11-15 用户反馈）。现在一个文件一项，各次改动的 diff 按顺序接在一起，中间插一行
 * "第 N 次 · edit" 作分隔；+N −M 是这些改动的合计。文件按最后一次改动的先后排，最近改的在最下面、默认展开。
 *
 * 复用：fileChange 按工具对象缓存；这里再记住上一次的输入（每个工具的 FileChange 对象），全都没换就直接
 * 返回上次合并好的结果。流式输出文字或别的工具时，改动页不用重新拼几千行 diff。
 */
function useChangesByFile(tools: SessionView["tools"]): FileChanges[] {
  const memo = useRef<{ inputs: [ToolView, FileChange][]; out: FileChanges[] }>({ inputs: [], out: [] });
  const inputs: [ToolView, FileChange][] = [];
  for (const t of Object.values(tools)) {
    const c = t.status !== "error" ? fileChange(t) : undefined;
    if (c) inputs.push([t, c]);
  }
  const prev = memo.current;
  if (inputs.length === prev.inputs.length && inputs.every(([t, c], i) => c === prev.inputs[i][1] && t.name === prev.inputs[i][0].name)) return prev.out;

  const files = new Map<string, FileChanges>();
  let order = 0;
  for (const [t, c] of inputs) {
    const key = c.path.split("\\").join("/").toLowerCase();
    let f = files.get(key);
    if (!f) files.set(key, (f = { key, path: c.path, lines: [], edits: 0, added: 0, removed: 0, streaming: false, last: 0 }));
    f.edits++;
    if (f.edits > 1) f.lines.push({ id: `${t.id}-sep`, type: "context", content: `── 第 ${f.edits} 次 · ${t.name} ──` });
    for (const l of c.lines) f.lines.push({ ...l, id: `${t.id}-${l.id}` });
    f.added += c.added;
    f.removed += c.removed;
    f.streaming ||= c.streaming;
    f.last = order++;
  }
  const out = [...files.values()].sort((a, b) => a.last - b.last);
  memo.current = { inputs, out };
  return out;
}
