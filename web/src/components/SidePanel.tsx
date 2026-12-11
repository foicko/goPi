// 右栏：当前工作目录的文件浏览器，以及每次运行的执行活动。
//
//   文件  当前工作目录的可展开文件树（点击文件夹按需加载，点击文件可快捷引用 @路径 到输入框）
//   活动  beui:agent-activity 每次运行一段，只追加的执行轨迹；点一步，对话滚到那里
//
// 两页用 beui:tabs 切换，右栏和对话并排。

import { memo, useCallback, useEffect, useMemo, useState, type MouseEvent, type ReactNode } from "react";
import { Activity, ChevronDown, ChevronRight, FileText, Folder, FolderOpen, RefreshCw, X } from "lucide-react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./beui/components/motion/tabs";
import { AgentActivity, type AgentActivityItem } from "./beui/components/agents/agent-activity";
import type { SessionView } from "../state/reducer";
import { runsOf, type Run } from "./adapters";
import { api, type WorkspaceFileEntry } from "../api";
import { cn } from "./beui/lib/utils";

export type PanelTab = "files" | "activity";

export function SidePanel({
  view,
  cwd,
  now,
  tab,
  onTab,
  onClose,
  onJump,
  onPickFile,
}: {
  view: SessionView;
  cwd?: string;
  now: number;
  tab: PanelTab;
  onTab: (t: PanelTab) => void;
  /** 关闭右栏。窄屏上右栏盖在对话上面，没有这个按钮就只能按 Alt+B。 */
  onClose: () => void;
  /** 活动页点了一步：对话滚到它（"item:<key>" 或 "tool:<id>"，对应 Thread 里的 data-anchor）。 */
  onJump: (anchor: string) => void;
  /** 点击文件树里的文件：把相对路径插入输入框（@path）。 */
  onPickFile?: (path: string) => void;
}) {
  // 只依赖 view：运行中每秒一次的 now 只影响最后一段的秒数（在下面单独算）。
  const runs = useMemo(() => runsOf(view), [view]);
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
          <TabsTrigger value="files" icon={<Folder className="size-3.5" aria-hidden />}>
            文件
          </TabsTrigger>
          <TabsTrigger value="activity" icon={<Activity className="size-3.5" aria-hidden />}>
            活动
            {view.running && <span className="ws-live-dot" aria-label="正在运行" />}
          </TabsTrigger>
        </TabsList>
        <button type="button" onClick={onClose} aria-label="关闭右栏（Alt+B）" title="关闭右栏（Alt+B）" className="ws-icon-btn flex-none">
          <X className="size-4" aria-hidden />
        </button>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-3" data-panel-scroll>
        <TabsContent value="files">
          {tab === "files" && <WorkspaceFiles cwd={cwd} onPickFile={onPickFile} />}
        </TabsContent>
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
      </div>
    </Tabs>
  );
}

// ---------- 当前目录文件树 ----------

function WorkspaceFiles({ cwd, onPickFile }: { cwd?: string; onPickFile?: (path: string) => void }) {
  const [childrenByDir, setChildrenByDir] = useState<Record<string, WorkspaceFileEntry[]>>({});
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [loadingDirs, setLoadingDirs] = useState<Record<string, boolean>>({});
  const [error, setError] = useState<string>();

  const loadDir = useCallback(async (dirPath: string) => {
    setLoadingDirs((prev) => ({ ...prev, [dirPath]: true }));
    try {
      const res = await api.files(dirPath);
      setChildrenByDir((prev) => ({ ...prev, [dirPath]: res.entries }));
      if (dirPath === "") setError(undefined);
    } catch (e) {
      if (dirPath === "") setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoadingDirs((prev) => ({ ...prev, [dirPath]: false }));
    }
  }, []);

  useEffect(() => {
    void loadDir("");
  }, [loadDir, cwd]);

  const refreshAll = useCallback(async () => {
    const openDirs = ["", ...Object.keys(expanded).filter((k) => expanded[k])];
    await Promise.all(openDirs.map((d) => loadDir(d)));
  }, [expanded, loadDir]);

  const toggleDir = useCallback(
    (dirPath: string) => {
      setExpanded((prev) => {
        const next = !prev[dirPath];
        if (next && !childrenByDir[dirPath]) {
          void loadDir(dirPath);
        }
        return { ...prev, [dirPath]: next };
      });
    },
    [childrenByDir, loadDir],
  );

  const rootEntries = childrenByDir[""];
  const rootLoading = !!loadingDirs[""];
  const rootName = cwd ? cwd.replace(/[/\\]+$/, "").split(/[/\\]/).pop() || cwd : "当前目录";

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2 px-1">
        <span className="truncate font-mono text-xs text-muted-foreground" title={cwd}>
          {rootName}
        </span>
        <button
          type="button"
          onClick={() => void refreshAll()}
          disabled={rootLoading}
          aria-label="刷新文件列表"
          title="刷新当前目录文件"
          className="ws-icon-btn size-7 flex-none p-0"
        >
          <RefreshCw className={cn("size-3.5", rootLoading && "animate-spin")} aria-hidden />
        </button>
      </div>

      {error ? (
        <p className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">{error}</p>
      ) : !rootEntries ? (
        <p className="px-2 py-4 text-xs text-muted-foreground">正在读取目录…</p>
      ) : rootEntries.length === 0 ? (
        <Empty icon={<Folder className="size-4" aria-hidden />}>当前目录为空。</Empty>
      ) : (
        <ul className="flex flex-col gap-0.5" role="tree" aria-label="当前目录文件">
          {rootEntries.map((entry) => (
            <FileTreeNode
              key={entry.path}
              entry={entry}
              depth={0}
              expanded={expanded}
              childrenByDir={childrenByDir}
              loadingDirs={loadingDirs}
              onToggle={toggleDir}
              onPickFile={onPickFile}
            />
          ))}
        </ul>
      )}
    </div>
  );
}

function FileTreeNode({
  entry,
  depth,
  expanded,
  childrenByDir,
  loadingDirs,
  onToggle,
  onPickFile,
}: {
  entry: WorkspaceFileEntry;
  depth: number;
  expanded: Record<string, boolean>;
  childrenByDir: Record<string, WorkspaceFileEntry[]>;
  loadingDirs: Record<string, boolean>;
  onToggle: (path: string) => void;
  onPickFile?: (path: string) => void;
}) {
  const isOpen = !!expanded[entry.path];
  const children = childrenByDir[entry.path];
  const isLoading = !!loadingDirs[entry.path];

  if (entry.isDir) {
    return (
      <li role="treeitem" aria-expanded={isOpen}>
        <button
          type="button"
          onClick={() => onToggle(entry.path)}
          style={{ paddingLeft: `${depth * 14 + 6}px` }}
          className="flex w-full items-center gap-1.5 rounded-lg py-1.5 pr-2 text-left text-xs text-foreground/90 outline-none transition-colors hover:bg-muted/70 focus-visible:ring-2 focus-visible:ring-ring"
          title={entry.path}
        >
          {isOpen ? (
            <ChevronDown className="size-3.5 flex-none text-muted-foreground" aria-hidden />
          ) : (
            <ChevronRight className="size-3.5 flex-none text-muted-foreground" aria-hidden />
          )}
          {isOpen ? (
            <FolderOpen className="size-3.5 flex-none text-primary/80" aria-hidden />
          ) : (
            <Folder className="size-3.5 flex-none text-muted-foreground" aria-hidden />
          )}
          <span className="min-w-0 flex-1 truncate font-medium">{entry.name}</span>
        </button>
        {isOpen && (
          <ul role="group" className="flex flex-col gap-0.5">
            {isLoading && !children ? (
              <li style={{ paddingLeft: `${(depth + 1) * 14 + 24}px` }} className="py-1 text-xs text-muted-foreground">
                加载中…
              </li>
            ) : children && children.length > 0 ? (
              children.map((child) => (
                <FileTreeNode
                  key={child.path}
                  entry={child}
                  depth={depth + 1}
                  expanded={expanded}
                  childrenByDir={childrenByDir}
                  loadingDirs={loadingDirs}
                  onToggle={onToggle}
                  onPickFile={onPickFile}
                />
              ))
            ) : (
              <li style={{ paddingLeft: `${(depth + 1) * 14 + 24}px` }} className="py-1 text-xs text-muted-foreground/70">
                （空目录）
              </li>
            )}
          </ul>
        )}
      </li>
    );
  }

  return (
    <li role="treeitem">
      <button
        type="button"
        onClick={() => onPickFile?.(entry.path)}
        style={{ paddingLeft: `${depth * 14 + 24}px` }}
        className="group flex w-full items-center gap-1.5 rounded-lg py-1.5 pr-2 text-left text-xs text-foreground/85 outline-none transition-colors hover:bg-muted/70 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        title={`点击引用到输入框：@${entry.path}`}
      >
        <FileText className="size-3.5 flex-none text-muted-foreground/80 group-hover:text-foreground/80" aria-hidden />
        <span className="min-w-0 flex-1 truncate font-mono">{entry.name}</span>
        {entry.size !== undefined && entry.size > 0 && (
          <span className="flex-none font-mono text-[11px] tabular-nums text-muted-foreground/70">{formatBytes(entry.size)}</span>
        )}
      </button>
    </li>
  );
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)}KB`;
  return `${(n / (1024 * 1024)).toFixed(1)}MB`;
}

// ---------- 活动 ----------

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
