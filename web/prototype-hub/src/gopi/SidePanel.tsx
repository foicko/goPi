// 右栏：答案旁边的"工作与证据"（UI Hub 配方 agent-workspace 的 main 区：activity / artifact）。
//
//   活动  beui:agent-activity  每次运行一段，只追加的执行轨迹：思考、回答、读 / 改 / 运行了什么
//   改动  beui:file-diff       本会话所有 write / edit 的改动，按发生顺序
//   事件  （goPi 自己的）       线上事件流，对应正式前端 Inspector 的"事件"页，学习用
//
// 三页用 beui:tabs 切换。右栏和对话并排，不用弹窗：hub 的 modal-in-tab 反例。

import { useMemo, useState } from "react";
import { Activity, FileDiff as FileDiffIcon, ListTree } from "lucide-react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/beui/components/motion/tabs";
import { AgentActivity } from "../components/beui/components/agents/agent-activity";
import { FileDiff } from "../components/beui/components/agents/file-diff";
import type { SessionView } from "../../../src/state/reducer";
import type { Envelope } from "../../../src/state/events";
import { fileChange, runsOf } from "./adapters";
import { cn } from "../components/beui/lib/utils";

export function SidePanel({ view, log, logVersion, now }: { view: SessionView; log: Envelope[]; logVersion: number; now: number }) {
  const [tab, setTab] = useState("activity");
  const runs = useMemo(() => runsOf(view, now), [view, now]);
  const changes = useMemo(
    () =>
      Object.values(view.tools)
        .map((t) => ({ t, c: t.status !== "error" ? fileChange(t) : undefined }))
        .filter((x): x is { t: typeof x.t; c: NonNullable<typeof x.c> } => !!x.c),
    [view.tools],
  );
  return (
    <Tabs value={tab} onValueChange={setTab} variant="pill" className="flex h-full min-h-0 flex-col">
      <div className="flex-none border-b border-border px-3 py-2">
        <TabsList aria-label="工作区面板">
          <TabsTrigger value="activity" icon={<Activity className="size-3.5" aria-hidden />}>
            活动
          </TabsTrigger>
          <TabsTrigger value="changes" icon={<FileDiffIcon className="size-3.5" aria-hidden />}>
            改动{changes.length ? ` ${changes.length}` : ""}
          </TabsTrigger>
          <TabsTrigger value="events" icon={<ListTree className="size-3.5" aria-hidden />}>
            事件
          </TabsTrigger>
        </TabsList>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        <TabsContent value="activity">
          {runs.length === 0 ? (
            <Empty>发一条消息后，这里按时间记录 agent 做的每一步。</Empty>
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
            <Empty>本会话还没有修改文件。write 和 edit 的改动会出现在这里。</Empty>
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
        <TabsContent value="events">
          <EventLog log={log} version={logVersion} />
        </TabsContent>
      </div>
    </Tabs>
  );
}

function Empty({ children }: { children: string }) {
  return <p className="px-1 py-6 text-center text-sm text-muted-foreground">{children}</p>;
}

/** 事件流：默认隐藏 message_update（流式输出时每秒几百个），点一行展开它的 JSON。 */
function EventLog({ log, version }: { log: Envelope[]; version: number }) {
  const [deltas, setDeltas] = useState(false);
  const [open, setOpen] = useState<number>();
  const rows = useMemo(() => {
    const shown = deltas ? log : log.filter((e) => e.event.type !== "message_update");
    return shown.slice(-300);
    // version 变了就重新算：log 是原地追加的同一个数组
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [log, deltas, version]);
  return (
    <div className="flex flex-col gap-2">
      <label className="flex items-center gap-2 text-xs text-muted-foreground">
        <input type="checkbox" checked={deltas} onChange={(e) => setDeltas(e.target.checked)} />
        显示 message_update
      </label>
      <ol className="flex flex-col font-mono text-xs">
        {rows.map((env) => (
          <li key={env.id} className="border-b border-border/60">
            <button
              type="button"
              aria-expanded={open === env.id}
              onClick={() => setOpen((o) => (o === env.id ? undefined : env.id))}
              className="flex w-full items-baseline gap-2 px-1 py-1 text-left outline-none hover:bg-muted focus-visible:bg-muted"
            >
              <span className="w-10 flex-none text-right text-muted-foreground">{env.id}</span>
              <span className={cn("truncate", typeColor(env.event.type))}>{env.event.type}</span>
            </button>
            {open === env.id && (
              <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all bg-muted/50 px-2 py-1.5 text-[11px] text-muted-foreground">
                {JSON.stringify(env.event, null, 2)}
              </pre>
            )}
          </li>
        ))}
      </ol>
    </div>
  );
}

function typeColor(type: string) {
  if (type.startsWith("tool_approval")) return "text-warning";
  if (type.startsWith("tool_")) return "text-primary";
  if (type.startsWith("message_")) return "text-foreground";
  if (type.includes("retry") || type.includes("compaction")) return "text-warning";
  return "text-muted-foreground";
}
