import { Callout } from "../components/Callout";
import { CodeBlock } from "../components/CodeBlock";
import { Diagram } from "../components/Diagram";
import type { PageId } from "../data/chapters";

interface HomePageProps {
  completed: Set<PageId>;
  onNavigate: (page: PageId, hash?: string) => void;
}

const CARDS: Array<{
  id: PageId;
  num: string;
  title: string;
  desc: React.ReactNode;
  tag: string;
}> = [
  {
    id: "ch01",
    num: "CHAPTER 01",
    title: "什么是 Agent Harness？",
    desc: (
      <>
        搞懂一次 Chat API 调用和完整 Coding Agent 的本质区别，并用 <code>-web -demo</code> 与 Inspector 亲眼看见请求全貌。
      </>
    ),
    tag: "全局心智模型 + 上手实验",
  },
  {
    id: "ch02",
    num: "CHAPTER 02",
    title: "核心引擎：Agent Loop",
    desc: (
      <>
        拆解 <code>runLoop</code> 两层循环、3 个退出条件、报错自救、截断保护与并发工具链，附交互式单步步进器。
      </>
    ),
    tag: "含交互模拟器 · 核心源码",
  },
  {
    id: "ch03",
    num: "CHAPTER 03",
    title: "工具系统与安全边界",
    desc: (
      <>
        为什么工具描述也是提示词？理解双通道结果、2000行/50KB 输出截断、文件互斥队列、<code>ApprovalGate</code> 与进程树清理。
      </>
    ),
    tag: "安全与沙盒基础",
  },
  {
    id: "ch04",
    num: "CHAPTER 04",
    title: "Context Engineering（上下文工程）",
    desc: (
      <>
        System Prompt 组装、<code>TransformMessages</code> 两遍清洗与 3 条保命不变量，以及上下文超限自动压缩切点算法。
      </>
    ),
    tag: "含交互模拟器 · 防 400 核心",
  },
  {
    id: "ch05",
    num: "CHAPTER 05",
    title: "长任务与人机协作",
    desc: (
      <>
        只追加 JSONL v3 会话树如何做到回溯/分叉而不改写历史？还有指数退避重试与运行中插话（Steer / Follow-up）。
      </>
    ),
    tag: "含交互模拟器 · 工程韧性",
  },
  {
    id: "ch06",
    num: "CHAPTER 06",
    title: "事件驱动与前后端解耦",
    desc: (
      <>
        核心如何零 HTTP 依赖同时驱动 CLI 与 Web？深入 <code>protocol.Runner</code>、SSE 断线重连补发与 <code>UI = reduce(events)</code>。
      </>
    ),
    tag: "架构解耦收官",
  },
];

export function HomePage({ completed, onNavigate }: HomePageProps) {
  return (
    <>
      <section className="hero">
        <span className="chapter-kicker">Agent Harness From Scratch · 基于 goPi</span>
        <h1>用 6 章看懂一个真正能干活的 Coding Agent</h1>
        <p className="chapter-lead">
          大语言模型（LLM）本身只是一颗“只读、无状态、会预测下一个词的大脑”。让它真正能读文件、改代码、跑命令、长记忆、抗断网、还会停下来问你“这步危险操作能不能做”的整套工程外壳，就是{" "}
          <strong>Agent Harness</strong>。
        </p>
        <div className="hero-actions">
          <a
            className="btn btn-primary"
            href="/ch01"
            onClick={(e) => {
              e.preventDefault();
              onNavigate("ch01");
            }}
          >
            从第 1 章开始阅读 →
          </a>
          <a
            className="btn"
            href="/lessons"
            onClick={(e) => {
              e.preventDefault();
              onNavigate("lessons");
            }}
          >
            进入 Go 源码带读（Lessons）
          </a>
          <a
            className="btn"
            href="/ch02#sim-agent-loop"
            onClick={(e) => {
              e.preventDefault();
              onNavigate("ch02", "sim-agent-loop");
            }}
          >
            体验 Agent Loop 模拟器
          </a>
        </div>
      </section>

      <h2>为什么用 goPi 来学 Harness？</h2>
      <p>
        很多人在初学 Agent 时，容易一头扎进动辄几十万行的框架或 SDK，只学会了调几个黑盒 API，却不知道模型报错了怎么自救、上下文快满了怎么裁、用户点击“中断”为什么会引发下一次请求报 400。
      </p>
      <p>
        <strong>goPi</strong> 是{" "}
        <a href="https://github.com/badlogic/pi-mono" target="_blank" rel="noreferrer">
          pi-mono
        </a>{" "}
        的精简 Go 语言复刻版：它刻意不依赖厂商 SDK 和繁重框架，把{" "}
        <strong>AI 协议层、Agent 循环、工具沙盒、上下文工程、会话树、事件契约、本地 Web 服务</strong>{" "}
        清晰拆开，同时内置了免 Key 的演示模式（<code>-demo</code>）和 X 光级调试面板（Inspector）。无论你平时用 Python、TypeScript 还是 Go，都能用这套“洋葱模型”彻底摸透 Agent Harness 的骨架。
      </p>

      <Diagram caption="图 0-1：goPi 的四层 Agent Harness 架构。越靠右越贴近无状态模型 API，越靠左越贴近人与持久化运行。">
        <svg viewBox="0 0 820 350" role="img" aria-label="Agent Harness 四层全景图">
          <defs>
            <marker id="idx-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="18" width="780" height="314" rx="14" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="40" y="45" fill="var(--muted)" fontSize="13" fontWeight="700">
            goPi 整体分层：UI 层与核心层通过事件契约彻底解耦
          </text>

          <rect x="42" y="72" width="160" height="236" rx="10" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="122" y="100" textAnchor="middle" fill="var(--text)" fontSize="14" fontWeight="700">
            前端与适配层
          </text>
          <text x="122" y="122" textAnchor="middle" fill="var(--muted)" fontSize="12">
            CLI / Web UI
          </text>
          <rect x="58" y="142" width="128" height="44" rx="7" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="122" y="162" textAnchor="middle" fill="var(--accent)" fontSize="12" fontWeight="600">
            server/ + web/
          </text>
          <text x="122" y="178" textAnchor="middle" fill="var(--muted)" fontSize="11">
            SSE + reduce(事件)
          </text>
          <rect x="58" y="198" width="128" height="44" rx="7" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="122" y="218" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            cmd/gopi
          </text>
          <text x="122" y="234" textAnchor="middle" fill="var(--muted)" fontSize="11">
            打印模式 / 终端审批
          </text>
          <rect x="58" y="254" width="128" height="40" rx="7" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="122" y="278" textAnchor="middle" fill="var(--ok)" fontSize="11" fontWeight="600">
            零 net/http 侵入核心
          </text>

          <rect x="234" y="72" width="174" height="236" rx="10" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="321" y="100" textAnchor="middle" fill="var(--text)" fontSize="14" fontWeight="700">
            长任务外壳
          </text>
          <text x="321" y="122" textAnchor="middle" fill="var(--muted)" fontSize="12">
            coding/ + session/
          </text>
          <rect x="250" y="142" width="142" height="44" rx="7" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="321" y="162" textAnchor="middle" fill="var(--purple)" fontSize="12" fontWeight="600">
            protocol.Runner
          </text>
          <text x="321" y="178" textAnchor="middle" fill="var(--muted)" fontSize="11">
            30 条事件契约
          </text>
          <rect x="250" y="198" width="142" height="44" rx="7" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="321" y="218" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            AgentSession
          </text>
          <text x="321" y="234" textAnchor="middle" fill="var(--muted)" fontSize="11">
            压缩 / 重试 / 排队
          </text>
          <rect x="250" y="254" width="142" height="40" rx="7" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="321" y="278" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            JSONL v3 会话树
          </text>

          <rect x="440" y="72" width="174" height="236" rx="10" fill="var(--bg-elev)" stroke="var(--accent)" strokeWidth="1.5" />
          <text x="527" y="100" textAnchor="middle" fill="var(--accent)" fontSize="14" fontWeight="700">
            核心引擎与手脚
          </text>
          <text x="527" y="122" textAnchor="middle" fill="var(--muted)" fontSize="12">
            agent/ + tools/
          </text>
          <rect x="456" y="142" width="142" height="68" rx="7" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="527" y="166" textAnchor="middle" fill="var(--accent)" fontSize="12" fontWeight="700">
            runLoop 两层循环
          </text>
          <text x="527" y="184" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            请求模型 → 调工具
          </text>
          <text x="527" y="200" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            插话 / 追加 / 中断收尾
          </text>
          <rect x="456" y="222" width="142" height="72" rx="7" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="527" y="246" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            Tools &amp; 审批
          </text>
          <text x="527" y="264" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            read / write / edit / bash
          </text>
          <text x="527" y="280" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            截断 · 文件锁 · 进程树
          </text>

          <rect x="646" y="72" width="136" height="236" rx="10" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="714" y="100" textAnchor="middle" fill="var(--text)" fontSize="14" fontWeight="700">
            统一模型层
          </text>
          <text x="714" y="122" textAnchor="middle" fill="var(--muted)" fontSize="12">
            ai/ + providers/
          </text>
          <rect x="660" y="142" width="108" height="44" rx="7" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="714" y="162" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            TransformMessages
          </text>
          <text x="714" y="178" textAnchor="middle" fill="var(--muted)" fontSize="11">
            历史清洗与配对
          </text>
          <rect x="660" y="198" width="108" height="44" rx="7" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="714" y="218" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            EventStream
          </text>
          <text x="714" y="234" textAnchor="middle" fill="var(--muted)" fontSize="11">
            SSE 流式解析
          </text>
          <rect x="660" y="254" width="108" height="40" rx="7" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="714" y="278" textAnchor="middle" fill="var(--text)" fontSize="11" fontWeight="600">
            Anthropic / OpenAI
          </text>

          <line x1="202" y1="190" x2="232" y2="190" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#idx-arrow)" />
          <line x1="408" y1="190" x2="438" y2="190" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#idx-arrow)" />
          <line x1="614" y1="190" x2="644" y2="190" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#idx-arrow)" />
        </svg>
      </Diagram>

      <h2>6 章学习路线</h2>
      <div className="card-grid">
        {CARDS.map((card) => {
          const done = completed.has(card.id);
          return (
            <a
              key={card.id}
              className="chapter-card"
              href={`/${card.id}`}
              onClick={(e) => {
                e.preventDefault();
                onNavigate(card.id);
              }}
            >
              <div>
                <div className="chapter-card-num">{card.num}</div>
                <h3>{card.title}</h3>
                <p>{card.desc}</p>
              </div>
              <div className="chapter-card-foot">
                <span>{card.tag}</span>
                <strong style={{ color: done ? "var(--ok)" : undefined }}>
                  {done ? "✓ 已学完" : "待学习 →"}
                </strong>
              </div>
            </a>
          );
        })}
      </div>

      <h2>开始前的 1 分钟准备</h2>
      <p>建议在阅读时打开本项目的终端，随时用演示模式或离线测试验证你的理解（完全不需要联网和 API Key）：</p>
      <CodeBlock
        title="在仓库根目录启动免 Key 演示环境与跑测试"
        code={`# 1. 启动带内置假模型的 Web 界面（复制终端打印的 /api/auth?token=... 网址到浏览器）
go run ./cmd/gopi -web -demo

# 2. 跑通所有离线单元测试（使用 faux 假模型与内存文件系统）
go test ./...

# 3. 单独观察一个典型边界场景（例如：等待审批或流式输出时被中断）
go test ./agent -run TestAbort -v`}
      />

      <Callout variant="info" title="阅读建议：零 Go 基础也能看懂">
        <p>
          教程中引用的 Go 片段只保留核心骨架，重点在于<strong>状态流转、循环条件、数据结构设计与工程边界</strong>。你可以把每章最后的小实验和自测题都点开做一遍，建立直觉后再点击进入{" "}
          <a
            href="/lessons"
            onClick={(e) => {
              e.preventDefault();
              onNavigate("lessons");
            }}
          >
            Go 源码带读（Lessons 15 课路线）
          </a>
          精读真实源码，或查阅 <code>awesome-learning/</code>（架构决策与踩坑沉淀）。
        </p>
      </Callout>
    </>
  );
}
