// 中栏的对话：用户消息、assistant 的思考 / 回答 / 工具调用、提示行。
//
// 用到的 UI Hub 组件（源码在 components/beui，未改动）：
//   beui:reasoning-text  正在思考时的微光文字；思考结束后收起成"思考过程"，不打断阅读
//   beui:tool-approval   需要审批的工具调用就地变成审批卡：允许一次（主操作）/ 本会话总是允许 / 拒绝
//   beui:tool-result     read 和 bash 的结果：运行中展开，成功后收起，失败保持展开
//   beui:file-diff       write / edit 的改动：增删行双重标记，标题显示 +N −M
//
// 每个任务（一次运行）结束后，最后面有一行"用时 2分钟 3秒 ›"，点它打开右栏的"活动"页看这次做了哪些步骤。
//
// 跟随底部（往上翻就停止跟随、显示"跳到最新"）由 App 里包着它的 beui:message-scroller 负责。

import { FileLabel } from "./FileLabel";
import { memo, useState } from "react";
import Markdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { Check, ChevronRight, Copy, GitBranch, RotateCcw, Split } from "lucide-react";
import { ReasoningText } from "./beui/components/agents/loading-states/reasoning-text";
import { ToolApproval, ToolApprovalCode, type ToolApprovalParameter } from "./beui/components/agents/tool-approval";
import { ToolResult, ToolResultOutput } from "./beui/components/agents/tool-result";
import { FileDiff } from "./beui/components/agents/file-diff";
import { cn } from "./beui/lib/utils";
import { resultText, type AssistantItem, type Block, type DurationItem, type NoticeItem, type SessionView, type ToolView, type UserItem } from "../state/reducer";
import type { Decision, ImageContent } from "../state/events";
import { RISK, approvalStatus, fileChange, isShell, toolStatus, toolTarget } from "./adapters";
import { ToolArgs } from "./ToolArgs";

export function Thread({
  view,
  onDecide,
  onBranch,
  onFork,
  onRestore,
  onAbortRetry,
  onShowActivity,
}: {
  view: SessionView;
  onDecide: (tool: ToolView, d: Decision) => void;
  /** 从这条用户消息重新开始（分支）。 */
  onBranch: (timestamp: number) => void;
  /** 从这条用户消息分出一个新会话（fork），原会话不变。 */
  onFork: (timestamp: number) => void;
  /** 把文字放回输入框（没送出去的排队消息）。 */
  onRestore: (text: string) => void;
  /** 不再等自动重试：这次运行以那条错误结束。 */
  onAbortRetry: () => void;
  /** 打开右栏的"活动"页（点"用时"那一行）。 */
  onShowActivity?: () => void;
}) {
  return (
    <div data-thread className="mx-auto flex w-full max-w-[760px] flex-col gap-6">
      {view.items.map((item, i) =>
        item.kind === "user" ? (
          <UserMessage key={item.key} item={item} canBranch={!view.running} onBranch={() => onBranch(item.timestamp)} onFork={() => onFork(item.timestamp)} />
        ) : item.kind === "notice" ? (
          <Notice key={item.key} item={item} onRestore={onRestore} />
        ) : item.kind === "duration" ? (
          <TaskDuration key={item.key} item={item} onClick={onShowActivity} />
        ) : (
          <Turn key={item.key} item={item} view={view} live={i === view.items.length - 1 && view.running} onDecide={onDecide} />
        ),
      )}
      {view.retry && (
        <p role="status" className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border border-warning/30 bg-warning/5 px-3 py-2 text-sm text-warning">
          <span className="min-w-0 flex-1">
            第 {view.retry.attempt}/{view.retry.maxAttempts} 次自动重试即将开始：{view.retry.errorMessage}
          </span>
          <button type="button" onClick={onAbortRetry} title="不再重试，这次运行就以这个错误结束（中断则会取消整个运行）" className="flex-none text-xs underline underline-offset-2">
            取消重试
          </button>
        </p>
      )}
      {view.lastSettled?.errorMessage && !view.running && (
        <p role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive">
          <strong className="mr-2">运行错误</strong>
          {view.lastSettled.errorMessage}
        </p>
      )}
    </div>
  );
}

function UserMessage({ item, canBranch, onBranch, onFork }: { item: UserItem; canBranch: boolean; onBranch: () => void; onFork: () => void }) {
  const action =
    "inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs text-muted-foreground opacity-0 outline-none transition-opacity hover:bg-muted hover:text-foreground focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover:opacity-100";
  return (
    <div data-anchor={`item:${item.key}`} className="group flex flex-col items-end gap-1">
      {item.images && (
        <div className="flex max-w-[85%] flex-wrap justify-end gap-2">
          {item.images.map((img, i) => (
            <img key={i} src={imageSource(img)} loading="lazy" alt="用户附带的图片" className="max-h-48 max-w-full rounded-xl border border-border object-contain" />
          ))}
        </div>
      )}
      {item.text && <div className="max-w-[85%] whitespace-pre-wrap break-words rounded-2xl rounded-br-md bg-muted px-4 py-2.5 text-[15px] leading-relaxed text-foreground">{item.text}</div>}
      {canBranch && (
        <div className="flex gap-1">
          <button type="button" onClick={onBranch} title="从这条消息重新开始：它和之后的内容不再发给模型（仍保存在会话文件里），文字放回输入框" className={action}>
            <GitBranch className="size-3" aria-hidden />
            重新编辑
          </button>
          <button type="button" onClick={onFork} title="分叉成一个新会话：新会话只有这条消息之前的内容，这条消息的文字放进新会话的输入框；原会话不变" className={action}>
            <Split className="size-3" aria-hidden />
            分叉为新会话
          </button>
        </div>
      )}
    </div>
  );
}

// memo：流式输出时只有最后一个回合在变，前面的回合不用重绘（工具状态变了也要重绘，所以比较用到的工具）。
const Turn = memo(
  function Turn({ item, view, live, onDecide }: { item: AssistantItem; view: SessionView; live: boolean; onDecide: (tool: ToolView, d: Decision) => void }) {
    const text = item.blocks.map((b) => (b.kind === "text" ? b.text : "")).filter(Boolean).join("\n\n");
    return (
      <article data-anchor={`item:${item.key}`} className="flex flex-col gap-3" aria-label="goPi 的回复">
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
        {item.stopReason === "aborted" && <p className="text-sm text-muted-foreground">已中断。{item.errorMessage ?? ""}</p>}
        {item.stopReason === "error" && (
          <p role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive">
            <strong className="mr-2">出错</strong>
            {item.errorMessage ?? ""}
          </p>
        )}
        {item.stopReason === "stop" && <TurnFoot text={text} item={item} />}
      </article>
    );
  },
  (prev, next) =>
    prev.item === next.item &&
    prev.live === next.live &&
    prev.onDecide === next.onDecide &&
    next.item.blocks.every((b) => b.kind !== "tool" || prev.view.tools[b.toolCallId] === next.view.tools[b.toolCallId]),
);

function BlockView({ block, view, live, onDecide }: { block: Block; view: SessionView; live: boolean; onDecide: (tool: ToolView, d: Decision) => void }) {
  if (block.kind === "thinking") return <Thinking text={block.text} streaming={live && !block.done} />;
  if (block.kind === "text") {
    return (
      <div className="gopi-markdown text-[15px] leading-relaxed text-foreground">
        {/* react-markdown 默认不渲染原始 HTML（会被转义），模型输出里的 <script> 之类不会执行 */}
        {/* remark-gfm：GitHub 风格的表格、删除线、任务列表和裸链接（2026-11-16 用户反馈：表格原样显示成一串 | ）。 */}
        <Markdown remarkPlugins={MD_PLUGINS} components={MD_COMPONENTS}>{block.text}</Markdown>
      </div>
    );
  }
  const tool = view.tools[block.toolCallId];
  // data-anchor：右栏活动页点这一步时滚到这里（App 的 jumpTo）。
  return tool ? (
    <div data-anchor={`tool:${tool.id}`}>
      <ToolBlock tool={tool} onDecide={onDecide} />
    </div>
  ) : null;
}

const MD_PLUGINS = [remarkGfm];
/** 表格包一层可横向滚动的容器：列多的表格在窄栏里不撑破对话，只在自己内部左右滚。 */
const MD_COMPONENTS: Components = {
  table: ({ node: _node, ...props }) => (
    <div className="gopi-table">
      <table {...props} />
    </div>
  ),
  a: ({ node: _node, ...props }) => <a {...props} target="_blank" rel="noreferrer noopener" />,
};

/** 思考是次要信息：流式输出时用 beui:reasoning-text 显示最近的一句；结束后收起成一行，点开看全文。 */
function Thinking({ text, streaming }: { text: string; streaming: boolean }) {
  const [open, setOpen] = useState(false);
  if (streaming) {
    const tail = text
      .trim()
      .split(/(?<=[。.!?！？\n])/)
      .filter((s) => s.trim())
      .at(-1)
      ?.trim();
    return (
      <div data-hub-component="beui:reasoning-text">
        <ReasoningText phrases={tail ? ["思考中…", tail.slice(0, 80)] : ["思考中…"]} className="text-sm" />
      </div>
    );
  }
  if (!text) return null; // 空的思考块不显示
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

/** 审批卡里展示的参数：命令用代码块；write / edit / read 用 ToolArgs（路径、带行号的内容、每处修改的增删行）。 */
function approvalParameters(t: ToolView): ToolApprovalParameter[] {
  const a = (t.args ?? {}) as Record<string, unknown>;
  if (isShell(t.name) && typeof a.command === "string") {
    const params: ToolApprovalParameter[] = [{ id: "command", label: "命令", value: <ToolApprovalCode code={a.command} language="bash" /> }];
    if (typeof a.timeout === "number") params.push({ id: "timeout", label: "超时", value: `${a.timeout} 秒` });
    return params;
  }
  return [{ id: "args", label: "参数", value: <ToolArgs tool={t} /> }];
}

function ToolBlock({ tool, onDecide }: { tool: ToolView; onDecide: (tool: ToolView, d: Decision) => void }) {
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
  // 用它会让排队的工具看起来在运行（UI Hub 的 fake-loading 反例），所以画一行安静的占位。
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
          file={<FileLabel path={change.path} />}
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
  const r = tool.result ?? tool.partial;
  const output = resultText(r);
  const images = r?.content.filter((c) => c.type === "image") ?? [];
  const meta = [
    tool.approval === "always" ? "总是允许" : tool.approval === "once" ? "已允许" : undefined,
    tool.durationMs !== undefined ? (tool.durationMs < 1000 ? `${tool.durationMs}ms` : `${(tool.durationMs / 1000).toFixed(1)}s`) : undefined,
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
        {(open) => status === "cancelled" ? (
          <p className="px-3 py-2 text-sm text-muted-foreground">{tool.approval === "deny" ? "已拒绝，没有执行。" : "已中断。"}</p>
        ) : (
          <>
            {(output || images.length === 0) && (
              <ToolResultOutput language={isShell(tool.name) ? "bash" : "text"}>{output || (status === "running" ? "…" : "(no output)")}</ToolResultOutput>
            )}
            {open && images.map((part, i) =>
              part.type === "image" ? <img key={i} src={imageSource(part)} alt="工具返回的图片" className="max-w-full rounded-lg" /> : null,
            )}
          </>
        )}
      </ToolResult>
    </div>
  );
}

/** 提示行（重试、压缩、丢弃的排队消息）。detail 是压缩摘要，可以展开；restore 可以放回输入框。 */
function Notice({ item, onRestore }: { item: NoticeItem; onRestore: (text: string) => void }) {
  const [open, setOpen] = useState(false);
  const tone = item.tone === "error" ? "text-destructive" : item.tone === "warn" ? "text-warning" : "text-muted-foreground";
  return (
    <div data-anchor={`item:${item.key}`} className="flex flex-col gap-1 border-y border-dashed border-border py-2 text-sm" role="status">
      <div className={cn("flex flex-wrap items-center gap-2", tone)}>
        <span>{item.text}</span>
        {item.detail && (
          <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)} className="text-xs underline-offset-2 hover:underline">
            {open ? "收起" : "查看摘要"}
          </button>
        )}
        {item.restore && (
          <button type="button" title={item.restore} onClick={() => onRestore(item.restore!)} className="inline-flex items-center gap-1 text-xs underline-offset-2 hover:underline">
            <RotateCcw className="size-3" aria-hidden />
            放回输入框
          </button>
        )}
      </div>
      {open && item.detail && (
        <div className="gopi-markdown text-muted-foreground">
          <Markdown>{item.detail}</Markdown>
        </div>
      )}
    </div>
  );
}

function imageSource(image: ImageContent) {
  return "url" in image ? image.url : `data:${image.mimeType};base64,${image.data}`;
}

/** 用时的中文写法：不到 1 秒、12秒、2分钟 3秒、1小时 5分钟。 */
export function formatDuration(ms: number): string {
  const sec = Math.round(ms / 1000);
  if (sec < 1) return "不到 1 秒";
  if (sec < 60) return `${sec}秒`;
  const min = Math.floor(sec / 60);
  if (min < 60) return sec % 60 ? `${min}分钟 ${sec % 60}秒` : `${min}分钟`;
  const h = Math.floor(min / 60);
  return min % 60 ? `${h}小时 ${min % 60}分钟` : `${h}小时`;
}

function TaskDuration({ item, onClick }: { item: DurationItem; onClick?: () => void }) {
  const prefix = item.outcome === "aborted" ? "已中断 · " : item.outcome === "error" ? "出错 · " : "";
  const wait = item.waitMs ? `（其中等你审批 ${formatDuration(item.waitMs)}）` : "";
  const text = `${prefix}用时 ${formatDuration(item.ms)}${wait}`;
  if (!onClick) return <p className="text-sm text-muted-foreground">{text}</p>;
  return (
    <button
      type="button"
      onClick={onClick}
      title="在右栏的“活动”页查看这次做了哪些步骤"
      className="group inline-flex w-fit items-center gap-1 rounded-md text-sm text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
    >
      {text}
      <ChevronRight className="size-3.5 transition-transform group-hover:translate-x-0.5" aria-hidden />
    </button>
  );
}

function TurnFoot({ text, item }: { text: string; item: AssistantItem }) {
  const [copied, setCopied] = useState(false);
  const u = item.usage;
  return (
    <div className="flex items-center gap-2 font-mono text-xs text-muted-foreground">
      <button
        type="button"
        aria-label="复制回复"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(text);
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          } catch {
            /* 浏览器不允许复制 */
          }
        }}
        className="inline-flex items-center gap-1 rounded-md px-1 py-0.5 font-sans text-xs outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
      >
        {copied ? <Check className="size-3" aria-hidden /> : <Copy className="size-3" aria-hidden />}
        {copied ? "已复制" : "复制"}
      </button>
      {u && (
        <span>
          输入 {u.input + u.cacheRead} · 输出 {u.output}
          {u.cacheRead ? ` · 缓存命中 ${u.cacheRead}` : ""}
        </span>
      )}
    </div>
  );
}
