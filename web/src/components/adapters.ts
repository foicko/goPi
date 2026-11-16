// 适配层（原型 web/prototype-hub/src/gopi/adapters.ts 搬过来的）：把 reducer 算出的 SessionView（goPi 的概念）翻译成 UI Hub 组件的 props（组件的概念）。
//
// 组件源码不改（UI Hub 的约定：换肤只改 theme.css，行为只改宿主；唯一的例外是把写死的英文换成中文，
// 清单在 beui/LOCAL-PATCHES.md），所有"goPi 语义 → 组件语义"
// 的映射都集中在这里，方便对照：
//
//   ToolView.status / approval  → ToolResult.status、ToolApproval.status
//   edit 的 details.diff         → FileDiff.lines（tools/diff.Display 的格式：前缀 + 行号 + 内容）
//   write 的 args.content        → FileDiff.lines（整份文件都是新增）
//   一次运行（用户消息到下一条）   → AgentActivity.items（只追加：从事件算出来，旧条目不会被改写）

import type { AgentActivityItem } from "./beui/components/agents/agent-activity";
import type { FileDiffLine } from "./beui/components/agents/file-diff";
import type { ToolApprovalStatus } from "./beui/components/agents/tool-approval";
import type { ToolResultStatus } from "./beui/components/agents/tool-result";
import type { Item, SessionView, ToolView } from "../state/reducer";

type Args = Record<string, unknown>;
const str = (v: unknown) => (typeof v === "string" ? v : undefined);
const argsOf = (t: ToolView): Args => (t.args && typeof t.args === "object" ? (t.args as Args) : {});

export const isShell = (name: string) => name === "bash" || name === "powershell";

/** 工具卡片标题：命令的第一行，或者文件路径。参数还在流式输出时退回工具名。 */
export function toolTarget(t: ToolView): string {
  const a = argsOf(t);
  if (isShell(t.name)) return (str(a.command) ?? "").split("\n")[0] || t.name;
  return str(a.path) ?? str(a.file_path) ?? t.name;
}

/**
 * 中断造成的结果：agent 给中断后剩下的调用（tool_execution.go 的 msgOperationAborted），
 * 和执行到一半发现 ctx 已取消的工具（read/grep/find/ls/write），都只回一条 pi 的 "Operation aborted"。
 * 这不是工具自己失败，界面上和"审批时被中断"一样算已取消，不画成红色的"失败"。
 */
export function abortedResult(t: ToolView): boolean {
  const c = t.result?.content;
  return t.status === "error" && c?.length === 1 && c[0].type === "text" && c[0].text === "Operation aborted";
}

/** ToolResult 只有 running / success / error / cancelled 四态；审批中和执行中都算 running。 */
export function toolStatus(t: ToolView): ToolResultStatus {
  if (t.approval === "deny" || t.approval === "aborted" || abortedResult(t)) return "cancelled";
  if (t.status === "success") return "success";
  if (t.status === "error") return "error";
  return "running";
}

/** 审批卡的状态。卡片不是"批准了什么"的事实来源（hub 的 gotcha）：状态全部从事件推出来。 */
export function approvalStatus(t: ToolView): ToolApprovalStatus {
  switch (t.approval) {
    case "pending":
      return "pending";
    case "deny":
    case "aborted":
      return "denied";
    default:
      if (t.status === "running") return "running";
      if (t.status === "error") return "error";
      if (t.status === "success") return "complete";
      return "approved";
  }
}

export const RISK: Record<string, string> = {
  bash: "会在工作目录里执行这条命令，可能修改文件或访问网络。",
  powershell: "会在工作目录里执行这条命令，可能修改文件或访问网络。",
  write: "会创建或整个覆盖这个文件。",
  edit: "会按下面的替换修改这个文件。",
};

export type DiffSummary = { lines: FileDiffLine[]; added: number; removed: number };

/** 解析 tools/diff.Display 的输出："+ 12 内容" / "- 12 内容" / "  12 内容" / "    ..."。 */
export function parseDisplayDiff(diff: string): DiffSummary {
  let added = 0;
  let removed = 0;
  const lines = diff.split("\n").map((raw, i): FileDiffLine => {
    const m = /^([+\- ])\s*(\d+) (.*)$/.exec(raw);
    if (!m) return { id: `l${i}`, type: "context", content: raw.trim() };
    const n = Number(m[2]);
    if (m[1] === "+") {
      added++;
      return { id: `l${i}`, type: "added", newLine: n, content: m[3] };
    }
    if (m[1] === "-") {
      removed++;
      return { id: `l${i}`, type: "removed", oldLine: n, content: m[3] };
    }
    return { id: `l${i}`, type: "context", oldLine: n, newLine: n, content: m[3] };
  });
  return { lines, added, removed };
}

/** 一个工具调用对文件的改动；不是 write / edit，或者还没有可显示的内容时返回 undefined。 */
export function fileChange(t: ToolView): (DiffSummary & { path: string; streaming: boolean }) | undefined {
  const a = argsOf(t);
  const path = str(a.path);
  if (!path) return undefined;
  if (t.name === "edit") {
    const diff = (t.result?.details as { diff?: string } | undefined)?.diff;
    if (typeof diff !== "string" || !diff) return undefined;
    return { path, streaming: false, ...parseDisplayDiff(diff) };
  }
  if (t.name === "write") {
    const content = str(a.content);
    if (content === undefined) return undefined;
    const lines = content.split("\n").map((c, i): FileDiffLine => ({ id: `w${i}`, type: "added", newLine: i + 1, content: c }));
    return { path, lines, added: lines.length, removed: 0, streaming: t.status !== "success" && t.status !== "error" };
  }
  return undefined;
}

/** 会话里碰过的文件：R 读过，M 改过（写和编辑）。按第一次出现的顺序。 */
export function touchedFiles(view: SessionView): { path: string; mark: "R" | "M" }[] {
  const out = new Map<string, "R" | "M">();
  for (const t of Object.values(view.tools)) {
    const path = str(argsOf(t).path);
    if (!path || t.status === "error") continue;
    if (t.name === "read") {
      if (!out.has(path)) out.set(path, "R");
    } else if (t.name === "write" || t.name === "edit") {
      out.set(path, "M");
    }
  }
  return [...out].map(([path, mark]) => ({ path, mark }));
}

export type Run = { key: string; prompt: string; items: AgentActivityItem[]; working: boolean; seconds?: number };

const firstLine = (s: string, max = 80) => {
  const line = s.trim().split("\n")[0] ?? "";
  return line.length > max ? `${line.slice(0, max)}…` : line;
};

/**
 * 把对话切成"运行"：每条用户消息开始一段，之后的回复、工具、提示都归它。
 * 每段变成 AgentActivity 的条目。条目只由事件推出，已经出现的条目内容不会被改写（只追加，
 * hub 的 activity-must-be-append-only）；工具的状态变化体现在同一条目的统计上。
 */
export function runsOf(view: SessionView, now: number): Run[] {
  const runs: Run[] = [];
  let cur: Run | undefined;
  const push = (item: AgentActivityItem) => {
    if (!cur) {
      cur = { key: "before", prompt: "（会话开始）", items: [], working: false };
      runs.push(cur);
    }
    cur.items.push(item);
  };
  view.items.forEach((it: Item) => {
    if (it.kind === "user") {
      cur = { key: it.key, prompt: firstLine(it.text), items: [], working: false };
      runs.push(cur);
      return;
    }
    if (it.kind === "duration") return; // 用时只在对话里显示
    if (it.kind === "notice") {
      push({ id: it.key, type: "trace", kind: "message", label: it.text });
      return;
    }
    it.blocks.forEach((b, i) => {
      const id = `${it.key}-${i}`;
      if (b.kind === "thinking") push({ id, type: "trace", kind: "thinking", label: "思考", detail: `${b.text.length} 字` });
      else if (b.kind === "text") push({ id, type: "trace", kind: "message", label: "回答", detail: firstLine(b.text, 48) });
      else {
        const t = view.tools[b.toolCallId];
        if (!t) return;
        const change = fileChange(t);
        const action = t.name === "read" ? "read" : t.name === "write" || t.name === "edit" ? "edit" : isShell(t.name) ? "run" : t.name;
        push({ id, type: "tool", action, target: toolTarget(t), additions: change?.added, deletions: change?.removed });
      }
    });
    if (it.errorMessage) push({ id: `${it.key}-err`, type: "trace", kind: "message", label: "出错", detail: it.errorMessage });
  });
  const last = runs.at(-1);
  if (last && view.running) {
    last.working = true;
    if (view.startedAt) last.seconds = Math.max(0, (now - view.startedAt) / 1000);
  }
  return runs;
}

/** 顶部进度条的动作文字（beui:agent-progress 的 label）：只在真实运行期间显示（hub 的 fake-loading 反例）。 */
export function progressLabel(view: SessionView, now: number): string {
  const turn = view.turn > 1 ? ` · 第 ${view.turn} 轮` : "";
  if (view.compacting) return "压缩上下文";
  if (view.retry) {
    const left = Math.max(0, Math.ceil((view.retry.until - now) / 1000));
    return `${left} 秒后重试（第 ${view.retry.attempt}/${view.retry.maxAttempts} 次）`;
  }
  const tools = Object.values(view.tools);
  if (tools.some((t) => t.approval === "pending")) return `等待你的审批${turn}`;
  const running = tools.find((t) => t.status === "running");
  if (running) return `运行 ${running.name}${turn}`;
  if (view.streaming === "thinking") return `思考中${turn}`;
  if (view.streaming === "tool") return `准备调用工具${turn}`;
  if (view.streaming === "text") return `回复中${turn}`;
  return `等待模型${turn}`;
}
