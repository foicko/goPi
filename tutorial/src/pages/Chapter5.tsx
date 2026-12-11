import { ChapterFooter } from "../components/ChapterFooter";
import { CodeBlock } from "../components/CodeBlock";
import { Diagram } from "../components/Diagram";
import { QuizList } from "../components/QuizList";
import type { PageId } from "../data/chapters";
import { SimSessionTree } from "../simulators/SimSessionTree";

interface ChapterProps {
  isCompleted: boolean;
  onToggleComplete: (id: PageId) => void;
  onNavigate: (page: PageId, hash?: string) => void;
}

export function Chapter5({ isCompleted, onToggleComplete, onNavigate }: ChapterProps) {
  return (
    <>
      <div className="chapter-header">
        <span className="chapter-kicker">CHAPTER 05 · 持久化、重试与实时协作</span>
        <h1>长任务与人机协作：会话树、重试与插话</h1>
        <p className="chapter-lead">
          真正写代码不是一两轮问答就结束的：网络可能抖动报 429/529、方向跑偏时你想中途纠偏、甚至改完发现路线不对想“退回三步换种写法”。本章看 <code>session/</code> 和 <code>coding.AgentSession</code> 如何撑起长任务。
        </p>
        <div className="meta-row">
          <span>预计阅读：16 分钟</span>
          <span>
            核心源码：<code>session/</code> · <code>coding/agent_session.go</code> · <code>coding/agent_session_queue.go</code>
          </span>
        </div>
      </div>

      <h2>
        5.1 只追加的 JSONL v3 会话树（<code>session/</code>）
      </h2>
      <p>
        很多人直觉会用“一个 JSON 数组文件保存对话，每次回退分支就删掉最后几条并覆盖文件”。但这样既容易在写到一半崩溃时把整个文件写坏，也会让被放弃的实验彻底丢失。
      </p>
      <p>
        goPi 完全兼容 pi 的 v3 JSONL 会话树格式（<code>session/entry.go</code>，<code>CurrentVersion = 3</code>）：
      </p>
      <ul>
        <li>
          <strong>延迟建文件</strong>：打开新标签页不写磁盘，直到第一条 <code>user</code> 或 <code>assistant</code> 消息在 <code>message_end</code> 到达时才真正创建 <code>&lt;timestamp&gt;_&lt;uuidv7&gt;.jsonl</code>。
        </li>
        <li>
          <strong>
            第一行是 <code>Header</code>，之后每行是一个 <code>Entry</code>
          </strong>
          ：每个条目都有自己的 <code>id</code> 和指向父节点的 <code>parentId</code>。所有对话历史在文件里形成一棵<strong>树</strong>，而不是一条死板的数组。
        </li>
        <li>
          <strong>永远只追加（Append-only），绝不修改旧行</strong>：每次回溯分支（<code>Branch</code>）只是把内存里的 <code>leafId</code> 指针移到某条旧消息上，接下来继续对话时，新条目的 <code>parentId</code> 指过去即可；分叉（<code>Fork</code>）则把当前路径复制进一个新文件（Header 的 <code>parentSession</code> 记录原文件路径），两条路线互不干扰。
        </li>
        <li>
          <strong>跨进程并发保护</strong>：同一进程内一个会话文件最多只开一个 <code>Manager</code>；跨进程写入前加 <code>&lt;file&gt;.lock</code> 文件锁并检查文件是否被别的进程偷偷写长（goPi 相比 pi 额外加的保护）。
        </li>
      </ul>

      <h2>5.2 交互实验室：体验 JSONL 只追加树与 Branch</h2>
      <p>
        点击下面任意节点切换 <code>leafId</code>，或者点击按钮在当前叶子后追加对话，观察左侧磁盘文件与右侧 <code>BuildSessionContext()</code> 还原路径的区别：
      </p>
      <SimSessionTree />

      <h2>
        5.3 遇到 429 / 529 临时错误怎么自动重试？（<code>ai/retry.go</code>）
      </h2>
      <p>
        服务端过载（529）、限流（429）或临时断网在长任务里司空见惯。<code>coding.AgentSession</code> 会在每次 <code>Agent.Run</code> 结束后检查最后一条助手消息（<code>ai.IsRetryableAssistantError</code>）：
      </p>

      <Diagram caption="图 5-1：失败消息虽然留在了磁盘的 JSONL 文件里，但不会影响当前重试和重启恢复。">
        <svg viewBox="0 0 820 230" role="img" aria-label="自动重试与会话文件一致性流程图">
          <defs>
            <marker id="ch5-rarr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="16" width="780" height="198" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="40" y="72" width="150" height="72" rx="8" fill="var(--err-soft)" stroke="var(--err-border)" />
          <text x="115" y="99" textAnchor="middle" fill="var(--err)" fontSize="12" fontWeight="700">
            1. 模型返回 429 / 529
          </text>
          <text x="115" y="118" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            message_end 照常写入
          </text>
          <text x="115" y="134" textAnchor="middle" fill="var(--muted)" fontSize="10">
            （只追加文件不删行）
          </text>

          <rect x="224" y="72" width="174" height="72" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="311" y="99" textAnchor="middle" fill="var(--warn)" fontSize="12" fontWeight="700">
            2. auto_retry_start
          </text>
          <text x="311" y="118" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            读 Retry-After 或指数退避
          </text>
          <text x="311" y="134" textAnchor="middle" fill="var(--muted)" fontSize="10">
            默认 3 次 · 2s 起步翻倍
          </text>

          <rect x="432" y="72" width="168" height="72" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="516" y="99" textAnchor="middle" fill="var(--accent)" fontSize="12" fontWeight="700">
            3. 清理内存历史 + Continue
          </text>
          <text x="516" y="118" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            从 agent 内存摘掉失败回复
          </text>
          <text x="516" y="134" textAnchor="middle" fill="var(--muted)" fontSize="10">
            调用 RunAgentLoopContinue
          </text>

          <rect x="634" y="72" width="146" height="72" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="707" y="99" textAnchor="middle" fill="var(--ok)" fontSize="12" fontWeight="700">
            4. auto_retry_end
          </text>
          <text x="707" y="118" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            首条正常回复到达后发出
          </text>
          <text x="707" y="134" textAnchor="middle" fill="var(--muted)" fontSize="10">
            重启重放靠 Transform 丢弃错行
          </text>

          <line x1="190" y1="108" x2="222" y2="108" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch5-rarr)" />
          <line x1="398" y1="108" x2="430" y2="108" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch5-rarr)" />
          <line x1="600" y1="108" x2="632" y2="108" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch5-rarr)" />
        </svg>
      </Diagram>

      <p>
        注意这里与第 4 章的巧妙联动：重试前，<code>AgentSession</code> 只从<strong>内存里的 <code>agent</code> 历史</strong>摘掉那条失败消息再重跑，而不去篡改已经写入磁盘的 JSONL 行；如果服务重启、重新加载该文件，<code>ai.TransformMessages</code> 第二遍扫描时会自动跳过 <code>StopReason == error / aborted</code> 的消息！两条规则严丝合缝。
      </p>

      <h2>5.4 运行中插话（Steer）与追加（Follow-up）</h2>
      <p>
        当你看到 Agent 在跑长任务时方向有点偏，不想直接“停止重写”，或者想提前安排它做完这件接着做下一件，就需要队列机制（<code>coding/agent_session_queue.go</code>）：
      </p>

      <Diagram caption="图 5-2：插话与追加的两层队列同步，以及断线恢复后依然能还原“任务用时”的秘诀。">
        <svg viewBox="0 0 820 250" role="img" aria-label="Steer 与 FollowUp 双检查点时序图">
          <defs>
            <marker id="ch5-qarr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)" />
            </marker>
          </defs>
          <rect x="20" y="16" width="780" height="218" rx="12" fill="var(--bg-subtle)" stroke="var(--border)" />

          <rect x="42" y="42" width="220" height="72" rx="8" fill="var(--warn-soft)" stroke="var(--warn-border)" />
          <text x="152" y="68" textAnchor="middle" fill="var(--warn)" fontSize="13" fontWeight="700">
            Steer（插话 · Enter）
          </text>
          <text x="152" y="88" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            本回合工具跑完后、下一轮模型前插入
          </text>
          <text x="152" y="104" textAnchor="middle" fill="var(--muted)" fontSize="11">
            检查点 ① 消费 · 用于“赶紧改方向”
          </text>

          <rect x="42" y="138" width="220" height="72" rx="8" fill="var(--accent-soft)" stroke="var(--accent-border)" />
          <text x="152" y="164" textAnchor="middle" fill="var(--accent)" fontSize="13" fontWeight="700">
            Follow-up（追加 · Alt+Enter）
          </text>
          <text x="152" y="184" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            等手头任务全部跑完、正准备停时才送
          </text>
          <text x="152" y="200" textAnchor="middle" fill="var(--muted)" fontSize="11">
            检查点 ② 消费 · 用于“做完后再做…”
          </text>

          <rect x="310" y="42" width="234" height="168" rx="8" fill="var(--bg-elev)" stroke="var(--border-strong)" />
          <text x="427" y="68" textAnchor="middle" fill="var(--text)" fontSize="13" fontWeight="700">
            指针匹配与状态同步
          </text>
          <text x="427" y="92" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            1. 入队：发 queue_update 展示在输入框上方
          </text>
          <text x="427" y="114" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            2. 送出：按 *ai.UserMessage 指针精准匹配
          </text>
          <text x="427" y="136" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            3. 晚到兜底：closeQueue 用 Continue 补跑
          </text>
          <text x="427" y="158" textAnchor="middle" fill="var(--err)" fontSize="11">
            4. 中断/出错：清空队列并用 discarded 带回
          </text>
          <text x="427" y="178" textAnchor="middle" fill="var(--muted)" fontSize="10">
            前端自动帮用户放回输入框，消息不丢失
          </text>

          <rect x="586" y="42" width="194" height="168" rx="8" fill="var(--ok-soft)" stroke="var(--ok-border)" />
          <text x="683" y="68" textAnchor="middle" fill="var(--ok)" fontSize="13" fontWeight="700">
            TaskDurations 计时
          </text>
          <text x="683" y="94" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            怎么区分新任务还是插话？
          </text>
          <text x="683" y="116" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            插话的消息时间戳早于
          </text>
          <text x="683" y="134" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            上一条目的写入时间，
          </text>
          <text x="683" y="152" textAnchor="middle" fill="var(--text-secondary)" fontSize="11">
            因此重放会话时依然算在
          </text>
          <text x="683" y="170" textAnchor="middle" fill="var(--ok)" fontSize="11" fontWeight="600">
            同一个“用时”任务里！
          </text>

          <line x1="262" y1="78" x2="308" y2="96" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch5-qarr)" />
          <line x1="262" y1="174" x2="308" y2="152" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch5-qarr)" />
          <line x1="544" y1="126" x2="584" y2="126" stroke="var(--accent)" strokeWidth="2" markerEnd="url(#ch5-qarr)" />
        </svg>
      </Diagram>

      <h2>5.5 动手验证</h2>
      <CodeBlock
        title="在 Web 演示模式亲自试一遍自动重试与运行中插话"
        code={`# 1. 启动演示模式，发送带“重试”两字的消息，观察界面上的重试提示和 Inspector 事件流
go run ./cmd/gopi -web -demo

# 2. 跑会话树、排队与重试相关单元测试
go test ./session ./coding -v`}
      />

      <h2>5.6 自测题</h2>
      <QuizList
        items={[
          {
            question: (
              <>
                1. 为什么 goPi 选择用 <code>*ai.UserMessage</code> 指针（而不是消息文字）来匹配队列里哪条插话被送进了对话？
              </>
            ),
            answer: "如果用户在队列里连续发了两条文字一模一样的消息，按文字匹配会分不清先送出了哪一条；用指针匹配则能做到绝对精确的一一对应，同时支持带图片附件的消息。",
          },
          {
            question: "2. 当用户在运行中发送了插话，但主循环刚好已经跨过最后一个检查点准备返回时，goPi 是怎么处理的？",
            answer: (
              <>
                <code>AgentSession</code> 在 <code>Run</code> 返回前会执行 <code>closeQueue</code> 再看一眼队列：如果还有未送出的排队消息，就直接调用 <code>Continue</code> 再启动一次循环把它们送进去，避免消息卡在队列里“发了却没反应”。
              </>
            ),
          },
        ]}
      />

      <ChapterFooter
        pageId="ch05"
        isCompleted={isCompleted}
        onToggleComplete={onToggleComplete}
        onNavigate={onNavigate}
        prev={{ page: "ch04", dir: "← 上一章", title: "第 4 章：Context Engineering" }}
        next={{ page: "ch06", dir: "下一章 →", title: "第 6 章：事件驱动与前后端解耦" }}
      />
    </>
  );
}
