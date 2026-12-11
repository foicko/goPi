import { Callout } from "../components/Callout";
import { ChapterFooter } from "../components/ChapterFooter";
import { CodeBlock } from "../components/CodeBlock";
import { Diagram } from "../components/Diagram";
import { QuizList } from "../components/QuizList";
import type { PageId } from "../data/chapters";

interface LessonProps {
  isCompleted: boolean;
  onToggleComplete: (id: PageId) => void;
  onNavigate: (page: PageId, hash?: string) => void;
}

export function Lesson1({ isCompleted, onToggleComplete, onNavigate }: LessonProps) {
  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">LESSON 01 · 源码带读</span>
        <h1>第 1 课：全景：Harness 核心结构、一条消息的调用链与分层设计动机</h1>
        <p className="chapter-lead">
          先不急着一头扎进某一行 Go 代码。本课先从全局看清 goPi 的 <strong>Agent Harness 四层核心结构</strong>与<strong>一条消息的完整调用链</strong>，再讲清楚为什么要这样分层、为什么要有这些边界，最后沿调用链逐一精读对应的核心源码。
        </p>
        <div className="meta-row">
          <span>更新日期：2026-11-24（重写）</span>
          <span>
            对应文档：<code>lessons/gopi-tour/lesson1-overview.md</code>
          </span>
        </div>
      </div>

      <h2>1. 这一部分的结构与调用链</h2>
      <p>
        把 goPi 的 <strong>Agent Harness 核心</strong>看成一台四层机器：越往下越靠近无状态的模型协议和基础契约，越往上越靠近长任务编排（会话树、压缩、重试、Skills、工具）。CLI、Web 服务或测试脚本只是在最外面调用它的壳，本系列不展开它们的内部细节。
      </p>

      <h3>1.1 四层包结构：依赖只朝下</h3>
      <Diagram caption="图 L1-1：goPi Harness 核心四层包分层。每一层只 import 它下面的层，依赖严格单向朝下。">
        <svg viewBox="0 0 680 396" role="img" aria-label="goPi Harness 核心包分层">
          <defs>
            <marker id="l1-pkg-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M2 1L8 5L2 9" fill="none" stroke="var(--muted)" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
            </marker>
          </defs>
          <rect x="8" y="8" width="664" height="380" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <text x="34" y="64" fill="var(--muted)" fontSize="12" dominantBaseline="central">外部调用方</text>
          <text x="34" y="148" fill="var(--muted)" fontSize="12" dominantBaseline="central">编排与能力</text>
          <text x="34" y="232" fill="var(--muted)" fontSize="12" dominantBaseline="central">核心引擎</text>
          <text x="34" y="316" fill="var(--muted)" fontSize="12" dominantBaseline="central">契约与协议</text>
          <line x1="125" y1="46" x2="125" y2="342" stroke="var(--muted)" strokeWidth="1.5" markerEnd="url(#l1-pkg-arrow)" />

          <rect x="150" y="36" width="490" height="56" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="395" y="55" textAnchor="middle" dominantBaseline="central" fill="var(--text)" fontSize="14" fontWeight="700">任意前端 / 测试脚本（CLI · Web · 集成测试）</text>
          <text x="395" y="75" textAnchor="middle" dominantBaseline="central" fill="var(--muted)" fontSize="12">只通过 protocol.Runner 接口驱动核心，具体实现不在本系列范围内</text>

          <rect x="150" y="120" width="150" height="56" rx="8" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="225" y="139" textAnchor="middle" dominantBaseline="central" fill="var(--purple)" fontSize="14" fontWeight="700">coding</text>
          <text x="225" y="159" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">AgentSession、Skills、压缩</text>

          <rect x="320" y="120" width="150" height="56" rx="8" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="395" y="139" textAnchor="middle" dominantBaseline="central" fill="var(--purple)" fontSize="14" fontWeight="700">session</text>
          <text x="395" y="159" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">只追加 JSONL v3 会话树</text>

          <rect x="490" y="120" width="150" height="56" rx="8" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="565" y="139" textAnchor="middle" dominantBaseline="central" fill="var(--purple)" fontSize="14" fontWeight="700">tools</text>
          <text x="565" y="159" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">读写改搜、bash、env.Env</text>

          <rect x="150" y="204" width="490" height="56" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" strokeWidth="1.5" />
          <text x="395" y="223" textAnchor="middle" dominantBaseline="central" fill="var(--accent)" fontSize="14" fontWeight="700">agent</text>
          <text x="395" y="243" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">Agent 状态机 + runLoop 两层循环（零 net/http、零文件 IO）</text>

          <rect x="150" y="288" width="150" height="56" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="225" y="307" textAnchor="middle" dominantBaseline="central" fill="var(--ok)" fontSize="14" fontWeight="700">protocol</text>
          <text x="225" y="327" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">Runner、RunIO、ApprovalGate</text>

          <rect x="320" y="288" width="150" height="56" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="395" y="307" textAnchor="middle" dominantBaseline="central" fill="var(--ok)" fontSize="14" fontWeight="700">ai</text>
          <text x="395" y="327" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">消息、EventStream、Transform</text>

          <rect x="490" y="288" width="150" height="56" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="565" y="307" textAnchor="middle" dominantBaseline="central" fill="var(--ok)" fontSize="14" fontWeight="700">ai/providers/*</text>
          <text x="565" y="327" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">Anthropic / OpenAI / Faux</text>
        </svg>
      </Diagram>

      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>层</th>
              <th>包</th>
              <th>它负责什么，又刻意不知道什么</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>外部调用方</td>
              <td>CLI / Web / 测试（本系列不展开）</td>
              <td>只认识 <code>protocol.Runner</code> 接口，把用户输入喂进来、把事件和审批接出去</td>
            </tr>
            <tr>
              <td>编排与能力层</td>
              <td><code>coding</code>、<code>session</code>、<code>tools</code></td>
              <td>把通用循环变成 Coding Harness：<code>AgentSession</code>（会话持久化、自动重试、自动压缩、Skills/模板展开）、JSONL v3 会话树、工具实现与 <code>env.Env</code> 抽象</td>
            </tr>
            <tr>
              <td>核心引擎层</td>
              <td><code>agent</code></td>
              <td><code>Agent</code> 状态机 + <code>runLoop</code> 两层循环 + 工具执行链；<strong>只 import <code>ai</code> 和 <code>protocol</code></strong>，不知道有文件、有会话文件、有 HTTP 服务</td>
            </tr>
            <tr>
              <td>契约与协议层</td>
              <td><code>protocol</code>、<code>ai</code>、<code>ai/providers/*</code></td>
              <td>对外统一契约（<code>Runner</code> / <code>RunIO</code>）、统一消息与 <code>EventStream</code>、历史清洗 <code>TransformMessages</code>，以及具体模型客户端</td>
            </tr>
          </tbody>
        </table>
      </div>

      <h3>1.2 一条消息穿过核心的调用链</h3>
      <Diagram caption="图 L1-2：一条消息进入 Harness 后的正向调用链，以及 Emit / Approve / ctx 三条穿透通道。">
        <svg viewBox="0 0 680 540" role="img" aria-label="一条消息穿过 Harness 核心的调用链">
          <defs>
            <marker id="l1-flow-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M2 1L8 5L2 9" fill="none" stroke="var(--accent)" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
            </marker>
          </defs>
          <rect x="8" y="8" width="664" height="524" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="190" y="32" width="300" height="56" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" strokeWidth="1.5" />
          <text x="340" y="51" textAnchor="middle" dominantBaseline="central" fill="var(--text)" fontSize="14" fontWeight="700">调用方：runner.Run(ctx, req, io)</text>
          <text x="340" y="71" textAnchor="middle" dominantBaseline="central" fill="var(--muted)" fontSize="12">protocol.Runner（传进 Prompt、ctx、Emit/Approve）</text>

          <line x1="340" y1="88" x2="340" y2="112" stroke="var(--accent)" strokeWidth="1.5" markerEnd="url(#l1-flow-arrow)" />
          <rect x="190" y="114" width="300" height="64" rx="8" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="340" y="135" textAnchor="middle" dominantBaseline="central" fill="var(--purple)" fontSize="14" fontWeight="700">coding.AgentSession.Run</text>
          <text x="340" y="156" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">展开 /skill·图片 · 拦截落盘 · 前/后压缩与自动重试</text>

          <line x1="340" y1="178" x2="340" y2="202" stroke="var(--accent)" strokeWidth="1.5" markerEnd="url(#l1-flow-arrow)" />
          <rect x="190" y="204" width="300" height="64" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" strokeWidth="1.5" />
          <text x="340" y="225" textAnchor="middle" dominantBaseline="central" fill="var(--accent)" fontSize="14" fontWeight="700">agent.Agent.Run → runLoop</text>
          <text x="340" y="246" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">独占运行锁 · 两层循环（工具/插话 + 追加）</text>

          <line x1="340" y1="268" x2="340" y2="292" stroke="var(--accent)" strokeWidth="1.5" markerEnd="url(#l1-flow-arrow)" />
          <rect x="190" y="294" width="300" height="64" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="340" y="315" textAnchor="middle" dominantBaseline="central" fill="var(--accent)" fontSize="14" fontWeight="700">streamAssistantResponse / executeToolCalls</text>
          <text x="340" y="336" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">请求模型与调工具（tools/ + BeforeToolCall 审批）</text>

          <line x1="340" y1="358" x2="340" y2="382" stroke="var(--accent)" strokeWidth="1.5" markerEnd="url(#l1-flow-arrow)" />
          <rect x="190" y="384" width="300" height="60" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="340" y="405" textAnchor="middle" dominantBaseline="central" fill="var(--ok)" fontSize="14" fontWeight="700">ai.Registry.Stream</text>
          <text x="340" y="425" textAnchor="middle" dominantBaseline="central" fill="var(--text-secondary)" fontSize="12">按 Model.API 选 Anthropic / OpenAI / Faux</text>

          <line x1="340" y1="444" x2="340" y2="466" stroke="var(--accent)" strokeWidth="1.5" markerEnd="url(#l1-flow-arrow)" />
          <rect x="190" y="468" width="300" height="44" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="340" y="490" textAnchor="middle" dominantBaseline="central" fill="var(--ok)" fontSize="13" fontWeight="700">返回 *ai.EventStream（流式增量 + 最终消息）</text>

          <path d="M190 60 L118 60 L118 490 L186 490" fill="none" stroke="var(--err)" strokeWidth="1.5" strokeDasharray="5 3" markerEnd="url(#l1-flow-arrow)" />
          <text x="108" y="260" textAnchor="end" fill="var(--err)" fontSize="12" dominantBaseline="central">ctx 取消</text>
          <text x="108" y="280" textAnchor="end" fill="var(--muted)" fontSize="12" dominantBaseline="central">一路向下穿透</text>

          <path d="M490 490 L558 490 L558 60 L494 60" fill="none" stroke="var(--accent)" strokeWidth="1.5" strokeDasharray="5 3" markerEnd="url(#l1-flow-arrow)" />
          <text x="568" y="250" fill="var(--accent)" fontSize="12" dominantBaseline="central">RunIO.Emit</text>
          <text x="568" y="270" fill="var(--muted)" fontSize="12" dominantBaseline="central">事件原路送回</text>
          <text x="568" y="300" fill="var(--warn)" fontSize="12" dominantBaseline="central">RunIO.Approve</text>
          <text x="568" y="320" fill="var(--muted)" fontSize="12" dominantBaseline="central">向上询问审批</text>
        </svg>
      </Diagram>

      <ol>
        <li>
          <strong>契约入口</strong>：调用方调 <code>runner.Run(ctx, req, io)</code>（唯一入口 <code>protocol.Runner</code>）。
        </li>
        <li>
          <strong>工程外壳 <code>coding.AgentSession.Run</code></strong>：占位独占锁 → 补写上次未保存消息、记录模型变更 → <code>prepareUserMessage</code> 展开开头的 <code>/skill:name</code> / <code>/template args</code> 并缩放图片 → 装饰 <code>io.Emit</code> 拦截 <code>message_end</code> 落盘并订阅排队/重试事件 → <code>checkBeforePrompt</code> 发送前检查压缩阈值 → 调 <code>s.agent.Run</code> → 循环结束后走 <code>handlePostAgentRun</code>（自动重试、溢出压缩重跑、兜底补发晚到插话）。
        </li>
        <li>
          <strong>核心状态机 <code>agent.Agent.Run</code> → <code>runLoop</code></strong>：加运行锁、拷贝状态快照、把 <code>io.Approve</code> 接入 <code>BeforeToolCall</code> → 两层循环不断调 <code>streamAssistantResponse</code> 与 <code>executeToolCalls</code>（在 <code>tools/</code> 和 <code>env.Env</code> 中执行）。
        </li>
        <li>
          <strong>协议出口 <code>ai.Registry.Stream</code></strong>：根据 <code>Model.API</code> 路由到具体 <code>ai.Provider</code>，返回 <code>*ai.EventStream</code>。
        </li>
      </ol>

      <h2>2. 为什么这样设计？</h2>

      <h3>2.1 为什么依赖只能朝下，且 agent 绝不碰 net/http 和磁盘？</h3>
      <p>
        Agent 核心逻辑最容易在“网络断流、并发工具、审批中途取消、超长截断”这些边界出错。如果 <code>agent</code> 里直接耦合了 HTTP 句柄、终端输入或真实磁盘路径，就没法低成本、确定性地测试这些边界。
      </p>
      <p>
        goPi 的底线是：<strong><code>agent</code> 只依赖 <code>ai</code> 和 <code>protocol</code></strong>，文件操作经 <code>tools/env.Env</code> 注入（测试用内存盘 <code>env.Memory</code>），模型请求经 <code>ai.Provider</code> 注入（测试用假模型 <code>ai/providers/faux</code>），并用自动化测试 <code>TestNoHTTPDependency</code> 防止 <code>net/http</code> 被间接带入。
      </p>

      <h3>2.2 为什么用 protocol.Runner（Run(ctx, req, io)）做依赖倒置？</h3>
      <ul>
        <li>
          调用方不必知道内部包了几层（<code>AgentSession</code> 包 <code>Agent</code>），只传三个正交参数：<code>req</code> 决定跑什么，<code>ctx</code> 决定何时停，<code>io</code> 决定事件往哪发以及审批问谁。
        </li>
        <li>
          <strong><code>Runner.Run</code> 返回值 <code>error</code> 的语义刻意收窄</strong>：只在“根本没能开始”（如已在运行、参数为空、缺配置）时返回 <code>error</code>（此时不发任何事件）；而模型报错、用户中断都是会话里的正常产物（<code>StopReason</code> 为 <code>error</code> / <code>aborted</code>），照常走完事件流。
        </li>
      </ul>

      <h3>2.3 为什么要把 agent.Agent 和 coding.AgentSession 拆成两层？</h3>
      <ul>
        <li>
          <strong><code>agent.Agent</code> 是通用循环引擎</strong>：只管单次运行锁、内存消息切片、<code>runLoop</code>（模型 ↔ 工具 ↔ 通用队列），不知道 JSONL、Skills、429 重试或压缩。
        </li>
        <li>
          <strong><code>coding.AgentSession</code> 是编码长任务外壳</strong>：在外面叠加上 <code>message_end</code> 落盘、429/529 自动重试、阈值/溢出压缩、Skills 与模板展开、编码审批策略。两层职责正交，核心循环才能保持几百行的极简清晰。
        </li>
      </ul>

      <h3>2.4 为什么 ai.Provider.Stream 约定“永不返回 nil，错误也装进 EventStream”？</h3>
      <p>
        如果“找不到协议”返回 <code>nil, err</code>，而“流到一半断网”在流里发 <code>EventError</code>，上层 <code>streamAssistantResponse</code> 就得写两套错误处理逻辑。统一约定通过 <code>ErrorStream</code> 返回一条只含错误事件和 <code>StopReasonError</code> 消息的流，让消费端永远只有一条统一路径。
      </p>

      <h2>3. 逐一介绍源码</h2>
      <p>建立完心智图后，我们按调用链从上到下精读下面 5 处核心源码。</p>

      <Callout variant="info" title="本课阅读清单">
        <ul>
          <li><code>protocol/protocol.go</code>：<code>RunRequest</code>、<code>RunIO</code>、<code>Runner</code></li>
          <li><code>coding/agent_session.go</code>：<code>Run</code></li>
          <li><code>agent/agent.go</code>：<code>Run</code>、<code>runPromptMessages</code></li>
          <li><code>ai/retry.go</code> 的 <code>Header</code> 与 <code>agent/deps_test.go</code> 的 <code>TestNoHTTPDependency</code></li>
          <li><code>ai/provider.go</code>：<code>Provider</code>、<code>Registry.Stream</code>、<code>ErrorStream</code></li>
        </ul>
      </Callout>

      <h3>3.1 契约边界：protocol.Runner、RunRequest 与 RunIO</h3>
      <CodeBlock
        title="protocol/protocol.go"
        code={`type RunRequest struct {
	Prompt *ai.UserMessage
}

type RunIO struct {
	Emit    func(event any)
	Approve ApproveFunc
}

type Runner interface {
	Run(ctx context.Context, req RunRequest, io RunIO) error
}`}
      />
      <ul>
        <li>
          <code>RunRequest</code> 只传本次新发的 <code>Prompt</code>，历史由实现者自己维护，避免外部传入或篡改历史。
        </li>
        <li>
          <code>RunIO.Emit</code> 必须并发安全（并行工具会从多个 goroutine 同时发送事件）；<code>RunIO.Approve</code> 阻塞等待决定并在 <code>ctx</code> 取消时返回 <code>ctx.Err()</code>。
        </li>
        <li>
          <code>protocol</code> 还将 <code>Compactor</code>、<code>Brancher</code>、<code>Queuer</code>、<code>Forker</code> 拆成可选小接口，让主接口 <code>Runner</code> 保持极简。
        </li>
      </ul>

      <h3>3.2 长任务工程外壳：coding.AgentSession.Run</h3>
      <p>先看 <code>coding/agent_session.go</code> 中 <code>Run</code> 的前半段（防重入、补写、展开输入）：</p>
      <CodeBlock
        title="coding/agent_session.go · Run 前半段"
        code={`func (s *AgentSession) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if !s.begin() {
		return agent.ErrAlreadyRunning
	}
	defer s.end()
	s.mu.Lock()
	s.lastAssistant, s.persistErr = nil, nil
	s.mu.Unlock()
	for len(s.unsaved) > 0 {
		if _, err := s.session.AppendMessage(s.unsaved[0]); err != nil {
			return fmt.Errorf("上次的会话记录仍无法保存，请检查目录权限或重新打开会话：%w", err)
		}
		s.unsaved = s.unsaved[1:]
	}
	if err := s.recordSettings(); err != nil {
		return err
	}
	// 展开 /skill:名字 和 /模板名、缩放图片（pi 的 _preparePrompt）。会话文件里记的是展开之后的消息。
	if req.Prompt != nil {
		req.Prompt = s.prepareUserMessage(req.Prompt)
	}`}
      />
      <p>再看后半段（拦截 <code>message_end</code> 落盘、运行前检查、驱动 <code>agent</code> 与运行后自愈外层循环）：</p>
      <CodeBlock
        title="coding/agent_session.go · Run 后半段"
        code={`	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	output := io.Emit
	io.Emit = func(ev any) {
		if end, ok := ev.(agent.MessageEnd); ok {
			if s.persistErr != nil {
				s.unsaved = append(s.unsaved, end.Message)
			} else {
				if _, err := s.session.AppendMessage(end.Message); err != nil {
					s.persistErr = err
					s.unsaved = append(s.unsaved, end.Message)
					cancel()
				}
			}
		}
		if output != nil {
			output(ev)
		}
	}

	unsubscribe := s.agent.Subscribe(func(ev agent.Event) { s.handleEvent(ev, io) })
	defer unsubscribe()
	s.openQueue(io)
	defer s.closeQueue(ctx, true)

	// 发新消息之前先看一眼：上下文已经超过阈值的话，先压缩再发。
	s.checkBeforePrompt(ctx, io)

	if err := s.agent.Run(ctx, req, io); err != nil {
		return err
	}
	for {
		for s.handlePostAgentRun(ctx, io) {
			if err := s.agent.Continue(ctx, io); err != nil {
				return err
			}
		}
		if s.closeQueue(ctx, false) {
			break
		}
		if err := s.agent.Continue(ctx, io); err != nil {
			return err
		}
	}`}
      />
      <ul>
        <li>
          <strong>装饰 <code>io.Emit</code> 落盘</strong>：只在 <code>agent.MessageEnd</code> 时追加写 JSONL 文件；一旦写入失败就缓存到 <code>unsaved</code> 并 <code>cancel()</code> 中止后续生成。
        </li>
        <li>
          <strong><code>for</code> + <code>handlePostAgentRun</code> 外层循环</strong>：处理 429/529 自动重试与溢出压缩重跑，通过 <code>s.agent.Continue</code> 接着跑；最后由 <code>closeQueue(ctx, false)</code> 兜底检查在循环末尾晚到的插话消息。
        </li>
      </ul>

      <h3>3.3 核心状态机入口：agent.Agent.Run</h3>
      <CodeBlock
        title="agent/agent.go · Run & runPromptMessages"
        code={`func (a *Agent) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	if req.Prompt == nil {
		return errors.New("agent: RunRequest.Prompt is nil")
	}
	prompt := *req.Prompt // 复制，不改调用方的消息
	if prompt.Timestamp == 0 {
		prompt.Timestamp = time.Now().UnixMilli()
	}
	return a.runPromptMessages(ctx, io, []ai.Message{&prompt}, false)
}

func (a *Agent) runPromptMessages(ctx context.Context, io protocol.RunIO, msgs []ai.Message, skipInitialSteeringPoll bool) error {
	return a.runWithLifecycle(ctx, io, skipInitialSteeringPoll, func(ctx context.Context, c Context, cfg LoopConfig, emit EmitFunc) error {
		RunAgentLoop(ctx, msgs, c, cfg, emit)
		return nil
	})
}`}
      />
      <ul>
        <li>
          先值拷贝 <code>prompt := *req.Prompt</code>，保护调用方的原消息不被内部补时间戳改动。
        </li>
        <li>
          <code>runWithLifecycle</code> 负责抢占 <code>a.running</code> 锁、拷贝上下文、把 <code>io.Approve</code> 接入 <code>BeforeToolCall</code> 钩子并保证收尾复位状态，然后启动无状态的 <code>RunAgentLoop</code>。
        </li>
      </ul>

      <h3>3.4 守护分层边界：ai.Header 与 TestNoHTTPDependency</h3>
      <p>
        2026-11-18 曾发现 <code>ai/retry.go</code> 为了读 <code>Retry-After</code> 接收了 <code>http.Header</code>，导致 <code>net/http</code> 顺着 <code>agent → ai</code> 渗进核心。修法体现“接口由使用方定义”的 Go 哲学：
      </p>
      <CodeBlock
        title="ai/retry.go · 最小接口隔离 net/http"
        code={`type Header interface {
	Get(key string) string
}

func RetryAfterHeader(headers Header) time.Duration { ... }`}
      />
      <p>再用会失败的测试守住这条红线：</p>
      <CodeBlock
        title="agent/deps_test.go · TestNoHTTPDependency"
        code={`func TestNoHTTPDependency(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list 不可用：%v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if pkg == "net/http" || strings.HasPrefix(pkg, "net/http/") {
			t.Fatalf("agent 的依赖里出现了 %s；HTTP 只能出现在 ai/providers、server、cmd 里", pkg)
		}
	}
}`}
      />

      <h3>3.5 统一模型协议出口：ai.Provider、ai.Registry 与 ErrorStream</h3>
      <CodeBlock
        title="ai/provider.go · Registry.Stream"
        code={`type Provider interface {
	Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream
}

type Registry map[string]Provider

func (r Registry) Stream(ctx context.Context, model Model, conv Context, opts StreamOptions) *EventStream {
	p, ok := r[model.API]
	if !ok {
		// 即使配置错了也遵守 Provider 的约定：返回一个以 error 消息结束的流，而不是 nil 或 panic。
		return ErrorStream(ctx, model, fmt.Errorf("no provider registered for API %q", model.API))
	}
	return p.Stream(ctx, model, conv, opts)
}`}
      />
      <p>
        <code>Registry</code> 本身也是 <code>Provider</code>，按 <code>model.API</code> 路由到对应客户端（第 15 课切换协议的基础）；找不到时用 <code>ErrorStream</code> 产出一条带 <code>EventError</code> 与 <code>StopReasonError</code> 的流，履行“流永不为 <code>nil</code>”的契约。
      </p>

      <h2>4. 先跳过什么</h2>
      <ul>
        <li><code>ai</code> 密封接口与按 <code>type</code> / <code>role</code> 分派的 JSON 编解码（第 2 课）</li>
        <li><code>EventStream</code> 无缓冲通道 + <code>iter.Seq</code> 背压设计（第 3 课）</li>
        <li><code>runLoop</code> 两层循环与 <code>executeToolCalls</code> 工具执行链（第 6、7 课）</li>
        <li><code>AgentSession</code> 的队列同步、自动重试与压缩切点算法（第 8、13、14 课）</li>
      </ul>

      <h2>5. 自己跑一跑 &amp; 检验问题</h2>
      <CodeBlock
        title="离线验证分层红线与完整事件流"
        code={`# 1. 验证 agent 包绝对没有直接或间接引入 net/http
go test ./agent -run TestNoHTTPDependency -v

# 2. 免 Key 用假模型跑通整条 Harness 核心并检查 30 条事件契约
go run ./cmd/gopi -demo -json -yes -p "hi" | go run ./cmd/eventcheck`}
      />

      <QuizList
        items={[
          {
            question: "1. 为什么 agent.Agent 和 coding.AgentSession 要拆成两层，而不是直接把重试、压缩和 JSONL 写盘塞进 runLoop？",
            answer: (
              <>
                为了职责正交与保持核心引擎纯净：<code>agent.Agent</code> 只负责“请求模型 ↔ 执行工具 ↔ 通用排队”的循环状态机，不碰磁盘与长任务恢复逻辑；<code>coding.AgentSession</code> 作为编码外壳在外面叠加持久化、自动重试、压缩和 Skills 展开。两层分离后，<code>agent</code> 核心只有几百行且极易离线单测。
              </>
            ),
          },
          {
            question: "2. protocol.Runner.Run 返回的 error 和模型调用返回 529 / 用户点击中断有什么本质区别？分别体现在哪里？",
            answer: (
              <>
                <code>Runner.Run</code> 返回 <code>error</code> 只表示“根本没能启动”（如已在运行、Prompt 为空、缺少 key），此时不发任何事件。而模型返回 529 或用户取消 <code>ctx</code> 属于运行过程中的正常状态产物，<code>Run</code> 仍走完事件流（产出 <code>StopReason == "error" / "aborted"</code> 的 <code>AssistantMessage</code> 和 <code>turn_end</code> / <code>agent_end</code>），随后由 <code>AgentSession</code> 的外层循环决定是否重试或收尾。
              </>
            ),
          },
          {
            question: "3. 为什么 ai/retry.go 的 Header 接口要定义在 ai 包里而不是外部包里？ErrorStream 又帮上层省掉了什么麻烦？",
            answer: (
              <>
                Go 提倡“接口由使用方定义”：<code>ai</code> 只需按名字读取请求头，自己声明 <code>Header</code> 后，标准库 <code>http.Header</code> 自动满足它，而 <code>ai</code> 和 <code>agent</code> 完全不需要 import <code>net/http</code>。<code>ErrorStream</code> 则保证了 <code>Provider.Stream</code> 永不返回 <code>nil</code>，哪怕协议未注册也能用同一套读流逻辑收尾，不必在调用方写两套错误分支。
              </>
            ),
          },
        ]}
      />

      <ChapterFooter
        pageId="lesson01"
        isCompleted={isCompleted}
        onToggleComplete={onToggleComplete}
        onNavigate={onNavigate}
        completeLabel="学完第 1 课了吗？记录你的源码带读进度："
        doneButtonText={{ done: "✓ 已学完本课（点击取消）", todo: "标记本课为已学完" }}
        prev={{ page: "lessons", dir: "← 返回目录", title: "Go 源码带读（15 课路线）" }}
        next={{ page: "index", dir: "回到教程首页 →", title: "Agent Harness 原理教程" }}
      />
    </>
  );
}
