import { Callout } from "../components/Callout";
import { ChapterFooter } from "../components/ChapterFooter";
import { CodeBlock } from "../components/CodeBlock";
import { Diagram } from "../components/Diagram";
import { QuizList } from "../components/QuizList";
import type { PageId } from "../data/chapters";
import { SimCompaction } from "../simulators/SimCompaction";

interface ChapterProps {
  isCompleted: boolean;
  onToggleComplete: (id: PageId) => void;
  onNavigate: (page: PageId, hash?: string) => void;
}

export function Chapter4({ isCompleted, onToggleComplete, onNavigate }: ChapterProps) {
  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">CHAPTER 04 · 上下文工程</span>
        <h1>上下文就是状态：Context Engineering</h1>
        <p className="chapter-lead">
          90% 的“模型突然变笨”或“莫名其妙返回 HTTP 400”，根源都不在模型本身，而在发出去的上下文（Context）出了岔子。本章带你拆解每次请求前的拼装、历史清洗不变量以及长对话自动压缩。
        </p>
        <div className="meta-row">
          <span>预计阅读：18 分钟</span>
          <span>
            核心源码：<code>coding/system_prompt.go</code> · <code>ai/transform.go</code> · <code>coding/compaction/</code>
          </span>
        </div>
      </div>

      <h2>
        4.1 System Prompt 怎么按段拼装？（<code>coding/system_prompt.go</code>）
      </h2>
      <p>
        一个编码 Agent 启动时，模型怎么知道当前目录在哪、项目有哪些规矩、有哪些技能（Skills）可用？goPi 通过 <code>LoadResources</code> 和 <code>BuildSystemPrompt</code> 按固定顺序把上下文片段组装起来：
      </p>
      <ol>
        <li>
          <strong>开场白（preamble）</strong>：说明角色定位（若指定 <code>-system-prompt</code> 或存在 <code>.gopi/SYSTEM.md</code>，则整体替换开场白，并去掉默认的 <code>&lt;tools&gt;</code> 和 <code>&lt;rules&gt;</code> 段）。
        </li>
        <li>
          <strong>
            <code>&lt;tools&gt;</code> 与 <code>&lt;rules&gt;</code>
          </strong>
          ：按启用工具列表生成精简说明与使用准则（比如“用 <code>read</code> 看文件，不要用 <code>cat</code>”）。
        </li>
        <li>
          <strong>
            <code>&lt;project_context&gt;</code>
          </strong>
          ：<code>LoadProjectContextFiles</code> 从用户配置目录 <code>&lt;UserConfigDir&gt;/gopi</code> 开始，再从文件系统根目录一路向下走到当前 <code>cwd</code>，依次收集 <code>AGENTS.override.md</code> / <code>AGENTS.md</code> / <code>CLAUDE.md</code>。所以子目录项目会自动继承父目录的规范！
        </li>
        <li>
          <strong>
            <code>&lt;skills&gt;</code> 与 <code>&lt;cwd&gt;</code>
          </strong>
          ：列出可用技能的名字、说明和路径（只放元数据，用到时模型再去读具体文件，这叫渐进式披露），加上当前工作目录。
        </li>
        <li>
          <strong>
            <code>&lt;addendum&gt;</code>
          </strong>
          ：追加提示词（<code>-append-system-prompt</code> 或 <code>APPEND_SYSTEM.md</code>）。
        </li>
      </ol>

      <h2>
        4.2 发请求前的保命三关：<code>ai.TransformMessages</code>
      </h2>
      <p>
        会话文件里存着历史上真实发生过的一切（包括中途失败的回复、上个模型产生的推理块、图片附件）。但在<strong>每一次向模型发 HTTP 请求之前</strong>，所有 Provider 都会先调用 <code>ai.TransformMessages</code>（<code>ai/transform.go</code>）把历史消息“清洗”一遍，而且遵循<strong>写时复制</strong>（<code>c := *m</code>），绝不篡改原始会话记录。
      </p>

      <Diagram caption="图 4-1：为什么 goPi 能在一次会话中途从 Anthropic Messages 切换到 OpenAI Responses 而不报错？全靠 TransformMessages。">
        <svg viewBox="0 0 820 310" role="img" aria-label="TransformMessages 两遍清洗流程">
          <defs>
            <marker id="ch4-arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="16" width="780" height="278" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="40" y="106" width="140" height="86" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="110" y="136" textAnchor="middle" fill="var(--text)" fontSize="13" fontWeight="700">
            原始历史消息
          </text>
          <text x="110" y="156" textAnchor="middle" fill="var(--muted)" fontSize="11">
            含 error / aborted
          </text>
          <text x="110" y="172" textAnchor="middle" fill="var(--muted)" fontSize="11">
            跨模型签名 / 图片
          </text>

          <rect x="218" y="38" width="266" height="234" rx="10" fill="var(--bg-elev)" stroke="var(--accent-border)" strokeWidth="1.5" />
          <text x="351" y="64" textAnchor="middle" fill="var(--accent)" fontSize="13" fontWeight="700">
            第一遍：内容块与模型兼容性清洗
          </text>
          <rect x="234" y="80" width="234" height="52" rx="6" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="351" y="101" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="600">
            图片降级 (downgradeUnsupportedImages)
          </text>
          <text x="351" y="119" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            目标模型不支持 image → 替换为占位说明
          </text>

          <rect x="234" y="144" width="234" height="54" rx="6" fill="var(--purple-soft)" stroke="var(--purple-border)" />
          <text x="351" y="165" textAnchor="middle" fill="var(--purple)" fontSize="12" fontWeight="600">
            Thinking 块同模型校验
          </text>
          <text x="351" y="183" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            换了模型就丢弃 · 同模型保留签名
          </text>

          <rect x="234" y="210" width="234" height="46" rx="6" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="351" y="238" textAnchor="middle" fill="var(--text)" fontSize="11" fontWeight="600">
            ToolCall ID 跨协议重写 &amp; idMap 同步改 ToolResult
          </text>

          <rect x="524" y="38" width="254" height="234" rx="10" fill="var(--ok-soft)" stroke="var(--ok-border)" strokeWidth="1.5" />
          <text x="651" y="64" textAnchor="middle" fill="var(--ok)" fontSize="13" fontWeight="700">
            第二遍：工具配对与残缺修补
          </text>
          <rect x="540" y="92" width="222" height="66" rx="6" fill="var(--err-soft)" stroke="var(--err-border)" />
          <text x="651" y="116" textAnchor="middle" fill="var(--err)" fontSize="12" fontWeight="600">
            整条跳过 error / aborted
          </text>
          <text x="651" y="136" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            半截输出或失败重试整条丢弃
          </text>

          <rect x="540" y="178" width="222" height="72" rx="6" fill="var(--bg-elev)" stroke="var(--ok-border)" />
          <text x="651" y="202" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="600">
            修补“孤儿”ToolCall
          </text>
          <text x="651" y="220" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            若只有调用没有结果 → 自动补一条
          </text>
          <text x="651" y="236" textAnchor="middle" fill="var(--muted)" fontSize="11">
            "No result provided" (IsError=true)
          </text>

          <line x1="180" y1="149" x2="216" y2="149" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch4-arr)" />
          <line x1="484" y1="149" x2="522" y2="149" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch4-arr)" />
        </svg>
      </Diagram>

      <p>
        记住下面这 <strong>3 条最容易踩破的不变量</strong>：
      </p>
      <ol>
        <li>
          <strong>
            <code>tool_use</code> 必须有配对的 <code>tool_result</code>
          </strong>
          ：哪怕进程崩溃、用户中断导致会话文件里只剩调用没有结果，第二遍扫描 <code>closePending()</code> 也会及时补上 <code>"No result provided"</code>，否则下一轮 API 必报 HTTP 400。
        </li>
        <li>
          <strong>Thinking 签名只认原模型</strong>：Anthropic / Responses 要求推理块及其加密签名（在 OpenAI Responses 里是整条 reasoning item JSON）原样回传。一旦换了模型（<code>Provider</code>、<code>API</code>、<code>ID</code> 任意一个不同），旧签名对方根本验不过，<code>!sameModel</code> 时必须丢弃（不能降级为普通文本，否则新模型会误以为自己说过那些内心独白）；而<strong>同模型但因中断没拿到签名的块</strong>，Anthropic provider 会降级成纯文本发回去。
        </li>
        <li>
          <strong>图片按能力自动降级</strong>：设置里每个模型有 <code>input</code>（默认只有 <code>["text"]</code>）。当用户切到一个不支持看图的纯文本模型时，第一遍清洗把历史里的图片替换成文字占位说明，避免发送不受支持的格式报错。
        </li>
      </ol>

      <h2>
        4.3 对话太长怎么办？上下文压缩（<code>coding/compaction</code>）
      </h2>
      <p>
        再大的上下文窗口也有用完的一天。goPi 在 <code>coding/compaction/compaction.go</code> 中完整移植了 pi 的自动与手动压缩机制，核心参数如下：
      </p>
      <ul>
        <li>
          <code>ReserveTokens = 16384</code>：至少要为下一轮模型思考与输出留出的安全余量；
        </li>
        <li>
          <code>KeepRecentTokens = 20000</code>：压缩时，最近约 20,000 token 的对话<strong>原样保留</strong>，保证模型对刚刚改过的代码记忆鲜活；
        </li>
        <li>
          触发公式 <code>ShouldCompact</code>：<code>contextTokens &gt; contextWindow - reserveTokens</code>。
        </li>
      </ul>

      <h3>
        Token 怎么估算才准？（<code>EstimateSessionContextTokens</code>）
      </h3>
      <p>
        本地自己跑分词器既慢又和各家服务端不一致。goPi 采用 pi 的混合算法：找到<strong>最新一次压缩之后</strong>最后一条有可信用量的 Assistant 消息（<code>CalculateContextTokens(u)</code>，出错或中断的不算），它的真实 <code>Usage</code> 就代表“截至那一刻的总上下文大小”；之后新增的消息（比如刚刚执行的工具结果和用户新提问）再按 <strong><code>字符数 / 4</code></strong> 估算加上去。
      </p>
      <Callout variant="warn" title="细节陷阱：为什么不能用压缩前保留消息上的旧 Usage？">
        <p>
          假设压缩前第 40 条消息的真实用量是 110,000 token，压缩后这条消息被保留了下来。如果你直接拿它上面记录的 <code>110,000</code> 当基准，就会误以为压缩后还是 110,000！所以 <code>EstimateSessionContextTokens</code> 明确要求：<strong>只信任发生在最新一次 <code>compaction</code> 条目之后的 Usage</strong>，否则全部退回字符估算。
        </p>
      </Callout>

      <h3>
        切点怎么选才合法？（<code>FindCutPoint</code> 与半回合总结）
      </h3>
      <p>
        从末尾往前凑够 <code>KeepRecentTokens</code> 后，切点（<code>firstKeptEntryId</code>）可以随便一刀切吗？<strong>绝对不行！</strong>
      </p>

      <Diagram caption="图 4-2：FindCutPoint 会避开 ToolResult，若切在回合中间则单独总结该半个回合前缀，不丢失任务来龙去脉。">
        <svg viewBox="0 0 820 265" role="img" aria-label="FindCutPoint 切点选择与 Turn Prefix Summary 图">
          <rect x="20" y="16" width="780" height="232" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />
          <text x="40" y="42" fill="var(--muted)" fontSize="13" fontWeight="700">
            FindCutPoint 规则：绝不能落在 ToolResult 上，把“调用”和“结果”拆散
          </text>

          <rect x="38" y="68" width="128" height="58" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="102" y="93" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            较早的 User /
          </text>
          <text x="102" y="111" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            Assistant / Tool...
          </text>

          <rect x="184" y="68" width="144" height="58" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="256" y="93" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            Turn K: User +
          </text>
          <text x="256" y="111" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            Assistant(toolCall)
          </text>

          <rect x="346" y="68" width="136" height="58" rx="8" fill="var(--err-soft)" stroke="var(--err-border)" />
          <text x="414" y="93" textAnchor="middle" fill="var(--err)" fontSize="12" fontWeight="700">
            ToolResult
          </text>
          <text x="414" y="111" textAnchor="middle" fill="var(--err)" fontSize="10">
            不可作为保留起点！
          </text>

          <rect x="500" y="68" width="136" height="58" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" strokeWidth="2" />
          <text x="568" y="93" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            Assistant (切点)
          </text>
          <text x="568" y="111" textAnchor="middle" fill="var(--ok)" fontSize="11">
            firstKeptEntryId
          </text>

          <rect x="654" y="68" width="128" height="58" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="718" y="93" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            最新对话...
          </text>
          <text x="718" y="111" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            原样保留给模型
          </text>

          <rect x="44" y="158" width="436" height="68" rx="8" fill="var(--bg-elev)" stroke="var(--warn-border)" />
          <text x="262" y="182" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            生成两段融合摘要 + 累积文件清单
          </text>
          <text x="262" y="201" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            主历史摘要 + Turn K 被切掉前半段的 Turn Prefix Summary
          </text>
          <text x="262" y="217" textAnchor="middle" fill="var(--muted)" fontSize="11">
            继承并合并 ReadFiles / ModifiedFiles，写进一条 compaction 条目
          </text>

          <rect x="500" y="158" width="282" height="68" rx="8" fill="var(--bg-elev)" stroke="var(--ok-border)" />
          <text x="641" y="184" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            压缩触发的两种时机
          </text>
          <text x="641" y="203" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            1. threshold：发消息前或运行后超过阈值
          </text>
          <text x="641" y="219" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            2. overflow：模型报超长 → 压缩 → willRetry 重跑
          </text>
        </svg>
      </Diagram>

      <p>
        另外注意一个防死循环开关：当模型突然报上下文超长错误（<code>overflow</code>）时，<code>AgentSession</code> 会立即压缩并设置 <code>willRetry: true</code> 重跑刚才那轮；但同时会把 <code>overflowRecoveryAttempted</code> 置为 <code>true</code>。如果压完依然超长，绝对不再试第二次，避免陷入“压缩 → 还是超长 → 再压缩”的无限烧钱死循环。
      </p>

      <h2>4.4 交互实验室：调整压缩阈值与切点</h2>
      <p>
        拖动下方滑块修改窗口大小、预留 Token、保留 Token 和对话膨胀倍率，实时观察 <code>ShouldCompact</code> 判定与 <code>FindCutPoint</code> 如何绕过 <code>ToolResult</code>：
      </p>
      <SimCompaction />

      <h2>4.5 动手验证</h2>
      <CodeBlock
        title="运行历史清洗与上下文压缩单测"
        code={`go test ./ai -run TestTransform -v
go test ./coding/compaction -v`}
      />

      <h2>4.6 自测题</h2>
      <QuizList
        items={[
          {
            question: "1. 在会话中途把模型从 Claude 切换到 OpenAI Responses 时，旧的 Thinking 块为什么要直接丢弃，而不是转成普通文本发过去？",
            answer: "签名无法被另一家模型验证；而且如果把大段可读的内部思考文本当作普通助手回复发过去，新模型会以为那些内容是它刚才对用户说过的正式回答，导致上下文语义错乱。",
          },
          {
            question: (
              <>
                2. 为什么 <code>FindCutPoint</code> 绝对不能把切点选在某条 <code>ToolResultMessage</code> 上？
              </>
            ),
            answer: (
              <>
                因为如果保留起点落在 <code>ToolResult</code> 上，那发起这个工具调用的前面那条 <code>AssistantMessage</code> 就被摘要总结掉了——模型会看到一个“无头”的工具结果（甚至前面还缺了配对调用），直接触发协议校验错误。
              </>
            ),
          },
        ]}
      />

      <ChapterFooter
        pageId="ch04"
        isCompleted={isCompleted}
        onToggleComplete={onToggleComplete}
        onNavigate={onNavigate}
        prev={{ page: "ch03", dir: "← 上一章", title: "第 3 章：工具系统与安全边界" }}
        next={{ page: "ch05", dir: "下一章 →", title: "第 5 章：长任务与人机协作" }}
      />
    </>
  );
}
