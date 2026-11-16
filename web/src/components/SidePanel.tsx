// 右栏：答案旁边的"工作与证据"（UI Hub 配方 agent-workspace 的 activity / artifact 槽位），加上 goPi 的 Inspector。
//
//   活动       beui:agent-activity  每次运行一段，只追加的执行轨迹：思考、回答、读 / 改 / 运行了什么
//   改动       beui:file-diff       本会话改过的文件，一个文件一项（多次 write / edit 合在一起），按最后一次改动排序
//   Inspector （goPi 自己的）        事件、请求、原始响应、用量（学习用，见 Inspector.tsx）
//
// 三页用 beui:tabs 切换；当前页由 App 控制（Alt+I 直接跳到 Inspector）。右栏和对话并排，不用弹窗。

import { useMemo, type ReactNode } from "react";
import { Activity, FileDiff as FileDiffIcon, Microscope, X } from "lucide-react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./beui/components/motion/tabs";
import { AgentActivity } from "./beui/components/agents/agent-activity";
import { FileDiff } from "./beui/components/agents/file-diff";
import type { SessionView } from "../state/reducer";
import type { Envelope } from "../state/events";
import { fileChange, runsOf } from "./adapters";
import { FileLabel } from "./FileLabel";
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
}) {
  const runs = useMemo(() => runsOf(view, now), [view, now]);
  const changes = useMemo(() => changesByFile(view.tools), [view.tools]);
  return (
    <Tabs value={tab} onValueChange={(v) => onTab(v as PanelTab)} variant="pill" className="flex h-full min-h-0 flex-col">
      <div className="flex min-h-[52px] flex-none items-center justify-between gap-2 border-b border-border px-3 py-2">
        <TabsList aria-label="工作区面板">
          <TabsTrigger value="activity" icon={<Activity className="size-3.5" aria-hidden />}>
            活动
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
      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        <TabsContent value="activity">
          {runs.length === 0 ? (
            <Empty icon={<Activity className="size-4" aria-hidden />}>发一条消息后，这里按时间记录 agent 做的每一步。</Empty>
          ) : (
            <ol className="flex flex-col gap-4" data-hub-component="beui:agent-activity">
              {runs.map((run, i) => (
                <li key={run.key} className="flex flex-col gap-1.5">
                  <p className="truncate text-xs font-medium text-muted-foreground" title={run.prompt}>
                    {run.prompt}
                  </p>
                  <AgentActivity
                    items={run.items}
                    contentType="mixed"
                    status={run.working ? "working" : "complete"}
                    duration={run.seconds}
                    defaultOpen={i === runs.length - 1}
                    activeLabel="正在工作"
                    summary={`${run.items.length} 步`}
                  />
                </li>
              ))}
            </ol>
          )}
        </TabsContent>
        <TabsContent value="changes">
          {changes.length === 0 ? (
            <Empty icon={<FileDiffIcon className="size-4" aria-hidden />}>本会话还没有修改文件。write 和 edit 的改动会出现在这里。</Empty>
          ) : (
            <div className="flex flex-col gap-3">
              {changes.map((f, i) => (
                <FileDiff
                  key={f.path}
                  file={<FileLabel path={f.path} note={f.edits > 1 ? `${f.edits} 次` : undefined} />}
                  lines={f.lines}
                  status={f.streaming ? "streaming" : "complete"}
                  language="text"
                  defaultOpen={i === changes.length - 1}
                  maxHeight={360}
                />
              ))}
            </div>
          )}
        </TabsContent>
        <TabsContent value="inspector">
          <Inspector log={log} version={logVersion} tab={inspectorTab} onTab={onInspectorTab} stats={stats} statsKey={statsKey} />
        </TabsContent>
      </div>
    </Tabs>
  );
}

function Empty({ icon, children }: { icon: ReactNode; children: string }) {
  return (
    <div className="flex flex-col items-center gap-3 px-6 py-12 text-center">
      <span className="grid size-9 place-items-center rounded-xl bg-muted text-muted-foreground">{icon}</span>
      <p className="max-w-[240px] text-sm leading-relaxed text-muted-foreground">{children}</p>
    </div>
  );
}

/**
 * 改动页的数据：按文件合并本会话的 write / edit（goPi 自己的）。以前一次改动一项，同一个文件改四次就是四个
 * 一模一样的标题（2026-11-15 用户反馈）。现在一个文件一项，各次改动的 diff 按顺序接在一起，中间插一行
 * "第 N 次 · edit" 作分隔；+N −M 是这些改动的合计。文件按最后一次改动的先后排，最近改的在最下面、默认展开。
 */
function changesByFile(tools: SessionView["tools"]) {
  type FileChanges = { path: string; lines: FileDiffLine[]; edits: number; streaming: boolean; last: number };
  const files = new Map<string, FileChanges>();
  let order = 0;
  for (const t of Object.values(tools)) {
    const c = t.status !== "error" ? fileChange(t) : undefined;
    if (!c) continue;
    const key = c.path.split("\\").join("/").toLowerCase();
    let f = files.get(key);
    if (!f) files.set(key, (f = { path: c.path, lines: [], edits: 0, streaming: false, last: 0 }));
    f.edits++;
    if (f.edits > 1) f.lines.push({ id: `${t.id}-sep`, type: "context", content: `── 第 ${f.edits} 次 · ${t.name} ──` });
    f.lines.push(...c.lines.map((l) => ({ ...l, id: `${t.id}-${l.id}` })));
    f.streaming ||= c.streaming;
    f.last = order++;
  }
  return [...files.values()].sort((a, b) => a.last - b.last);
}
