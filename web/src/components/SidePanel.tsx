// 右栏：答案旁边的"工作与证据"（UI Hub 配方 agent-workspace 的 activity / artifact 槽位），加上 goPi 的 Inspector。
//
//   活动       beui:agent-activity  每次运行一段，只追加的执行轨迹：思考、回答、读 / 改 / 运行了什么
//   改动       beui:file-diff       本会话所有 write / edit 的改动，按发生顺序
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
  const changes = useMemo(
    () =>
      Object.values(view.tools)
        .map((t) => ({ t, c: t.status !== "error" ? fileChange(t) : undefined }))
        .filter((x): x is { t: typeof x.t; c: NonNullable<typeof x.c> } => !!x.c),
    [view.tools],
  );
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
              {changes.map(({ t, c }, i) => (
                <FileDiff
                  key={t.id}
                  file={<span className="font-mono">{c.path}</span>}
                  lines={c.lines}
                  status={c.streaming ? "streaming" : "complete"}
                  language="text"
                  defaultOpen={i === changes.length - 1}
                  maxHeight={280}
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
