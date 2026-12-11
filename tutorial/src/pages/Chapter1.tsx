import { Callout } from "../components/Callout";
import { ChapterFooter } from "../components/ChapterFooter";
import { CodeBlock } from "../components/CodeBlock";
import { Diagram } from "../components/Diagram";
import { QuizList } from "../components/QuizList";
import type { PageId } from "../data/chapters";

interface ChapterProps {
  isCompleted: boolean;
  onToggleComplete: (id: PageId) => void;
  onNavigate: (page: PageId, hash?: string) => void;
}

export function Chapter1({ isCompleted, onToggleComplete, onNavigate }: ChapterProps) {
  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">CHAPTER 01 · 心智模型</span>
        <h1>什么是 Agent Harness？</h1>
        <p className="chapter-lead">
          把大模型比作一名坐在玻璃房里的天才工程师：他有顶尖的知识，但没有手脚、没有长期记忆、每次醒来都会忘记上一轮聊过什么。为他装上手脚、递上笔记本、系上安全带的那套系统，就是 Harness。
        </p>
        <div className="meta-row">
          <span>预计阅读：10 分钟</span>
          <span>
            核心抓手：<code>gopi -web -demo</code> · Inspector
          </span>
        </div>
      </div>

      <h2>1.1 大模型的三个“先天限制”</h2>
      <p>
        如果你只调过一次聊天 API（比如发送 <code>"用一句话介绍 Go 语言"</code> 并打印回复），你可能会觉得“Agent 不就是让模型多思考几步吗？”其实远远不止。原生 LLM API 有三个非常硬的物理边界：
      </p>
      <ol>
        <li>
          <strong>它不能直接碰你的电脑</strong>：模型返回的永远只是一段文本或结构化 JSON（例如“我想调用 <code>read</code> 读 <code>go.mod</code>”）。它自己打不开磁盘文件，也运行不了 <code>go test</code>。真正执行动作的是你本地的程序。
        </li>
        <li>
          <strong>它是完全无状态（Stateless）的</strong>：哪怕是第 10 轮对话，模型服务器也不会“记住”前 9 轮发生了什么。你必须在每一次 HTTP 请求里，把系统提示词、可用工具清单、历史消息和最新工具结果<strong>重新打包发过去</strong>。
        </li>
        <li>
          <strong>上下文窗口有限且计费昂贵</strong>：读了一个 10MB 的日志、工具报错崩掉、用户中途点停止、网络突然 429 限流——大模型自己都处理不了这些现实世界的混乱。
        </li>
      </ol>

      <Callout variant="info" title="为什么叫 “Harness”（挽具 / 装备）？">
        <p>
          马跑得很快，但要把马的力量稳定地变成生产力，需要缰绳、马鞍、刹车和车架——这就是 Harness（马具/挽具）。对应到软件工程里：<strong>LLM 是马（推理引擎），Agent Harness 是套在模型外面的全部工程基础设施</strong>，包括循环调度、工具执行、审批防线、上下文管理、历史持久化与交互界面。
        </p>
      </Callout>

      <h2>1.2 Chat API vs Agent Harness：一张图看清边界</h2>
      <p>下面对比“一次普通聊天”和“一次 goPi Coding Agent 任务”之间到底多出了哪些环节：</p>

      <Diagram caption="图 1-1：Chat API 只走一条直线；Agent Harness 是围绕模型建立的闭环工程系统。">
        <svg viewBox="0 0 820 380" role="img" aria-label="Chat API 与 Agent Harness 对比图">
          <defs>
            <marker id="ch1-arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
            <marker id="ch1-arr-warn" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--warn)" />
            </marker>
          </defs>

          <rect x="20" y="16" width="780" height="106" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="38" y="42" fill="var(--muted)" fontSize="13" fontWeight="700">
            方式 A：普通 Chat API（单次一问一答，模型无手脚、无循环）
          </text>
          <rect x="44" y="58" width="160" height="44" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="124" y="84" textAnchor="middle" fill="var(--text)" fontSize="13" fontWeight="600">
            1. 用户输入 Prompt
          </text>
          <rect x="290" y="58" width="210" height="44" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="395" y="84" textAnchor="middle" fill="var(--text)" fontSize="13" fontWeight="600">
            2. 请求 LLM（只发一次）
          </text>
          <rect x="586" y="58" width="186" height="44" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="679" y="84" textAnchor="middle" fill="var(--text)" fontSize="13" fontWeight="600">
            3. 打印文字，结束
          </text>
          <line x1="204" y1="80" x2="288" y2="80" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch1-arr)" />
          <line x1="500" y1="80" x2="584" y2="80" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch1-arr)" />

          <rect x="20" y="142" width="780" height="222" rx="12" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="38" y="170" fill="var(--accent)" fontSize="13" fontWeight="700">
            方式 B：goPi Agent Harness（闭环驱动 + 上下文清洗 + 安全闸门 + 持久化）
          </text>

          <rect x="40" y="192" width="144" height="54" rx="8" fill="var(--bg-elev)" stroke="var(--accent-border)" />
          <text x="112" y="216" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            上下文组装 &amp; 清洗
          </text>
          <text x="112" y="234" textAnchor="middle" fill="var(--muted)" fontSize="11">
            AGENTS.md + 压缩摘要
          </text>

          <rect x="218" y="192" width="150" height="54" rx="8" fill="var(--bg-elev)" stroke="var(--accent-border)" />
          <text x="293" y="216" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            请求模型 (SSE 流)
          </text>
          <text x="293" y="234" textAnchor="middle" fill="var(--muted)" fontSize="11">
            失败可自动退避重试
          </text>

          <rect x="404" y="192" width="166" height="54" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="487" y="216" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            审批闸门 &amp; 工具沙盒
          </text>
          <text x="487" y="234" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            高危操作先问人 · 输出截断
          </text>

          <rect x="606" y="192" width="172" height="54" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="692" y="216" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            写回结果 &amp; 落盘
          </text>
          <text x="692" y="234" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            JSONL 树 · 发事件给 UI
          </text>

          <line x1="184" y1="219" x2="216" y2="219" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch1-arr)" />
          <line x1="368" y1="219" x2="402" y2="219" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch1-arr)" />
          <line x1="570" y1="219" x2="604" y2="219" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch1-arr)" />

          <path
            d="M 692 246 L 692 310 L 112 310 L 112 248"
            fill="none"
            stroke="var(--warn)"
            strokeWidth="2"
            strokeDasharray="6 4"
            markerEnd="url(#ch1-arr-warn)"
          />
          <rect x="255" y="294" width="290" height="28" rx="6" fill="var(--bg-elev)" stroke="var(--warn-border)" />
          <text x="400" y="313" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="600">
            只要模型还要调用工具（或有插话），就继续下一回合
          </text>

          <text x="40" y="348" fill="var(--muted)" fontSize="12">
            横跨全程：全链路 context.Context 中断控制 · 统一事件流驱动 CLI / Web UI
          </text>
        </svg>
      </Diagram>

      <h2>1.3 一个好的 Harness 由哪四大支柱组成？</h2>
      <p>
        在 <code>goPi</code> 的设计里，整个系统可以浓缩成四块核心能力，刚好对应本教程后续的 5 个章节：
      </p>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>支柱</th>
              <th>解决什么问题</th>
              <th>goPi 里的对应位置</th>
              <th>对应章节</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>
                <strong>1. Agent Loop（引擎）</strong>
              </td>
              <td>驱动“想 → 调工具 → 看结果 → 再想”的多回合循环，处理报错、截断与中途停止</td>
              <td>
                <code>agent/loop.go</code>、<code>agent/tool_execution.go</code>
              </td>
              <td>
                <a
                  href="/ch02"
                  onClick={(e) => {
                    e.preventDefault();
                    onNavigate("ch02");
                  }}
                >
                  第 2 章
                </a>
              </td>
            </tr>
            <tr>
              <td>
                <strong>2. Tools &amp; Safety（手脚与刹车）</strong>
              </td>
              <td>定义模型能做什么（读写改搜/Shell），把工具输出控制在不撑爆窗口的大小，高危动作前拦截询问</td>
              <td>
                <code>tools/</code>、<code>coding/coding.go</code>、<code>protocol/runtime.go</code>
              </td>
              <td>
                <a
                  href="/ch03"
                  onClick={(e) => {
                    e.preventDefault();
                    onNavigate("ch03");
                  }}
                >
                  第 3 章
                </a>
              </td>
            </tr>
            <tr>
              <td>
                <strong>3. Context &amp; Session（记忆与韧性）</strong>
              </td>
              <td>组装系统提示词与项目规则、清洗非法历史防止 400、超长自动压缩、用会话树保存历史并支持重试与插话</td>
              <td>
                <code>ai/transform.go</code>、<code>coding/compaction/</code>、<code>session/</code>
              </td>
              <td>
                <a
                  href="/ch04"
                  onClick={(e) => {
                    e.preventDefault();
                    onNavigate("ch04");
                  }}
                >
                  第 4 章
                </a>{" "}
                ·{" "}
                <a
                  href="/ch05"
                  onClick={(e) => {
                    e.preventDefault();
                    onNavigate("ch05");
                  }}
                >
                  第 5 章
                </a>
              </td>
            </tr>
            <tr>
              <td>
                <strong>4. Event Protocol（仪表盘与解耦）</strong>
              </td>
              <td>核心只发标准化事件，CLI 和 Web 前端都是事件的消费者，互不耦合且支持断线重连</td>
              <td>
                <code>protocol/</code>、<code>server/</code>、<code>web/src/state/reducer.ts</code>
              </td>
              <td>
                <a
                  href="/ch06"
                  onClick={(e) => {
                    e.preventDefault();
                    onNavigate("ch06");
                  }}
                >
                  第 6 章
                </a>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <h2>1.4 动手实验：用 X 光机（Inspector）亲眼看清一轮运行</h2>
      <p>
        在写任何一行代码之前，最有效的建立直觉方式是亲眼看看 <code>goPi</code> 运行时到底往模型发了什么、又收到了什么事件。
      </p>
      <CodeBlock title="在终端运行演示模式" code="go run ./cmd/gopi -web -demo" />
      <ol>
        <li>
          用浏览器打开终端打印出的 <code>http://127.0.0.1:8787/api/auth?token=...</code> 链接（注意这个带 token 的链接是一次性认证入口，打开后会自动种下 Cookie 并跳转到首页）。
        </li>
        <li>
          在输入框随便发一条消息（例如 <code>你好</code>，或者发送包含 <code>重试</code> 两个字的消息触发演示模式模拟的 529 过载自动重试）。
        </li>
        <li>
          按快捷键 <kbd>Alt+I</kbd>（或点击右上角切换右栏到 <strong>Inspector</strong> 标签页），逐个点击里面的三个子页：
          <ul>
            <li>
              <strong>事件</strong>：你会看到从 <code>agent_start</code>、<code>turn_start</code>、<code>message_start</code>、一串 <code>message_update</code> 增量，到 <code>tool_execution_*</code>、<code>turn_end</code>、<code>agent_end</code>、<code>agent_settled</code> 的完整事件流水线。
            </li>
            <li>
              <strong>调用</strong>：你会看到每一轮模型调用真实发出的 JSON 请求体（包含 <code>system</code>、<code>tools</code> Schema 和 <code>messages</code> 历史），以及服务器发回来的原始事件流（<code>response_raw</code>）。
            </li>
            <li>
              <strong>用量</strong>：你会看到每一轮的输入 Token、缓存命中（<code>cacheRead</code>）和输出 Token，理解为什么提示词缓存能让多轮 Agent 的成本大幅下降。
            </li>
          </ul>
        </li>
      </ol>

      <Callout variant="warn" title="新手最常见的 2 个误区">
        <ul>
          <li>
            <strong>误区 1：“模型自己在后台记住了上一步做了什么”</strong> —— 错！你可以在 Inspector 的「调用」页对比 Turn 1 和 Turn 2 的请求体：Turn 2 的 <code>messages</code> 数组里不仅有用户的提问，还完整附带了 Turn 1 的助手工具调用和工具执行结果。一切记忆都是 Harness 拼好再发一遍的。
          </li>
          <li>
            <strong>误区 2：“Agent 框架只要写个 while 循环调 API 就行”</strong> —— 写一个 Demo 只需要 30 行代码，但一旦用户按下中断、工具吐出 5MB 报错、模型在 JSON 写到一半时撞上 <code>max_tokens</code>、或者中途切换模型协议，没有规范的 Harness 就会立刻崩溃或报 400 错误。后面的章节会逐一解决这些问题。
          </li>
        </ul>
      </Callout>

      <h2>1.5 自测题（点击展开答案）</h2>
      <QuizList
        items={[
          {
            question: (
              <>
                1. 当模型决定“调用 <code>read</code> 读取 <code>go.mod</code>”时，文件究竟是谁打开的？
              </>
            ),
            answer: (
              <>
                是本地的 Harness（<code>goPi</code> 进程里的 <code>tools/read.go</code>）打开的。模型只是在回复里输出了一个结构化的 <code>ToolCall</code>（函数名 + JSON 参数），然后停止生成等待结果；Harness 执行完文件读取后，把文件内容包装成 <code>ToolResultMessage</code>，连同之前的对话一起再次请求模型。
              </>
            ),
          },
          {
            question: "2. 如果不启动 Web，只想看模型每轮实际发出的 HTTP 请求体，goPi 提供了什么命令行参数？",
            answer: (
              <>
                可以运行 <code>go run ./cmd/gopi -raw -p "你的问题"</code>（会把每轮请求体打印到 stderr），也可以加上 <code>-json</code> 把标准化线上事件输出为 JSONL。
              </>
            ),
          },
        ]}
      />

      <ChapterFooter
        pageId="ch01"
        isCompleted={isCompleted}
        onToggleComplete={onToggleComplete}
        onNavigate={onNavigate}
        completeLabel="学完本章了吗？记录你的学习进度："
        prev={{ page: "index", dir: "← 上一页", title: "教程首页与学习路径" }}
        next={{ page: "ch02", dir: "下一章 →", title: "第 2 章：核心引擎——Agent Loop" }}
      />
    </>
  );
}
