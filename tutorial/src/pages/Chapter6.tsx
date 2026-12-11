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

export function Chapter6({ isCompleted, onToggleComplete, onNavigate }: ChapterProps) {
  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">CHAPTER 06 · 架构解耦收官</span>
        <h1>核心与界面解耦：事件驱动、SSE 与纯函数 UI</h1>
        <p className="chapter-lead">
          为什么同一个 <code>AgentSession</code> 可以同时服务命令行打印模式（CLI）、自动化评测校验器（<code>eventcheck</code>）和带多标签页同步的 Web 界面？秘密在于把“业务核心”和“展示传输”用一条严格校验的事件契约彻底切开。
        </p>
        <div className="meta-row">
          <span>预计阅读：16 分钟</span>
          <span>
            核心源码：<code>protocol/</code> · <code>server/</code> · <code>web/src/state/reducer.ts</code>
          </span>
        </div>
      </div>

      <h2>
        6.1 一条不可逾越的红线：<code>agent/</code> 绝不依赖 <code>net/http</code>
      </h2>
      <p>
        在很多刚起步的工程里，开发者习惯把 WebSocket 句柄或者 HTTP ResponseWriter 直接传进 Agent 循环。短期图省事，后期一旦想加 CLI、批处理或自动化单测，就会发现核心代码被 HTTP 死死绑住。
      </p>
      <p>
        goPi 在 <code>agent/deps_test.go</code> 里甚至专门写了一条测试 <code>TestNoHTTPDependency</code>，每次跑测试都会执行 <code>go list -deps .</code> 检查依赖图：只要 <code>./agent</code> 直接或间接引入了 <code>net/http</code>，测试立刻失败！
      </p>

      <Diagram caption="图 6-1：核心只实现 protocol.Runner 并按规范 Emit 事件；前端通过可选接口和事件流与它协作。">
        <svg viewBox="0 0 820 265" role="img" aria-label="protocol.Runner 接口与多前端解耦图">
          <defs>
            <marker id="ch6-arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="16" width="780" height="232" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="42" y="42" width="184" height="180" rx="10" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="134" y="68" textAnchor="middle" fill="var(--text)" fontSize="13" fontWeight="700">
            核心实现（零 HTTP）
          </text>
          <text x="134" y="92" textAnchor="middle" fill="var(--muted)" fontSize="12">
            agent.Agent
          </text>
          <text x="134" y="114" textAnchor="middle" fill="var(--muted)" fontSize="12">
            coding.AgentSession
          </text>
          <text x="134" y="136" textAnchor="middle" fill="var(--muted)" fontSize="12">
            settingsRunner
          </text>
          <rect x="58" y="156" width="152" height="48" rx="6" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="134" y="177" textAnchor="middle" fill="var(--ok)" fontSize="11" fontWeight="700">
            TestNoHTTPDependency
          </text>
          <text x="134" y="194" textAnchor="middle" fill="var(--text-secondary)" fontSize="10">
            守住核心绝对纯净
          </text>

          <rect x="284" y="54" width="210" height="156" rx="10" fill="var(--purple-soft)" stroke="var(--purple-border)" strokeWidth="1.5" />
          <text x="389" y="80" textAnchor="middle" fill="var(--purple)" fontSize="13" fontWeight="700">
            protocol 契约边界
          </text>
          <text x="389" y="106" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            Runner.Run(ctx, req, io)
          </text>
          <text x="389" y="128" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            io.Emit(event) · io.Approve(...)
          </text>
          <text x="389" y="150" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            可选能力：Compactor / Brancher
          </text>
          <text x="389" y="168" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            Queuer / Forker / ModelSelector
          </text>
          <text x="389" y="190" textAnchor="middle" fill="var(--purple)" fontSize="11" fontWeight="600">
            Check / CheckStream 30 条规则
          </text>

          <rect x="554" y="38" width="224" height="52" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="666" y="61" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            CLI 打印模式 (-p / -json)
          </text>
          <text x="666" y="79" textAnchor="middle" fill="var(--muted)" fontSize="11">
            终端读行审批 / 输出 JSONL
          </text>

          <rect x="554" y="106" width="224" height="54" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="666" y="129" textAnchor="middle" fill="var(--accent)" fontSize="12" fontWeight="700">
            Web 服务 (server/ + web/)
          </text>
          <text x="666" y="147" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            SSE 推送 + POST 命令 + reduce
          </text>

          <rect x="554" y="176" width="224" height="48" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="666" y="198" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            黄金测试集 &amp; eventcheck
          </text>
          <text x="666" y="214" textAnchor="middle" fill="var(--muted)" fontSize="11">
            Go 与 TS 共用 9 个 golden JSONL
          </text>

          <line x1="226" y1="132" x2="282" y2="132" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch6-arr)" />
          <line x1="494" y1="100" x2="552" y2="64" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch6-arr)" />
          <line x1="494" y1="132" x2="552" y2="132" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch6-arr)" />
          <line x1="494" y1="164" x2="552" y2="200" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch6-arr)" />
        </svg>
      </Diagram>

      <h2>6.2 线上事件契约：只发增量，如何做到刷新不丢消息？</h2>
      <p>
        在早期设计里，每次流式吐字（<code>message_update</code>）如果都把完整的“截至目前的消息快照”发给浏览器，一条几千字的长回复光是重复 JSON 就能传出几十 MB。于是 <code>docs/event-contract.md</code> 明确规定：<code>message_update</code> <strong>只传增量 delta</strong>（例如 <code>{`{"type":"text_delta","contentIndex":0,"delta":"你好"}`}</code>），再由服务端（<code>server/session.go</code>）包上一层带单调序号和时间戳的外壳 <code>Envelope</code>：
      </p>
      <CodeBlock
        title="SSE 线上传输的 Envelope 格式"
        code={`id: 3f9a01c2-12
data: {"id":12,"at":1763000000084,"event":{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"goPi"}}}`}
      />

      <p>
        这就引出一个经典问题：<strong>只发增量后，浏览器刷新或断线重连怎么办？</strong> goPi 的 <code>server/</code> 用两招完美解决：
      </p>
      <ol>
        <li>
          <strong>同一次启动内的断线 / 刷新</strong>：每个会话在内存里保留有序事件日志（每条从 1 编号），SSE 的 <code>id:</code> 写成 <code>&lt;epoch&gt;-&lt;编号&gt;</code>。浏览器原生 <code>EventSource</code> 重连时会自动携带 <code>Last-Event-ID</code>，服务器从下一个序号开始补发，一个增量都不会少！另外，为了防止卡住的标签页拖垮 Agent，每个订阅者给一个长度 1024 的带缓冲 channel（<code>subscriberBuffer = 1024</code>），满了直接踢掉慢订阅者让它自动重连补齐。
        </li>
        <li>
          <strong>服务重启后的打开</strong>：内存事件日志从 1 重新编号，重启前留下的旧 <code>Last-Event-ID</code> 里的 <code>epoch</code> 会对不上。服务器一发现 <code>epoch</code> 不匹配，就从第 1 个事件重新下发——对于磁盘恢复的会话，第 1 个事件永远是 <strong><code>session_loaded</code></strong>（带着从 JSONL 树还原好的完整消息快照），之后的增量照常推送。
        </li>
      </ol>

      <h2>
        6.3 本地 Web 服务的三道安全防线（<code>server/security.go</code>）
      </h2>
      <p>
        因为 goPi 内置了能读写文件、执行任意终端命令的 <code>bash</code> 工具，一个跑在本机的 Web API 如果不做好防护，你随便点开一个恶意网页就能通过浏览器把你的电脑控制了。所以 <code>server/security.go</code> 加了三道强制防线：
      </p>
      <ul>
        <li>
          <strong>只绑定回环地址</strong>：强制监听 <code>127.0.0.1</code> / <code>localhost</code> / <code>::1</code>，拒绝外部机器连接。
        </li>
        <li>
          <strong>
            校验 <code>Host</code> 防 DNS Rebinding
          </strong>
          ：恶意网站把自己的域名解析到 <code>127.0.0.1</code> 时，浏览器携带的 <code>Host</code> 头仍是恶意域名，服务端直接拒绝。
        </li>
        <li>
          <strong>
            校验 <code>Origin</code> + 随机启动 Token
          </strong>
          ：启动时生成随机密码，用户通过终端打印的一次性 URL <code>/api/auth?token=...</code> 换取 <code>HttpOnly; SameSite=Strict</code> Cookie（这样不能自定义请求头的 <code>EventSource</code> 也能安全认证），同时拒绝非本源页面的跨域请求。
        </li>
      </ul>

      <h2>
        6.4 前端核心思想：<code>UI = reduce(events)</code>
      </h2>
      <p>
        打开前端最关键的文件 <code>web/src/state/reducer.ts</code>，你会发现整个 Web 界面的状态管理就围绕一个纯函数 <code>reduce(state, envelope)</code> 展开：
      </p>

      <Diagram caption="图 6-2：Go 后端生成的 9 个 golden JSONL 文件，直接充当前端 Vitest 的输入数据集，前后端契约永远不会漂移。">
        <svg viewBox="0 0 820 220" role="img" aria-label="UI = reduce(events) 跨语言契约闭环">
          <defs>
            <marker id="ch6-uarr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="16" width="780" height="188" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="42" y="64" width="160" height="86" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="122" y="93" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            Agent + Runtime
          </text>
          <text x="122" y="113" textAnchor="middle" fill="var(--muted)" fontSize="11">
            独立 goroutine 运行
          </text>
          <text x="122" y="131" textAnchor="middle" fill="var(--muted)" fontSize="11">
            关闭页面也不会中断
          </text>

          <rect x="242" y="64" width="166" height="86" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="325" y="93" textAnchor="middle" fill="var(--accent)" fontSize="12" fontWeight="700">
            SSE Envelope 流
          </text>
          <text x="325" y="113" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            按动画帧 (rAF) 合并批量
          </text>
          <text x="325" y="131" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            按 Envelope.ID 去重幂等
          </text>

          <rect x="448" y="64" width="168" height="86" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="532" y="93" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            reduce(view, env)
          </text>
          <text x="532" y="113" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            不可变纯函数算出 SessionView
          </text>
          <text x="532" y="131" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            React 只重绘变化的消息行
          </text>

          <rect x="656" y="64" width="124" height="86" rx="8" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="718" y="93" textAnchor="middle" fill="var(--purple)" fontSize="12" fontWeight="700">
            Golden 双向验证
          </text>
          <text x="718" y="113" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            Go 产出 testdata
          </text>
          <text x="718" y="131" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            Vitest 直接回放测试
          </text>

          <line x1="202" y1="107" x2="240" y2="107" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch6-uarr)" />
          <line x1="408" y1="107" x2="446" y2="107" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch6-uarr)" />
          <line x1="616" y1="107" x2="654" y2="107" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch6-uarr)" />
        </svg>
      </Diagram>

      <p>
        因为 <code>reduce</code> 是幂等、纯函数、且输入是标准 JSONL：
      </p>
      <ul>
        <li>
          同一批重放事件就算重复到达（<code>env.id &lt;= s.lastEventId</code>），也会安全跳过；
        </li>
        <li>
          前端从不需要发额外的 HTTP 请求轮询“当前哪些工具正在运行、耗时多少”，所有展示（消息流、工具状态、审批卡片、用时、队列提示）全是从事件里算出来的；
        </li>
        <li>
          甚至 Go 后端和 TypeScript 前端的集成测试也靠 <code>protocol/testdata/*.jsonl</code> 联通：Go 这边一改事件格式，<code>go test ./protocol</code> 和 <code>npm --prefix web test</code> 都能立刻捕获不一致。
        </li>
      </ul>

      <h2>6.5 动手验证</h2>
      <CodeBlock
        title="用命令行事件检查器与前端 Vitest 验证同一份契约"
        code={`# 1. 运行协议契约测试与黄金样例校验
go test ./protocol ./server -v

# 2. 用前端 Vitest 直接回放 Go 生成的所有 protocol/testdata/*.jsonl
npm --prefix web test

# 3. 检查 agent 包绝对没有引入 net/http
go test ./agent -run TestNoHTTPDependency -v`}
      />

      <h2>6.6 自测题与下一步学习路线</h2>
      <QuizList
        items={[
          {
            question: "1. 如果一个浏览器标签页网络极慢，导致服务端给它准备的 SSE 通道（容量 1024）写满了，服务端应该丢弃部分 delta 还是断开这个连接？为什么？",
            answer: (
              <>
                应该<strong>直接断开连接</strong>，绝对不能丢弃其中几个 delta 事件。因为前端靠增量拼出完整回复，漏掉一个中间的 <code>text_delta</code> 或 <code>toolcall_delta</code> 会导致界面内容残缺且无法察觉；断开之后 <code>EventSource</code> 会带着 <code>Last-Event-ID</code> 自动重连，从内存事件日志把漏掉的事件完整补回来。
              </>
            ),
          },
          {
            question: (
              <>
                2. 为什么 SSE 的事件 <code>id:</code> 要写成 <code>&lt;epoch&gt;-&lt;n&gt;</code>，而不能只写数字 <code>&lt;n&gt;</code>？
              </>
            ),
            answer: (
              <>
                因为内存事件日志在服务重启后会从 1 重新编号。如果只写数字，重启前收到过第 500 条事件的浏览器带着 <code>Last-Event-ID: 500</code> 重连时，新进程会误以为客户端前 500 条都不缺而漏发 <code>session_loaded</code> 快照；加上启动随机 <code>epoch</code> 后，只要对不上就立刻从第 1 条补发。
              </>
            ),
          },
        ]}
      />

      <Callout variant="ok" title="恭喜通关 6 章！接下来去哪里？">
        <ul>
          <li>
            想按课程逐行精读 goPi 核心 Go 源码：前往{" "}
            <a
              href="/lessons"
              onClick={(e) => {
                e.preventDefault();
                onNavigate("lessons");
              }}
            >
              Go 源码带读（Lessons 15 课路线）
            </a>{" "}
            或直接阅读{" "}
            <a
              href="/lessons/01"
              onClick={(e) => {
                e.preventDefault();
                onNavigate("lesson01");
              }}
            >
              第 1 课：全景与包分层
            </a>
          </li>
          <li>
            想查阅线上事件契约全部 30 条规则：前往 <code>docs/event-contract.md</code>
          </li>
          <li>
            想了解各个踩坑与设计取舍背后的完整沉淀：前往 <code>awesome-learning/README.md</code>
          </li>
        </ul>
      </Callout>

      <ChapterFooter
        pageId="ch06"
        isCompleted={isCompleted}
        onToggleComplete={onToggleComplete}
        onNavigate={onNavigate}
        prev={{ page: "ch05", dir: "← 上一章", title: "第 5 章：长任务与人机协作" }}
        next={{ page: "lessons", dir: "继续进阶 →", title: "Go 源码带读（Lessons）" }}
      />
    </>
  );
}
