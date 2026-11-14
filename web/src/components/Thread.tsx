// 对话区：按 items 的顺序画出用户消息和 assistant 回复。
// 跟随模式：离底部 56px 以内才自动滚动；用户往上翻看历史时不打扰，改为显示"跳到最新"。

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import Markdown from "react-markdown";
import type { Decision } from "../state/events";
import type { AssistantItem, Block, SessionView } from "../state/reducer";
import { Icon } from "./Icon";
import { ToolCard } from "./ToolCard";

const FOLLOW_THRESHOLD = 56;

export function Thread({
  view,
  model,
  onDecide,
  onBranch,
  onRestore,
}: {
  view: SessionView;
  model: string;
  onDecide: (toolCallId: string, d: Decision) => void;
  /** 从这条用户消息重新开始（分支）。 */
  onBranch: (timestamp: number) => void;
  /** 把文字放回输入框（没送出去的排队消息）。 */
  onRestore: (text: string) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [follow, setFollow] = useState(true);

  // 每次内容变化后，如果在跟随模式，就滚到底。useLayoutEffect 在浏览器绘制之前执行，不会闪一下。
  useLayoutEffect(() => {
    const el = ref.current;
    if (el && follow) el.scrollTop = el.scrollHeight;
  }, [view, follow]);

  const onScroll = () => {
    const el = ref.current;
    if (!el) return;
    setFollow(el.scrollHeight - el.scrollTop - el.clientHeight < FOLLOW_THRESHOLD);
  };

  return (
    <>
      <div className="thread" ref={ref} onScroll={onScroll} tabIndex={-1} aria-label="对话">
        <div className="thread-inner">
          {view.items.length === 0 && <Welcome model={model} />}
          {view.items.map((item) =>
            item.kind === "user" ? (
              <div key={item.key} className="msg-user-wrap">
                <div className="msg-user">{item.text}</div>
                {!view.running && (
                  <button className="icon-btn branch-btn" type="button" title="从这条消息重新开始：它和之后的内容不再发给模型（仍保存在会话文件里），文字放回输入框" onClick={() => onBranch(item.timestamp)}>
                    <Icon name="pencil" />重新编辑
                  </button>
                )}
              </div>
            ) : item.kind === "notice" ? (
              <Notice key={item.key} tone={item.tone} text={item.text} detail={item.detail} restore={item.restore} onRestore={onRestore} />
            ) : (
              <Turn key={item.key} item={item} view={view} onDecide={onDecide} />
            ),
          )}
          {view.lastSettled?.errorMessage && !view.running && (
            <div className="stop-note error"><strong>没能开始</strong><span>{view.lastSettled.errorMessage}</span></div>
          )}
        </div>
      </div>
      {!follow && (
        <button className="jump" type="button" onClick={() => setFollow(true)}>
          <Icon name="arrow-down" />跳到最新
        </button>
      )}
    </>
  );
}

/** 提示行。有 detail（压缩摘要）时可以展开看全文。 */
function Notice({ tone, text, detail, restore, onRestore }: { tone: string; text: string; detail?: string; restore?: string; onRestore: (text: string) => void }) {
  const icon = <Icon name={tone === "ok" ? "check" : tone === "error" ? "x" : "alert"} />;
  if (!detail) {
    return (
      <div className={`notice ${tone}`} role="status">
        {icon}<span>{text}</span>
        {restore && <button className="notice-action" type="button" title={restore} onClick={() => onRestore(restore)}>放回输入框</button>}
      </div>
    );
  }
  return (
    <details className={`notice ${tone} notice-detail`}>
      <summary>{icon}<span>{text}</span></summary>
      <div className="notice-body"><Markdown>{detail}</Markdown></div>
    </details>
  );
}

function Welcome({ model }: { model: string }) {
  return (
    <div className="welcome">
      <h2>让 goPi 做点什么</h2>
      <p>
        它可以读文件、改代码、运行命令。会修改文件或执行命令的工具，运行前都会先问你。当前模型：<code>{model || "未知"}</code>
      </p>
    </div>
  );
}

function Turn({ item, view, onDecide }: { item: AssistantItem; view: SessionView; onDecide: (id: string, d: Decision) => void }) {
  const text = item.blocks.map((b) => (b.kind === "text" ? b.text : "")).filter(Boolean).join("\n\n");
  return (
    <article className="turn" aria-label="goPi 的回复">
      <div className="turn-head">
        <span className="avatar" aria-hidden="true">π</span>
        <span>goPi</span>
        <span>· {item.model}</span>
      </div>
      {item.blocks.map((b, i) => (
        <BlockView key={i} block={b} streaming={!item.stopReason && i === item.blocks.length - 1} view={view} onDecide={onDecide} />
      ))}
      {(item.stopReason === "aborted" || item.stopReason === "error") && (
        <div className={`stop-note ${item.stopReason}`}>
          <strong>{item.stopReason === "aborted" ? "已中断" : "出错"}</strong>
          <span>{item.errorMessage ?? ""}</span>
        </div>
      )}
      {item.stopReason === "stop" && <TurnFoot text={text} item={item} />}
    </article>
  );
}

function BlockView({
  block,
  streaming,
  view,
  onDecide,
}: {
  block: Block;
  streaming: boolean;
  view: SessionView;
  onDecide: (id: string, d: Decision) => void;
}) {
  switch (block.kind) {
    case "thinking":
      return <Thinking text={block.text} done={block.done} />;
    case "text":
      return (
        <div className={`text-block${streaming && !block.done ? " caret" : ""}`}>
          {/* react-markdown 默认不渲染原始 HTML（会被转义），模型输出里的 <script> 之类不会执行 */}
          <Markdown>{block.text}</Markdown>
        </div>
      );
    case "tool": {
      const tool = view.tools[block.toolCallId];
      return tool ? <ToolCard tool={tool} onDecide={(d) => onDecide(tool.id, d)} /> : null;
    }
  }
}

/** 思考是次要信息：流式输出时展开，结束后收起。 */
function Thinking({ text, done }: { text: string; done: boolean }) {
  const [open, setOpen] = useState(!done);
  useEffect(() => {
    if (done) setOpen(false);
  }, [done]);
  if (done && !text) return null; // 空的思考块不显示
  return (
    <details className="thinking" open={open} onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)}>
      <summary>
        <Icon name="chevron-right" className="tw" />
        {done ? <span>思考过程</span> : <span className="shimmer">思考中…</span>}
      </summary>
      <div className="body">{text}</div>
    </details>
  );
}

function TurnFoot({ text, item }: { text: string; item: AssistantItem }) {
  const [copied, setCopied] = useState(false);
  const u = item.usage;
  return (
    <div className="turn-foot">
      <button
        className="icon-btn"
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
      >
        <Icon name={copied ? "check" : "copy"} />
        {copied ? "已复制" : "复制"}
      </button>
      {u && (
        <>
          <span className="sep">·</span>
          <span>输入 {u.input + u.cacheRead} · 输出 {u.output}{u.cacheRead ? ` · 缓存命中 ${u.cacheRead}` : ""}</span>
        </>
      )}
    </div>
  );
}
