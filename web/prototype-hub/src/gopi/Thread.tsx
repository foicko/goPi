// 中栏的对话：用户消息、assistant 的思考 / 回答 / 工具调用、提示行。
//
// 用到的 UI Hub 组件（源码在 src/components/beui，未改动）：
//   beui:reasoning-text  正在思考时的微光文字；思考结束后收起成"思考过程"，不打断阅读（hub 的 gotcha）
//   beui:tool-approval   需要审批的工具调用就地变成审批卡：允许一次（主操作）/ 本会话总是允许 / 拒绝
//   beui:tool-result     read 和 bash 的结果：运行中展开，成功后收起，失败保持展开
//   beui:file-diff       write / edit 的改动：增删行双重标记，标题显示 +N −M

import { useState } from "react";
import Markdown from "react-markdown";
import { ChevronRight, GitBranch, RotateCcw } from "lucide-react";
import { ReasoningText } from "../components/beui/components/agents/loading-states/reasoning-text";
import { ToolApproval, ToolApprovalCode, type ToolApprovalParameter } from "../components/beui/components/agents/tool-approval";
import { ToolResult, ToolResultOutput } from "../components/beui/components/agents/tool-result";
import { FileDiff } from "../components/beui/components/agents/file-diff";
import { resultText, type AssistantItem, type Block, type Item, type SessionView, type ToolView } from "../../../src/state/reducer";
import type { Decision } from "../../../src/state/events";
import { RISK, approvalStatus, fileChange, isShell, toolStatus, toolTarget } from "./adapters";
import { cn } from "../components/beui/lib/utils";

export function ThreadItems({
  view,
  onDecide,
  onBranch,
  onRestore,
}: {
  view: SessionView;
  onDecide: (tool: ToolView, d: Decision) => void;
  onBranch: (timestamp: number) => void;
  onRestore: (text: string) => void;
}) {
  return (
    <div className="mx-auto flex w-full max-w-[760px] flex-col gap-6">
      {view.items.map((item, i) => (
        <ItemView key={item.key} item={item} view={view} last={i === view.items.length - 1} onDecide={onDecide} onBranch={onBranch} onRestore={onRestore} />
      ))}
      {view.retry && <RetryRow view={view} />}
      {view.lastSettled?.errorMessage && !view.running && (
        <p role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive">
          <strong className="mr-2">运行错误</strong>
          {view.lastSettled.errorMessage}
        </p>
      )}
    </div>
  );
}

function ItemView({
  item,
  view,
  last,
  onDecide,
  onBranch,
  onRestore,
}: {
  item: Item;
  view: SessionView;
  last: boolean;
  onDecide: (tool: ToolView, d: Decision) => void;
  onBranch: (timestamp: number) => void;
  onRestore: (text: string) => void;
}) {
  if (item.kind === "user") {
    return (
      <div className="group flex flex-col items-end gap-1">
        <div className="max-w-[85%] whitespace-pre-wrap rounded-2xl rounded-br-md bg-muted px-4 py-2.5 text-[15px] leading-relaxed text-foreground">{item.text}</div>
        {!view.running && (
          <button
            type="button"
            onClick={() => onBranch(item.timestamp)}
            title="从这条消息重新开始：它和之后的内容不再发给模型（仍保存在会话文件里），文字放回输入框"
            className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs text-muted-foreground opacity-0 outline-none transition-opacity hover:bg-muted hover:text-foreground focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover:opacity-100"
          >
            <GitBranch className="size-3" aria-hidden />
            重新编辑
          </button>
        )}
      </div>
    );
  }
  if (item.kind === "notice") return <Notice item={item} onRestore={onRestore} />;
  if (item.kind === "duration") return null; // 第二版原型不显示任务用时
  return <AssistantTurn item={item} view={view} live={last && view.running} onDecide={onDecide} />;
}

function AssistantTurn({ item, view, live, onDecide }: { item: AssistantItem; view: SessionView; live: boolean; onDecide: (tool: ToolView, d: Decision) => void }) {
  return (
    <article className="flex flex-col gap-3" aria-label="goPi 的回复">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <span className="inline-flex size-5 items-center justify-center rounded-md bg-primary text-[11px] font-semibold text-primary-foreground" aria-hidden>
          π
        </span>
        <span className="font-medium text-foreground">goPi</span>
        <span className="font-mono">{item.model}</span>
      </div>
      {item.blocks.map((b, i) => (
        <BlockView key={i} block={b} view={view} live={live} onDecide={onDecide} />
      ))}
      {item.stopReason === "aborted" && <p className="text-sm text-muted-foreground">已中断。</p>}
      {item.stopReason === "error" && item.errorMessage && (
        <p role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive">
          {item.errorMessage}
        </p>
      )}
      {item.usage && item.stopReason !== "error" && (
        <p className="font-mono text-[11px] text-muted-foreground">
          输入 {item.usage.input} · 缓存读 {item.usage.cacheRead} · 输出 {item.usage.output}
        </p>
      )}
    </article>
  );
}

function BlockView({ block, view, live, onDecide }: { block: Block; view: SessionView; live: boolean; onDecide: (tool: ToolView, d: Decision) => void }) {
  if (block.kind === "thinking") return <Thinking text={block.text} streaming={live && !block.done} />;
  if (block.kind === "text") {
    return (
      <div className="gopi-markdown text-[15px] leading-relaxed text-foreground">
        <Markdown>{block.text}</Markdown>
      </div>
    );
  }
  const tool = view.tools[block.toolCallId];
  return tool ? <ToolView_ tool={tool} onDecide={onDecide} /> : null;
}

/** 思考：流式输出时用 beui:reasoning-text 显示最近的一句；结束后收起成一行，点开看全文。 */
function Thinking({ text, streaming }: { text: string; streaming: boolean }) {
  const [open, setOpen] = useState(false);
  if (streaming) {
    const tail = text.trim().split(/(?<=[。.!?！？\n])/).filter((s) => s.trim()).at(-1)?.trim();
    return (
      <div data-hub-component="beui:reasoning-text">
        <ReasoningText phrases={tail ? ["思考中…", tail.slice(0, 80)] : ["思考中…"]} className="text-sm" />
      </div>
    );
  }
  return (
    <div className="text-sm">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="inline-flex items-center gap-1 rounded-md px-1 py-0.5 text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
      >
        <ChevronRight className={cn("size-3.5 transition-transform", open && "rotate-90")} aria-hidden />
        思考过程 <span className="font-mono text-xs">（{text.length} 字）</span>
      </button>
      {open && <p className="mt-1 whitespace-pre-wrap border-l-2 border-border pl-3 text-muted-foreground">{text}</p>}
    </div>
  );
}

/** 审批卡里展示的参数：命令、路径、写入内容的开头。宁可显示原始 JSON 也不能漏信息。 */
function approvalParameters(t: ToolView): ToolApprovalParameter[] {
  const a = (t.args ?? {}) as Record<string, unknown>;
  const params: ToolApprovalParameter[] = [];
  if (isShell(t.name) && typeof a.command === "string") {
    params.push({ id: "command", label: "命令", value: <ToolApprovalCode code={a.command} language="bash" /> });
    if (typeof a.timeout === "number") params.push({ id: "timeout", label: "超时", value: `${a.timeout} 秒` });
    return params;
  }
  if (typeof a.path === "string") params.push({ id: "path", label: "文件", value: <span className="font-mono">{a.path}</span> });
  if (t.name === "write" && typeof a.content === "string") {
    const lines = a.content.split("\n");
    const head = lines.slice(0, 12).join("\n") + (lines.length > 12 ? `\n… 共 ${lines.length} 行` : "");
    params.push({ id: "content", label: "内容", value: <ToolApprovalCode code={head} language="text" /> });
  } else if (t.name === "edit") {
    params.push({ id: "edits", label: "替换", value: <ToolApprovalCode code={t.argsText} language="json" /> });
  } else if (params.length === 0) {
    params.push({ id: "args", label: "参数", value: <ToolApprovalCode code={t.argsText || "{}"} language="json" /> });
  }
  return params;
}

function ToolView_({ tool, onDecide }: { tool: ToolView; onDecide: (tool: ToolView, d: Decision) => void }) {
  if (tool.approval === "pending") {
    return (
      <div data-hub-component="beui:tool-approval">
        <ToolApproval
          tool={tool.name}
          title={`允许运行 ${tool.name}？`}
          description={RISK[tool.name] ?? "这个工具会产生副作用。"}
          status={approvalStatus(tool)}
          defaultOpen
          parameters={approvalParameters(tool)}
          onApprove={() => onDecide(tool, "once")}
          onAlwaysAllow={() => onDecide(tool, "always")}
          onDeny={() => onDecide(tool, "deny")}
        />
      </div>
    );
  }
  // 还没开始执行（参数还在生成，或者排在别的工具的审批后面）：ToolResult 只有 running 这一种"未完成"状态，
  // 用它会让排队的工具看起来在运行（hub 的 fake-loading 反例），所以这里画一行安静的占位。
  if ((tool.status === "pending" || tool.status === "waiting") && tool.approval !== "deny" && tool.approval !== "aborted") {
    return (
      <div className="flex items-center gap-2 rounded-xl border border-dashed border-border px-3 py-2 text-sm text-muted-foreground">
        <span className="truncate font-mono text-foreground">{toolTarget(tool)}</span>
        <span className="font-mono text-xs">{tool.name}</span>
        <span className="ml-auto flex-none text-xs">{tool.args === undefined ? "生成参数中…" : "排队中"}</span>
      </div>
    );
  }
  const change = tool.status !== "error" ? fileChange(tool) : undefined;
  if (change) {
    return (
      <div data-hub-component="beui:file-diff">
        <FileDiff
          file={<span className="font-mono">{change.path}</span>}
          lines={change.lines}
          status={change.streaming ? "streaming" : "complete"}
          language="text"
          defaultOpen
          maxHeight={360}
          copyText={change.lines.map((l) => l.content).join("\n")}
        />
      </div>
    );
  }
  const status = toolStatus(tool);
  const output = resultText(tool.result ?? tool.partial);
  const meta = [
    tool.approval === "always" ? "总是允许" : tool.approval === "once" ? "已允许" : undefined,
    tool.durationMs !== undefined ? `${(tool.durationMs / 1000).toFixed(1)}s` : undefined,
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <div data-hub-component="beui:tool-result">
    <ToolResult
      tool={tool.name}
      title={<span className="font-mono">{toolTarget(tool)}</span>}
      status={status}
      kind={isShell(tool.name) ? "terminal" : "custom"}
      meta={meta || undefined}
      defaultOpen={status !== "success"}
      collapseOnComplete
      maxHeight={320}
      copyText={output || undefined}
    >
      {status === "cancelled" ? (
        <p className="px-3 py-2 text-sm text-muted-foreground">{tool.approval === "deny" ? "已拒绝，没有执行。" : "已中断。"}</p>
      ) : (
        <ToolResultOutput language={isShell(tool.name) ? "bash" : "text"}>{output || (status === "running" ? "…" : "(no output)")}</ToolResultOutput>
      )}
    </ToolResult>
    </div>
  );
}

function Notice({ item, onRestore }: { item: Extract<Item, { kind: "notice" }>; onRestore: (text: string) => void }) {
  const [open, setOpen] = useState(false);
  const tone = item.tone === "error" ? "text-destructive" : item.tone === "warn" ? "text-warning" : "text-muted-foreground";
  return (
    <div className="flex flex-col gap-1 border-y border-dashed border-border py-2 text-sm">
      <div className={cn("flex items-center gap-2", tone)}>
        <span>{item.text}</span>
        {item.detail && (
          <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)} className="text-xs underline-offset-2 hover:underline">
            {open ? "收起" : "查看"}
          </button>
        )}
        {item.restore && (
          <button type="button" onClick={() => onRestore(item.restore!)} className="inline-flex items-center gap-1 text-xs underline-offset-2 hover:underline">
            <RotateCcw className="size-3" aria-hidden />
            放回输入框
          </button>
        )}
      </div>
      {open && item.detail && <p className="whitespace-pre-wrap text-muted-foreground">{item.detail}</p>}
    </div>
  );
}

function RetryRow({ view }: { view: SessionView }) {
  const r = view.retry!;
  return (
    <p className="rounded-xl border border-warning/30 bg-warning/5 px-3 py-2 text-sm text-warning">
      第 {r.attempt}/{r.maxAttempts} 次自动重试即将开始：{r.errorMessage}
    </p>
  );
}
