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

export function Chapter3({ isCompleted, onToggleComplete, onNavigate }: ChapterProps) {
  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">CHAPTER 03 · 手脚与刹车</span>
        <h1>给模型装上手脚：工具系统与安全边界</h1>
        <p className="chapter-lead">
          为什么有的 Agent 读个大日志就爆上下文、并发改同一个文件互相覆盖、或者执行个 <code>bash</code> 却刹不住车？本章看 <code>tools/</code> 和审批机制是怎么把“大模型意图”安全地变成“本机操作”的。
        </p>
        <div className="meta-row">
          <span>预计阅读：16 分钟</span>
          <span>
            核心源码：<code>tools/</code> · <code>coding/coding.go</code> · <code>protocol/runtime.go</code>
          </span>
        </div>
      </div>

      <h2>
        3.1 工具定义也是提示词，<code>Content</code> 与 <code>Details</code> 必须分离
      </h2>
      <p>
        在 <code>agent/types.go</code> 中，一个工具（<code>agent.Tool</code>）既包含发给模型看的描述和参数 JSON Schema（<code>ai.Tool</code>），也包含本地执行的回调函数（<code>Execute</code>）。而它返回的 <code>ToolResult</code> 有四个字段，其中最关键的设计是<strong>双通道输出</strong>：
      </p>

      <Diagram caption="图 3-1：给模型看的（Content）和给人看的（Details）必须分家。">
        <svg viewBox="0 0 820 270" role="img" aria-label="ToolResult 双通道分离与截断图">
          <defs>
            <marker id="ch3-arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="16" width="780" height="238" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="44" y="92" width="176" height="84" rx="10" fill="var(--bg-elev)" stroke="var(--accent-border)" strokeWidth="1.5" />
          <text x="132" y="120" textAnchor="middle" fill="var(--accent)" fontSize="13" fontWeight="700">
            Tool.Execute()
          </text>
          <text x="132" y="142" textAnchor="middle" fill="var(--muted)" fontSize="12">
            返回 ToolResult
          </text>
          <text x="132" y="160" textAnchor="middle" fill="var(--muted)" fontSize="11">
            read / edit / bash ...
          </text>

          <rect x="296" y="42" width="234" height="82" rx="10" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="413" y="68" textAnchor="middle" fill="var(--ok)" fontSize="13" fontWeight="700">
            Content ([]ai.Content)
          </text>
          <text x="413" y="88" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            给大模型看（写入会话上下文）
          </text>
          <text x="413" y="106" textAnchor="middle" fill="var(--muted)" fontSize="11">
            经截断上限：2000 行 / 50 KB
          </text>

          <rect x="296" y="148" width="234" height="82" rx="10" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="413" y="174" textAnchor="middle" fill="var(--purple)" fontSize="13" fontWeight="700">
            Details (any)
          </text>
          <text x="413" y="194" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            只给 UI 界面和事件日志，不发给模型
          </text>
          <text x="413" y="212" textAnchor="middle" fill="var(--muted)" fontSize="11">
            Myers Diff · FullOutputPath · 截断详情
          </text>

          <rect x="598" y="42" width="180" height="82" rx="10" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="688" y="76" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            下一轮 HTTP 请求体
          </text>
          <text x="688" y="96" textAnchor="middle" fill="var(--muted)" fontSize="11">
            精简、可执行下一步线索
          </text>

          <rect x="598" y="148" width="180" height="82" rx="10" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="688" y="182" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            Web UI 卡片 &amp; 右栏改动页
          </text>
          <text x="688" y="202" textAnchor="middle" fill="var(--muted)" fontSize="11">
            渲染红绿 Diff 行号、+N −M
          </text>

          <line x1="220" y1="120" x2="294" y2="83" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-arr)" />
          <line x1="220" y1="148" x2="294" y2="189" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-arr)" />
          <line x1="530" y1="83" x2="596" y2="83" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-arr)" />
          <line x1="530" y1="189" x2="596" y2="189" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-arr)" />
        </svg>
      </Diagram>

      <p>
        举个直观的例子：调用 <code>edit</code> 修改文件后，模型只需要知道一句简洁的确认（如 <code>"Successfully replaced text in foo.go."</code>），省出大量 Token；而人类用户在浏览器里需要看带行号和加减标记的完整 Diff——于是 Diff 放在 <code>Details</code> 里，只在事件流和前端出现，绝不白白占用下一轮给模型的输入上下文。
      </p>

      <p>
        另外，goPi 默认启用 4 个核心工具（<code>read</code>、<code>bash</code>/<code>powershell</code>、<code>edit</code>、<code>write</code>），还可以通过 <code>-tools read,bash,edit,write,grep,find,ls</code> 启用只读搜索工具 <code>grep</code>、<code>find</code>、<code>ls</code>（与 pi 一致，goPi 自己遍历执行环境实现匹配并支持 <code>.gitignore</code>，无需依赖外部 ripgrep/fd）。
      </p>

      <h2>
        3.2 为什么一定要做输出截断（<code>tools/truncate.go</code>）？
      </h2>
      <p>
        如果没有截断，模型一旦 <code>read</code> 一个 10MB 的日志或跑一次 <code>npm install</code>，十几万行废话瞬间就把上下文窗口塞爆，后续请求要么花冤枉钱，要么直接报错。goPi 移植了 pi 的双上限截断策略（<code>DefaultMaxLines = 2000</code>，<code>DefaultMaxBytes = 50 * 1024</code> 即 50KB，先撞到哪个上限就按哪个截断）：
      </p>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>截断方向</th>
              <th>适用工具</th>
              <th>为什么这样截？</th>
              <th>给模型的“下一步提示”</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>
                <code>TruncateHead</code>
                <br />
                （保留开头）
              </td>
              <td>
                <code>read</code>
              </td>
              <td>读源码或文件通常从头看起，遇到单行超 50KB 的压缩 JS 不硬切半行。</td>
              <td>
                在末尾明确告诉模型：<code>Use offset=N to continue</code>（直接给出可用行号）。
              </td>
            </tr>
            <tr>
              <td>
                <code>TruncateTail</code>
                <br />
                （保留结尾）
              </td>
              <td>
                <code>bash</code> / <code>powershell</code>
              </td>
              <td>编译报错、测试摘要和退出原因几乎都在终端输出的最后几十行。</td>
              <td>
                把完整输出写进临时文件（路径放进 <code>BashDetails.FullOutputPath</code> 和提示文本），模型真想查前文可以自己用 <code>read</code> 去看。
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p>
        同时，<code>bash</code> 流式输出给界面时还有节流阀 <code>bashUpdateThrottle = 100 * time.Millisecond</code>（<code>tools/bash.go</code>）：命令每秒可能吐出上千行，每行都发 SSE 事件会把界面和内存事件日志淹没，每 100ms 推一次累积切片就足够丝滑。
      </p>

      <h2>
        3.3 文件编辑的细节与按文件排队（<code>mutation_queue.go</code>）
      </h2>
      <p>
        第 2 章提到，一条回复里的多个工具调用默认是<strong>并行执行</strong>的。试想：如果模型在同一个回复里对 <code>main.go</code> 发起了两处 <code>edit</code> 调用，两个 goroutine 同时“读文件 → 替换字符串 → 写回”，后写完的就会把先写完的修改悄悄覆盖掉！
      </p>
      <p>
        goPi 在 <code>tools/mutation_queue.go</code> 里用极简的 <code>withFileMutationQueue</code> 解决了这个问题：按规范化后的绝对路径（Windows 下统一转成小写）分配一把互斥锁 <code>*sync.Mutex</code>，用引用计数在无等待操作时自动清理。于是<strong>同一个文件的写/改操作严格排队，不同文件之间依然完全并发</strong>。
      </p>
      <p>
        此外，<code>tools/edit.go</code> 还会剥离 UTF-8 BOM、统一成 LF 做精确匹配与宽松匹配（忽略尾随空格和 Unicode 引号差异等），算好 Myers Diff 后再恢复原文件的 CRLF 换行风格和 BOM 写回磁盘——这是 Windows 编码工具最容易踩坑的细节之一。
      </p>

      <h2>
        3.4 抽象执行环境 <code>tools/env.Env</code>：让测试脱离真实磁盘
      </h2>
      <p>
        所有工具（<code>read</code>、<code>write</code>、<code>edit</code>、<code>grep</code>、<code>find</code>、<code>ls</code>、<code>bash</code>）都不直接调用 Go 标准库的 <code>os.ReadFile</code>，而是通过接口 <code>env.Env</code>（<code>tools/env/env.go</code>）：
      </p>
      <ul>
        <li>
          真实运行时传入 <code>env.NewLocal(cwd)</code> 操作宿主机磁盘与子进程；
        </li>
        <li>
          写单元测试时传入 <code>env.NewMemory(...)</code>，在内存中模拟整个目录树和文件读写，测试毫秒级完成、零残留、可跨平台复现 CRLF / 权限等边界条件。
        </li>
      </ul>

      <h2>3.5 安全防线：审批门控与全链路中断</h2>
      <p>一个拥有 <code>bash</code> 权限的 Coding Agent 如果没有“刹车”，后果不堪设想。goPi 在安全上设了两层防线：</p>

      <Diagram caption="图 3-2：审批逻辑从 agent 剥离到运行时的 ApprovalGate，CLI 和 Web 共用同一套决策状态机。">
        <svg viewBox="0 0 820 270" role="img" aria-label="ApprovalGate 审批门控流程与进程树取消">
          <defs>
            <marker id="ch3-sarr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="18" width="780" height="234" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="40" y="94" width="142" height="62" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="111" y="120" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            prepareToolCall
          </text>
          <text x="111" y="139" textAnchor="middle" fill="var(--muted)" fontSize="11">
            调 RunIO.Approve
          </text>

          <rect x="218" y="94" width="170" height="62" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="303" y="120" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            coding.NeedsApproval
          </text>
          <text x="303" y="139" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            只读免审 · 写/改/执行必问
          </text>

          <rect x="430" y="38" width="166" height="58" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="513" y="63" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            read / grep / find / ls
          </text>
          <text x="513" y="81" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            直接放行（或已选“总是允许”）
          </text>

          <rect x="430" y="138" width="166" height="84" rx="8" fill="var(--bg-elev)" stroke="var(--accent-border)" />
          <text x="513" y="162" textAnchor="middle" fill="var(--accent)" fontSize="12" fontWeight="700">
            ApprovalGate.Check
          </text>
          <text x="513" y="181" textAnchor="middle" fill="var(--muted)" fontSize="11">
            发 tool_approval_request
          </text>
          <text x="513" y="199" textAnchor="middle" fill="var(--muted)" fontSize="11">
            阻塞等 CLI 输入 / HTTP POST
          </text>

          <rect x="634" y="94" width="146" height="84" rx="8" fill="var(--err-soft)" stroke="var(--err-border)" />
          <text x="707" y="118" textAnchor="middle" fill="var(--err)" fontSize="12" fontWeight="700">
            四种决定 + 取消
          </text>
          <text x="707" y="136" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            once · always · deny
          </text>
          <text x="707" y="153" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            aborted (ctx 取消)
          </text>
          <text x="707" y="169" textAnchor="middle" fill="var(--muted)" fontSize="10">
            JobObject / Setpgid 杀进程树
          </text>

          <line x1="182" y1="125" x2="216" y2="125" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-sarr)" />
          <line x1="388" y1="110" x2="428" y2="67" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-sarr)" />
          <line x1="388" y1="140" x2="428" y2="178" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-sarr)" />
          <line x1="596" y1="180" x2="632" y2="145" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch3-sarr)" />
        </svg>
      </Diagram>

      <ul>
        <li>
          <strong>分权审批（<code>coding.NeedsApproval</code> + <code>protocol.ApprovalGate</code>）</strong>：<code>read</code> / <code>grep</code> / <code>find</code> / <code>ls</code> 免审批；<code>write</code> / <code>edit</code> / <code>bash</code> 执行前阻塞在 <code>RunIO.Approve</code>。用户可以选择 <code>once</code>（允许这一次）、<code>always</code>（本会话内该工具不再弹窗，记在门控内存中）、<code>deny</code>（拒绝，并把拒绝原因作为错误工具结果喂给模型）。
        </li>
        <li>
          <strong>全链路取消与杀进程树（<code>tools/shell</code>）</strong>：当用户点击“停止”或按 Esc 时，<code>ctx</code> 一旦被取消，信号从 HTTP 处理层穿透到 <code>agent</code> 再到工具子进程。在 Windows 上如果只杀父进程 <code>bash.exe</code>，里面的子进程（比如 <code>go test</code> 或启动的测试服务）会变成孤儿进程继续锁住文件，所以 <code>tools/shell</code> 在 Windows 使用 <strong>Job Object</strong>、在 Unix 使用 <strong><code>Setpgid</code></strong>，一口气清理整棵进程树。
        </li>
      </ul>

      <h2>3.6 动手验证</h2>
      <CodeBlock
        title="测试工具截断、Diff 与进程树清理"
        code={`# 跑 tools 全包及子包（diff / env / shell）测试，全部在内存环境或隔离临时目录执行
go test ./tools/... -v`}
      />

      <h2>3.7 自测题</h2>
      <QuizList
        items={[
          {
            question: (
              <>
                1. 为什么 <code>read</code> 用 <code>TruncateHead</code>（保留开头），而 <code>bash</code> 用 <code>TruncateTail</code>（保留结尾）？
              </>
            ),
            answer: (
              <>
                读文件通常需要看文件头部的包声明、导入和主结构，超长时通过 <code>offset=N</code> 继续翻页；而命令输出里最关键的错误信息、堆栈跟踪和最终汇总往往打印在结尾，保留尾部才能让模型第一时间看到失败原因。
              </>
            ),
          },
          {
            question: (
              <>
                2. 如果用户把两个本来互不相关的 <code>edit</code> 放在同一轮执行，为什么不会有并发写冲突，也不会拖慢修改不同文件的速度？
              </>
            ),
            answer: (
              <>
                因为 <code>tools/mutation_queue.go</code> 的 <code>withFileMutationQueue</code> 按规范化后的文件路径分配独立互斥锁：指向同一文件的操作串行排队，指向不同文件的操作各自拿不同路径的锁，依然并行执行。
              </>
            ),
          },
        ]}
      />

      <ChapterFooter
        pageId="ch03"
        isCompleted={isCompleted}
        onToggleComplete={onToggleComplete}
        onNavigate={onNavigate}
        prev={{ page: "ch02", dir: "← 上一章", title: "第 2 章：核心引擎：Agent Loop" }}
        next={{ page: "ch04", dir: "下一章 →", title: "第 4 章：Context Engineering" }}
      />
    </>
  );
}
