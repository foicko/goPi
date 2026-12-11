import { Callout } from "../components/Callout";
import { CodeBlock } from "../components/CodeBlock";
import { LESSON_PLAN, type PageId } from "../data/chapters";

interface LessonsPageProps {
  completed: Set<PageId>;
  onNavigate: (page: PageId, hash?: string) => void;
}

export function LessonsPage({ completed, onNavigate }: LessonsPageProps) {
  const readyLessons = LESSON_PLAN.filter((l) => l.status === "ready" && l.pageId);

  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">GOPI SOURCE TOUR · Go 源码逐课带读</span>
        <h1>goPi 源码带读（Go 版 · 15 课路线）</h1>
        <p className="chapter-lead">
          如果说前面的 6 章原理教程帮你建立“Agent Harness 是什么”的整体心智模型，这里的 <strong>Lessons 系列</strong> 则直接打开 goPi 的真实 <code>.go</code> 源码，按调用链逐文件、逐函数、逐条不变量带你精读实现细节。
        </p>
        <div className="meta-row">
          <span>源码位置：<code>lessons/gopi-tour.md</code></span>
          <span>
            进度：已上线 <strong>{readyLessons.length}</strong> / {LESSON_PLAN.length} 课
          </span>
        </div>
      </div>

      <Callout variant="info" title="带读范围约定：只讲 Agent Harness 核心">
        <p>
          本系列聚焦真正决定 Agent 能力的工程内核：<strong>Agent Loop、Tool Use、Context Engineering、Skills / 提示词模板、Session 会话树与重试、LLM 协议层（Anthropic / OpenAI）以及 <code>protocol</code> 核心契约与审批门控</strong>。
        </p>
        <p>
          为了保持主线纯粹，<code>web/</code>（Web UI 设计）、<code>server/</code>（HTTP/SSE 传输层）和 <code>cmd/gopi</code> / <code>config/</code>（CLI 与设置接线）等与 Harness 核心无关的代码不在源码带读范围内。
        </p>
      </Callout>

      <h2>已上线课程</h2>
      <div className="card-grid">
        {readyLessons.map((lesson) => {
          const id = lesson.pageId!;
          const done = completed.has(id);
          return (
            <a
              key={lesson.num}
              className="chapter-card"
              href={`/lessons/${String(lesson.num).padStart(2, "0")}`}
              onClick={(e) => {
                e.preventDefault();
                onNavigate(id);
              }}
            >
              <div>
                <div className="chapter-card-num">LESSON {String(lesson.num).padStart(2, "0")}</div>
                <h3>{lesson.title}</h3>
                <p>{lesson.scope}</p>
              </div>
              <div className="chapter-card-foot">
                <span>{lesson.date ?? "已写"}</span>
                <strong style={{ color: done ? "var(--ok)" : undefined }}>
                  {done ? "✓ 已学完" : "开始阅读 →"}
                </strong>
              </div>
            </a>
          );
        })}
      </div>

      <h2>15 课完整路线图</h2>
      <p>
        每课固定按这个顺序展开：<strong>整体结构与调用链（配图）→ 为什么这样设计 → 逐一介绍源码（阅读清单 + 逐段精读）→ 先跳过什么 → 自己跑一跑 &amp; 检验问题</strong>。
      </p>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th style={{ width: "54px" }}>课</th>
              <th>主题与核心内容</th>
              <th>涉及包 / 文件</th>
              <th style={{ width: "92px" }}>状态</th>
            </tr>
          </thead>
          <tbody>
            {LESSON_PLAN.map((l) => (
              <tr key={l.num}>
                <td>
                  <strong>{l.num}</strong>
                </td>
                <td>
                  {l.status === "ready" && l.pageId ? (
                    <a
                      href={`/lessons/${String(l.num).padStart(2, "0")}`}
                      onClick={(e) => {
                        e.preventDefault();
                        onNavigate(l.pageId!);
                      }}
                    >
                      <strong>{l.title}</strong>
                    </a>
                  ) : (
                    <span>{l.title}</span>
                  )}
                </td>
                <td>
                  <code>{l.scope}</code>
                </td>
                <td>
                  {l.status === "ready" ? (
                    <span className="status-pill status-ready">已上线</span>
                  ) : (
                    <span className="status-pill status-todo">待写</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <h2>边读边跑的验证方式</h2>
      <CodeBlock
        title="不联网、免 Key 跑通核心单测与事件流检查"
        code={`# 1. 离线跑通 agent / tools / coding / session 全套核心测试
go test ./agent ./tools/... ./coding/... ./session -v

# 2. 用内置假模型跑一条完整消息并检查 30 条事件契约
go run ./cmd/gopi -demo -json -yes -p "hi" | go run ./cmd/eventcheck`}
      />
    </>
  );
}
