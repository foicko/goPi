// 工具卡片：运行时展开，成功后收起，失败保持展开（awesome-learning/webui-design.md）。
// 审批面板挂在卡片里面，不另起一张卡片。

import { useEffect, useState } from "react";
import type { Decision } from "../state/events";
import { resultText, type ToolView } from "../state/reducer";
import { Icon } from "./Icon";
import { ToolArgs } from "./ToolArgs";

const TOOL_ICON: Record<string, string> = { read: "eye", edit: "pencil", write: "file-plus", bash: "terminal", powershell: "terminal" };
const TOOL_RISK: Record<string, string> = {
  edit: "会修改工作区中的文件",
  write: "会在工作区中创建或覆盖文件",
  bash: "会在工作目录中执行 shell 命令",
  powershell: "会在工作目录中执行 PowerShell 命令",
};

/** 卡片标题行里显示的参数摘要：命令、路径。 */
function summarize(args: unknown): string {
  if (!args || typeof args !== "object") return "";
  const a = args as Record<string, unknown>;
  if (typeof a.command === "string") return a.command;
  if (typeof a.path === "string") return a.path;
  const first = Object.values(a)[0];
  return typeof first === "string" ? first : "";
}

const STATUS_LABEL: Record<ToolView["status"], string> = {
  pending: "准备中",
  waiting: "等待审批",
  running: "运行中",
  success: "完成",
  error: "失败",
};

export function ToolCard({ tool, onDecide }: { tool: ToolView; onDecide: (d: Decision) => void }) {
  const [open, setOpen] = useState(true);
  // 状态变了才调整展开：成功收起，失败、等待审批展开。用户手动点过之后，下次状态变化前保持用户的选择。
  useEffect(() => {
    if (tool.status === "success") setOpen(false);
    if (tool.status === "error" || tool.status === "waiting") setOpen(true);
  }, [tool.status]);

  const shown = tool.result ?? tool.partial;
  const statusClass = tool.status === "pending" ? "running" : tool.status;
  const glyph = { success: "check", error: "x", waiting: "alert" }[tool.status as string];

  return (
    <section className="tool" data-open={String(open)} data-status={statusClass} aria-label={`工具 ${tool.name}`}>
      <button className="tool-head" type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className={`status-icon ${statusClass}`} aria-hidden="true">{glyph && <Icon name={glyph} />}</span>
        <span className="tool-name">
          <Icon name={TOOL_ICON[tool.name] ?? "terminal"} />
          {tool.name}
        </span>
        <span className="tool-target" title={summarize(tool.args)}>{summarize(tool.args)}</span>
        {(tool.approval === "once" || tool.approval === "always") && (
          <span className="appr-chip"><Icon name="shield" />{tool.approval === "always" ? "总是允许" : "已允许"}</span>
        )}
        <span className="tool-meta">{meta(tool)}</span>
        <span className="sr-only">{STATUS_LABEL[tool.status]}</span>
        <Icon name="chevron-right" className="chev" />
      </button>
      <div className="tool-body">
        <ToolArgs tool={tool} />
        {shown && <div className="tool-output"><ToolOutput tool={tool} /></div>}
      </div>
      {tool.approval === "pending" && <Approval name={tool.name} onDecide={onDecide} />}
    </section>
  );
}

function meta(t: ToolView): string {
  if (t.approval === "deny") return "已拒绝";
  if (t.approval === "aborted") return "已中断";
  if (t.durationMs !== undefined) return t.durationMs < 1000 ? `${t.durationMs}ms` : `${(t.durationMs / 1000).toFixed(1)}s`;
  return "";
}

/** 工具输出：edit 显示 diff，其余显示文字（bash 用终端的样式）。 */
function ToolOutput({ tool }: { tool: ToolView }) {
  const r = tool.result ?? tool.partial;
  const details = (r?.details ?? {}) as { diff?: string };
  // edit 成功时 details.diff 是 tools/diff.Display 的输出：每行以 "+"、"-" 或空格开头，后面是行号和内容。
  if (typeof details.diff === "string" && details.diff) {
    return (
      <div className="codeview diff">
        {details.diff.split("\n").map((line, i) => {
          const sign = line[0];
          const cls = sign === "+" ? "add" : sign === "-" ? "del" : "";
          return (
            <div key={i} className={`ln ${cls}`}>
              <span>{sign === "+" || sign === "-" ? sign : ""}</span>
              <span>{line.slice(1)}</span>
            </div>
          );
        })}
      </div>
    );
  }
  const text = resultText(r);
  return <pre className="term">{text || (tool.status === "running" ? "…" : "")}</pre>;
}

function Approval({ name, onDecide }: { name: string; onDecide: (d: Decision) => void }) {
  return (
    <div
      className="approval"
      role="group"
      aria-label={`是否允许运行 ${name}`}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          onDecide("deny");
        }
      }}
    >
      <div className="approval-title">
        <span>允许运行 {name}？</span>
        <span className="badge">待审批</span>
        <span className="approval-why">{TOOL_RISK[name] ?? ""}</span>
      </div>
      <div className="approval-actions">
        <button className="btn primary" type="button" autoFocus onClick={() => onDecide("once")}>
          允许一次 <kbd>Enter</kbd>
        </button>
        <button className="btn" type="button" onClick={() => onDecide("always")}>
          本会话总是允许 {name}
        </button>
        <button className="btn ghost" type="button" onClick={() => onDecide("deny")}>
          拒绝 <kbd>Esc</kbd>
        </button>
      </div>
    </div>
  );
}
