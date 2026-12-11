import { ChapterFooter } from "../components/ChapterFooter";
import { CodeBlock } from "../components/CodeBlock";
import { Diagram } from "../components/Diagram";
import { QuizList } from "../components/QuizList";
import type { PageId } from "../data/chapters";
import { SimAgentLoop } from "../simulators/SimAgentLoop";

interface ChapterProps {
  isCompleted: boolean;
  onToggleComplete: (id: PageId) => void;
  onNavigate: (page: PageId, hash?: string) => void;
}

export function Chapter2({ isCompleted, onToggleComplete, onNavigate }: ChapterProps) {
  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">CHAPTER 02 · 核心引擎</span>
        <h1>核心引擎：Agent Loop（两层循环与工具执行链）</h1>
        <p className="chapter-lead">
          为什么 Agent 能“读文件 → 改代码 → 跑测试 → 看到报错自己修”连续工作十几步，却又能在关键时刻停下来或响应你的中途插话？秘密全在 <code>agent/loop.go</code> 和 <code>agent/tool_execution.go</code> 这几百行代码里。
        </p>
        <div className="meta-row">
          <span>预计阅读：15 分钟</span>
          <span>
            核心源码：<code>agent/loop.go</code> · <code>agent/tool_execution.go</code>
          </span>
        </div>
      </div>

      <h2>2.1 两个入口与一个核心概念：什么是“一轮（Turn）”？</h2>
      <p>
        在 <code>agent/loop.go</code> 中，对外只有两个函数能启动循环：
      </p>
      <ul>
        <li>
          <code>RunAgentLoop</code>：带着一条或多条新的用户消息（<code>prompts</code>）开启一次运行。它会先复制一份上下文切片（<strong>不直接修改调用方原数组</strong>），发出 <code>agent_start</code> 和第一轮的 <code>turn_start</code>，再把用户消息放进历史。
        </li>
        <li>
          <code>RunAgentLoopContinue</code>：<strong>不加新消息</strong>，直接从已有上下文继续跑（例如遇到临时 529 报错重试时，或排队消息在末尾追发时）。它有一个重要前置检查：最后一条消息<strong>绝不能是 <code>assistant</code></strong>，否则大多数模型服务端会直接拒绝“让助手自己接自己话茬”的请求。
        </li>
      </ul>
      <p>
        在 goPi（以及 pi）里，<strong>一个 Turn（回合） = 模型的一条 Assistant 回复 + 这条回复附带的所有工具调用和工具结果</strong>。一次任务（Run）可能包含 1 个或多个 Turn，直到模型不再调用工具为止。
      </p>

      <h2>
        2.2 <code>runLoop</code> 的两层循环与 3 个退出条件
      </h2>
      <p>
        打开 <code>agent/loop.go</code>，你会看到 <code>runLoop</code> 并不是一个简单的单层 <code>while</code> 循环，而是一个非常精巧的<strong>两层循环</strong>：
      </p>
      <ul>
        <li>
          <strong>内层循环</strong>（<code>for hasMoreToolCalls || len(pending) &gt; 0</code>）：只要模型还在请求调用工具，或者收到了用户插话（<code>steering</code>），就继续发起下一个 Turn。每执行完一个 Turn，都会去“检查点 ①”轮询一次插话队列。
        </li>
        <li>
          <strong>外层循环</strong>：当内层循环准备收工时（模型不再调用工具、也没有插话），会去“检查点 ②”检查有没有用户预约的追加任务（<code>follow-up</code>）。如果有，就把追加消息装进 <code>pending</code>，<code>continue</code> 回到内层循环继续跑！
        </li>
      </ul>

      <Diagram caption="图 2-1：runLoop 的两层循环、两个排队检查点，以及三个互不混淆的退出条件。">
        <svg viewBox="0 0 820 430" role="img" aria-label="runLoop 两层循环与三个退出条件流程图">
          <defs>
            <marker id="ch2-arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
            <marker id="ch2-arr-err" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--err)" />
            </marker>
            <marker id="ch2-arr-ok" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--ok)" />
            </marker>
          </defs>

          <rect x="20" y="16" width="780" height="398" rx="14" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="38" y="42" fill="var(--muted)" fontSize="13" fontWeight="700">
            外层循环：Follow-up 追加队列兜底
          </text>

          <rect x="44" y="60" width="540" height="276" rx="12" fill="var(--bg-elev)" stroke="var(--accent-border)" strokeWidth="1.5" />
          <text x="60" y="84" fill="var(--accent)" fontSize="13" fontWeight="700">
            内层循环：while (hasMoreToolCalls || len(pending) &gt; 0)
          </text>

          <rect x="70" y="104" width="160" height="52" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="150" y="127" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            1. 注入 pending 消息
          </text>
          <text x="150" y="144" textAnchor="middle" fill="var(--muted)" fontSize="11">
            TurnStart + MessageEnd
          </text>

          <rect x="266" y="104" width="176" height="52" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="354" y="127" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            2. streamAssistantResponse
          </text>
          <text x="354" y="144" textAnchor="middle" fill="var(--muted)" fontSize="11">
            流式请求模型并拼出回复
          </text>

          <rect x="266" y="190" width="176" height="54" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="354" y="213" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            3. 处理工具调用
          </text>
          <text x="354" y="231" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            正常执行 / length 拒绝执行
          </text>

          <rect x="70" y="266" width="372" height="46" rx="8" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="256" y="294" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            4. TurnEnd → 检查点 ①: 取 GetSteeringMessages() 插话
          </text>

          <line x1="230" y1="130" x2="264" y2="130" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-arr)" />
          <line x1="354" y1="156" x2="354" y2="188" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-arr)" />
          <line x1="354" y1="244" x2="354" y2="264" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-arr)" />
          <path d="M 70 289 L 54 289 L 54 130 L 68 130" fill="none" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-arr)" />

          <rect x="614" y="102" width="166" height="62" rx="8" fill="var(--err-soft)" stroke="var(--err-border)" />
          <text x="697" y="124" textAnchor="middle" fill="var(--err)" fontSize="12" fontWeight="700">
            退出 1: 模型出错/中断
          </text>
          <text x="697" y="141" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            stopReason = error/aborted
          </text>
          <text x="697" y="156" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            不执行工具, 直接结束
          </text>

          <rect x="614" y="190" width="166" height="62" rx="8" fill="var(--err-soft)" stroke="var(--err-border)" />
          <text x="697" y="212" textAnchor="middle" fill="var(--err)" fontSize="12" fontWeight="700">
            退出 2: 工具期被中断
          </text>
          <text x="697" y="229" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            ctx.Err() != nil
          </text>
          <text x="697" y="244" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            本轮补齐结果后直接返回
          </text>

          <rect x="614" y="348" width="166" height="50" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="697" y="370" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            退出 3: 正常收工
          </text>
          <text x="697" y="387" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            发出 AgentEnd 返回
          </text>

          <rect x="120" y="350" width="420" height="46" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="330" y="378" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="600">
            检查点 ②: 无插话且无工具 → 取 GetFollowUpMessages()
          </text>

          <line x1="442" y1="130" x2="612" y2="130" stroke="var(--err)" strokeWidth="2" markerEnd="url(#ch2-arr-err)" />
          <line x1="442" y1="289" x2="594" y2="289" stroke="var(--err)" strokeWidth="1.5" />
          <path d="M 594 289 L 594 221 L 612 221" fill="none" stroke="var(--err)" strokeWidth="2" markerEnd="url(#ch2-arr-err)" />
          <line x1="330" y1="336" x2="330" y2="348" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-arr)" />
          <line x1="540" y1="373" x2="612" y2="373" stroke="var(--ok)" strokeWidth="2" markerEnd="url(#ch2-arr-ok)" />
          <path d="M 120 373 L 34 373 L 34 130 L 68 130" fill="none" stroke="var(--accent)" strokeWidth="1.8" strokeDasharray="5 3" markerEnd="url(#ch2-arr)" />
        </svg>
      </Diagram>

      <h3>
        核心源码骨架（节选自 <code>agent/loop.go</code>）
      </h3>
      <CodeBlock
        title="agent/loop.go · runLoop"
        code={`for {
    hasMoreToolCalls := true
    for hasMoreToolCalls || len(pending) > 0 {
        // 1. 若不是首轮发 TurnStart，并把 pending (插话/追加) 放进 cur.Messages
        request++
        message := streamAssistantResponse(ctx, cur, cfg, emit, request)
        *newMessages = append(*newMessages, message)

        // 退出条件 1：模型返回 error 或 aborted，不执行工具、不看插话，直接收尾退出
        if message.StopReason == ai.StopReasonError || message.StopReason == ai.StopReasonAborted {
            emit(TurnEnd{Message: message})
            emit(AgentEnd{Messages: *newMessages})
            return
        }

        // 2. 若模型发出了工具调用：如果 StopReason == length，绝不执行，全部合成错误结果；否则执行
        // 3. 把 toolResults 追加进 cur.Messages，发 TurnEnd

        // 退出条件 2：工具执行期间 ctx 被取消，不再请求模型，直接发 AgentEnd 退出
        if ctx.Err() != nil {
            emit(AgentEnd{Messages: *newMessages})
            return
        }
        // 检查点 ①：本回合结束，检查有没有用户插话 (Steering)
        pending = poll(cfg.GetSteeringMessages)
    }

    // 检查点 ②：内层要停了，检查有没有用户追加 (Follow-up)
    if followUps := poll(cfg.GetFollowUpMessages); len(followUps) > 0 {
        pending = followUps
        continue
    }
    break // 退出条件 3：真正结束
}`}
      />

      <h2>2.3 两个极易被新手忽视的设计巧思</h2>
      <h3>巧思 1：工具报错是“模型自救的线索”，不是崩溃异常</h3>
      <p>
        传统软件里，<code>file not found</code> 或参数 JSON 校验失败往往会直接 <code>return err</code> 终止任务。但在 Agent Harness 里，工具执行链（<code>agent/tool_execution.go</code>）把<strong>找不到工具、参数校验失败、审批被拒绝、甚至运行时返回 <code>error</code></strong>，统统转成一条 <code>isError: true</code> 的 <code>ToolResultMessage</code> 塞回对话历史。
      </p>
      <p>
        为什么这么做？因为下一轮请求模型时，模型能亲眼看到诸如 <code>"file not found: foo.go"</code> 的报错，然后自己纠正参数、改用 <code>ls</code> 或 <code>grep</code> 寻找真实路径，从而实现<strong>自我修正闭环</strong>。
      </p>

      <h3>
        巧思 2：当 <code>StopReason == "length"</code> 时，绝不执行被截断的工具调用
      </h3>
      <p>
        注意 <code>runLoop</code> 里专门有一行判断：<code>if message.StopReason == ai.StopReasonLength</code>，走的是 <code>failToolCallsFromTruncatedMessage</code>。
      </p>
      <p>
        原因很现实：流式解析残缺 JSON 时，解析器会尽量帮你把半截 JSON 补全成看似合法的对象——比如模型本来要执行 <code>write(path="a.go", content="...500行代码...")</code>，写到一半撞上最大输出上限被截断了，补全后的 <code>content</code> 只有一半。如果此时傻傻去执行，就会把源文件覆盖残缺！因此 goPi 一个都不执行，给每个调用都返回 <code>isError: true</code> 的提示（要求模型用完整参数重发），同时保持 <code>hasMoreToolCalls = true</code> 让模型继续下一回合。
      </p>

      <h2>2.4 工具执行链：Prepare → Execute → Finalize 与并发控制</h2>
      <p>
        当一条 Assistant 消息里同时要求调用多个工具（例如同时 <code>read</code> 三个文件，或同时 <code>bash</code> 和 <code>write</code>），<code>agent/tool_execution.go</code> 会按同一条流水线处理每一个调用：
      </p>

      <Diagram caption="图 2-2：每个工具调用都必须走完 End 并产出一条 toolResult 消息，绝不允许在半路跳过（契约规则 15）。">
        <svg viewBox="0 0 820 260" role="img" aria-label="工具执行链 prepare execute finalize 流程图">
          <defs>
            <marker id="ch2-tarr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="18" width="780" height="224" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="38" y="48" width="128" height="58" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="102" y="73" textAnchor="middle" fill="var(--text)" fontSize="12" fontWeight="700">
            1. Start 事件
          </text>
          <text x="102" y="92" textAnchor="middle" fill="var(--muted)" fontSize="11">
            tool_execution_start
          </text>

          <rect x="194" y="48" width="176" height="58" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="282" y="72" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            2. prepareToolCall
          </text>
          <text x="282" y="90" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            查ctx · 查工具 · Schema校验 · 审批
          </text>

          <rect x="404" y="48" width="166" height="58" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="487" y="72" textAnchor="middle" fill="var(--accent)" fontSize="12" fontWeight="700">
            3. executePrepared
          </text>
          <text x="487" y="90" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            并发跑 Execute + 进度回调
          </text>

          <rect x="604" y="48" width="176" height="58" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="692" y="72" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            4. finalize &amp; End
          </text>
          <text x="692" y="90" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            tool_execution_end + toolResult
          </text>

          <rect x="220" y="156" width="350" height="56" rx="8" fill="var(--err-soft)" stroke="var(--err-border)" />
          <text x="395" y="180" textAnchor="middle" fill="var(--err)" fontSize="12" fontWeight="700">
            即时短路 (immediateOutcome)：不执行直接收尾
          </text>
          <text x="395" y="198" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            场景：ctx 已中断 / 参数非法 / 用户拒绝审批 / 找不到工具
          </text>

          <line x1="166" y1="77" x2="192" y2="77" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-tarr)" />
          <line x1="370" y1="77" x2="402" y2="77" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-tarr)" />
          <line x1="570" y1="77" x2="602" y2="77" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch2-tarr)" />
          <line x1="282" y1="106" x2="282" y2="154" stroke="var(--err)" strokeWidth="1.8" strokeDasharray="4 3" markerEnd="url(#ch2-tarr)" />
          <path d="M 570 184 L 692 184 L 692 108" fill="none" stroke="var(--err)" strokeWidth="1.8" strokeDasharray="4 3" markerEnd="url(#ch2-tarr)" />
        </svg>
      </Diagram>

      <p>
        关于<strong>并发执行与有序审批</strong>，goPi 遵循 pi 的默认行为（<code>ToolExecutionParallel</code>）：
      </p>
      <ul>
        <li>
          <strong>准备阶段逐个进行</strong>：保证同一时刻最多只弹一个审批框（<code>BeforeToolCall</code>），不会一下子在屏幕上弹出 5 个审批弹窗把用户吓晕。
        </li>
        <li>
          <strong>执行阶段并发启动</strong>：拿到“允许”的多个工具一起用 goroutine 跑（如果命令行传了 <code>-sequential-tools</code> 或某个工具显式声明必须串行，则整批退回串行）。
        </li>
        <li>
          <strong>结果按原顺序写回</strong>：哪怕第 2 个工具先执行完、第 1 个工具后完成，最终放进 <code>cur.Messages</code> 和 <code>TurnEnd.ToolResults</code> 的顺序也严格保持模型发出的顺序。
        </li>
      </ul>

      <h2>2.5 交互实验室：单步观察 Agent Loop</h2>
      <p>用下面的模拟器切换三种典型场景，一步步点“下一步”，观察上下文数组、发出的事件和循环判定是怎么变化的：</p>
      <SimAgentLoop />

      <h2>2.6 动手验证：跑通对应的单元测试</h2>
      <CodeBlock
        title="观察中断、并行工具和错误自救测试"
        code={`# 运行 agent 包的全部单测（使用 faux 假模型，零网络依赖）
go test ./agent -v

# 只看中断后补齐 toolResult 的测试
go test ./agent -run TestAbort -v`}
      />

      <h2>2.7 自测题</h2>
      <QuizList
        items={[
          {
            question: (
              <>
                1. 为什么在并行模式下，审批（<code>BeforeToolCall</code>）仍然要串行进行？
              </>
            ),
            answer: "因为需要人类同时做决策体验极差，且事件契约规则 19 明确规定同一时刻最多只能有一个待审批工具。准备阶段串行收集完批准后，再开多个 goroutine 并发执行，最后按调用顺序收集结果。",
          },
          {
            question: "2. 如果某一条 Assistant 回复包含 3 个工具调用，用户在审批第 1 个时点“停止”，第 2、3 个工具怎么办？",
            answer: (
              <>
                goPi 不会直接 break 扔掉后面两个，而是在 <code>prepareToolCall</code> 开头检测到 <code>ctx.Err() != nil</code> 后，立刻走短路分支为第 2、3 个工具发出 <code>tool_execution_start/end</code> 和内容为 <code>"Operation aborted"</code> 的 <code>ToolResultMessage</code>，确保每个 <code>toolCall</code> 都有配对结果，然后走退出条件 2 结束运行。
              </>
            ),
          },
        ]}
      />

      <ChapterFooter
        pageId="ch02"
        isCompleted={isCompleted}
        onToggleComplete={onToggleComplete}
        onNavigate={onNavigate}
        prev={{ page: "ch01", dir: "← 上一章", title: "第 1 章：什么是 Agent Harness？" }}
        next={{ page: "ch03", dir: "下一章 →", title: "第 3 章：工具系统与安全边界" }}
      />
    </>
  );
}
