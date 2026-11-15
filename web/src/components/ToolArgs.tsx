// 工具参数的展示：审批时用户要看清"到底要做什么"，所以按工具渲染，不直接显示 JSON。
//
//   bash / powershell  命令（终端样式）和超时
//   write              目标路径 + 带行号的文件内容
//   edit               目标路径 + 每处修改的"删除 / 新增"预览
//   read               路径和读取范围
//   其他工具            格式化的 JSON
//
// 参数还在流式输出时（toolcall_delta），tool.args 还没有，只能显示拼到一半的原文。
// 参数一完整（toolcall_end），就换成上面这些视图；审批总在参数完整之后，所以审批时看到的一定是结构化视图。
// 参数不合工具的格式时（模型偶尔会给错字段），退回 JSON，宁可难看也不能漏掉信息。

import { useState, type ReactElement } from "react";
import type { ToolView } from "../state/reducer";

type Args = Record<string, unknown>;

const str = (v: unknown) => (typeof v === "string" ? v : undefined);
const num = (v: unknown) => (typeof v === "number" ? v : undefined);

/** 预览最多显示多少行；更长的内容折叠，点"展开"看全部。 */
const PREVIEW_LINES = 20;

export function ToolArgs({ tool }: { tool: ToolView }) {
  const a = tool.args;
  if (!a || typeof a !== "object") {
    return <pre className="args">{tool.argsText || "…"}</pre>;
  }
  const args = a as Args;
  switch (tool.name) {
    case "bash":
    case "powershell":
      if (str(args.command) !== undefined) return <CommandArgs args={args} shell={tool.name} />;
      break;
    case "write":
      if (str(args.path) !== undefined && str(args.content) !== undefined) return <WriteArgs path={args.path as string} content={args.content as string} />;
      break;
    case "edit": {
      const edits = editsOf(args);
      // edit 成功后，结果里有真正的 diff（带行号，ToolOutput 显示），这里就不再重复显示修改预览。
      if (str(args.path) !== undefined && edits) return <EditArgs path={args.path as string} edits={edits} hideEdits={hasDiff(tool)} />;
      break;
    }
    case "read":
      if (str(args.path) !== undefined) return <ReadArgs args={args} />;
      break;
  }
  return <pre className="args">{tool.argsText}</pre>;
}

function hasDiff(tool: ToolView): boolean {
  const d = (tool.result?.details ?? {}) as { diff?: unknown };
  return typeof d.diff === "string" && d.diff !== "";
}

/** edit 的参数是 edits: [{oldText, newText}]；也接受只有一处修改的旧写法（顶层的 oldText / newText）。 */
function editsOf(args: Args): { oldText: string; newText: string }[] | undefined {
  if (Array.isArray(args.edits)) {
    const list = args.edits.filter(
      (e): e is { oldText: string; newText: string } => !!e && typeof e === "object" && typeof e.oldText === "string" && typeof e.newText === "string",
    );
    return list.length === args.edits.length && list.length > 0 ? list : undefined;
  }
  const o = str(args.oldText), n = str(args.newText);
  return o !== undefined && n !== undefined ? [{ oldText: o, newText: n }] : undefined;
}

function CommandArgs({ args, shell }: { args: Args; shell: string }) {
  const timeout = num(args.timeout);
  return (
    <div className="targs">
      <pre className="term targs-cmd">
        <span className="prompt" aria-hidden="true">{shell === "powershell" ? "PS> " : "$ "}</span>
        {args.command as string}
      </pre>
      {timeout !== undefined && <div className="targs-meta">超时 {timeout} 秒</div>}
    </div>
  );
}

function WriteArgs({ path, content }: { path: string; content: string }) {
  const lines = content.split("\n");
  if (lines.length > 1 && lines[lines.length - 1] === "") lines.pop(); // 末尾换行不算一行
  return (
    <div className="targs">
      <div className="targs-meta">
        写入 <code>{path}</code> · {lines.length} 行 · {formatSize(new TextEncoder().encode(content).length)}
      </div>
      <Lines lines={lines} render={(line, i) => (
        <div key={i} className="ln"><span>{i + 1}</span><span>{line}</span></div>
      )} />
    </div>
  );
}

function EditArgs({ path, edits, hideEdits }: { path: string; edits: { oldText: string; newText: string }[]; hideEdits: boolean }) {
  return (
    <div className="targs">
      <div className="targs-meta">
        修改 <code>{path}</code> · {edits.length} 处
      </div>
      {!hideEdits &&
        edits.map((e, i) => {
          // 没有行号：模型给的只是要替换的原文片段，行号要等工具真正执行、在文件里找到它之后才知道。
          const rows = [
            ...e.oldText.split("\n").map((t) => ({ sign: "-", text: t })),
            ...e.newText.split("\n").map((t) => ({ sign: "+", text: t })),
          ];
          return (
            <div key={i} className="targs-edit">
              {edits.length > 1 && <div className="targs-sub">第 {i + 1} 处</div>}
              <Lines lines={rows} diff render={(r, j) => (
                <div key={j} className={`ln ${r.sign === "+" ? "add" : "del"}`}><span>{r.sign}</span><span>{r.text}</span></div>
              )} />
            </div>
          );
        })}
    </div>
  );
}

function ReadArgs({ args }: { args: Args }) {
  const offset = num(args.offset), limit = num(args.limit);
  let range = "整个文件";
  if (offset !== undefined && limit !== undefined) range = `第 ${offset}–${offset + limit - 1} 行`;
  else if (offset !== undefined) range = `从第 ${offset} 行起`;
  else if (limit !== undefined) range = `前 ${limit} 行`;
  return (
    <div className="targs">
      <div className="targs-meta">
        读取 <code>{args.path as string}</code> · {range}
      </div>
    </div>
  );
}

/** 一组行：超过 PREVIEW_LINES 时先只显示前面一段，下面一个按钮展开全部。 */
function Lines<T>({ lines, render, diff }: { lines: T[]; render: (l: T, i: number) => ReactElement; diff?: boolean }) {
  const [all, setAll] = useState(false);
  const shown = all ? lines : lines.slice(0, PREVIEW_LINES);
  return (
    <>
      <div className={`codeview targs-code${diff ? " diff" : ""}`}>{shown.map(render)}</div>
      {lines.length > PREVIEW_LINES && (
        <button className="targs-more" type="button" onClick={() => setAll(!all)}>
          {all ? "收起" : `展开全部 ${lines.length} 行（还有 ${lines.length - PREVIEW_LINES} 行）`}
        </button>
      )}
    </>
  );
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}
