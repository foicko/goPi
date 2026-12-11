import { useState } from "react";

interface Step {
  phase: string;
  explain: string;
  messages: string[];
  events: string[];
  loopState: string;
}

interface Scenario {
  name: string;
  steps: Step[];
}

const SCENARIOS: Record<string, Scenario> = {
  normal: {
    name: "场景 1：多轮工具调用（正常结束）",
    steps: [
      {
        phase: "RunAgentLoop 入口",
        explain: "收到用户消息。先拷贝上下文切片（不修改原数组），并按契约顺序发出 agent_start、turn_start 和用户消息。",
        messages: ["User: 请查看 go.mod 的 Go 版本"],
        events: ["agent_start", "turn_start", "message_start(user)", "message_end(user)"],
        loopState: "hasMoreToolCalls = true (进入 Turn 1)",
      },
      {
        phase: "Turn 1 · 请求模型",
        explain: "调用 streamAssistantResponse：把 SystemPrompt + Tools + cur.Messages 经过 ConvertToLLM / TransformMessages 发给模型，流式收到 toolCall。",
        messages: ["User: 请查看 go.mod 的 Go 版本", "Assistant [stopReason=toolUse]: 调用 read(go.mod)"],
        events: ["request_sent(turn=1)", "message_start(assistant)", "message_update(toolcall_*)", "message_end(assistant)"],
        loopState: "len(toolCalls) = 1 → 进入工具执行链",
      },
      {
        phase: "Turn 1 · 执行工具",
        explain: "read 属于只读工具（NeedsApproval=false），走 prepare → execute → finalize，结果写入 cur.Messages 并作为 toolResult 返回。",
        messages: [
          "User: 请查看 go.mod 的 Go 版本",
          "Assistant: 调用 read(go.mod)",
          "ToolResult(read): module gopi\\ngo 1.27.3",
        ],
        events: [
          "tool_execution_start(read)",
          "tool_execution_end(read, isError=false)",
          "message_start(toolResult)",
          "message_end(toolResult)",
          "turn_end",
        ],
        loopState: "hasMoreToolCalls = true → 内层循环继续 Turn 2",
      },
      {
        phase: "Turn 2 · 模型总结",
        explain: "内层循环带回 toolResult 再次请求模型。模型拿到文件内容后输出最终回答（stopReason=stop），没有新工具调用。",
        messages: [
          "User: 请查看 go.mod 的 Go 版本",
          "Assistant: 调用 read(go.mod)",
          "ToolResult(read): module gopi\\ngo 1.27.3",
          "Assistant [stopReason=stop]: 当前 Go 版本为 1.27.3。",
        ],
        events: ["turn_start", "request_sent(turn=2)", "message_start/update/end(assistant)", "turn_end", "agent_end"],
        loopState: "hasMoreToolCalls = false 且无排队消息 → 正常退出！",
      },
    ],
  },
  recover: {
    name: "场景 2：工具报错喂回模型自救",
    steps: [
      {
        phase: "Turn 1 · 模型猜错路径",
        explain: "模型猜测配置在 config.yaml，发起 read(config.yaml)。",
        messages: ["User: 查看配置端口", "Assistant [stopReason=toolUse]: read(config.yaml)"],
        events: ["agent_start", "turn_start", "request_sent(turn=1)", "message_end(assistant)"],
        loopState: "准备执行 read(config.yaml)",
      },
      {
        phase: "Turn 1 · 工具返回 isError=true",
        explain: "关键设计：文件不存在不会让整个 Agent 崩溃！prepare/execute 把错误封装成 isError: true 的 ToolResultMessage 送回历史。",
        messages: [
          "User: 查看配置端口",
          "Assistant: read(config.yaml)",
          "ToolResult [isError=true]: file not found: config.yaml",
        ],
        events: ["tool_execution_start", "tool_execution_end(isError=true)", "message_end(toolResult)", "turn_end"],
        loopState: "hasMoreToolCalls = true → 把报错交还模型自己修正",
      },
      {
        phase: "Turn 2 · 模型根据报错改用 ls",
        explain: "模型看到 file not found，立刻换个思路调用 ls 工具查看目录结构，最终找到正确文件并完成任务。",
        messages: [
          "User: 查看配置端口",
          "Assistant: read(config.yaml)",
          "ToolResult [isError=true]: file not found",
          "Assistant [stopReason=toolUse]: ls(.)",
        ],
        events: ["turn_start", "request_sent(turn=2)", "tool_execution_start(ls)", "tool_execution_end(ls)", "turn_end"],
        loopState: "闭环自我修正生效！",
      },
    ],
  },
  abort: {
    name: "场景 3：审批期间中断 & 不变量保护",
    steps: [
      {
        phase: "Turn 1 · 模型发起两个工具调用",
        explain: "Assistant 在一条消息里同时发出 bash 和 write 两个工具调用。",
        messages: ["User: 清理构建缓存", "Assistant: [bash(rm ...), write(notes.txt)]"],
        events: ["agent_start", "turn_start", "message_end(assistant)"],
        loopState: "准备工具：逐个经过 BeforeToolCall 审批",
      },
      {
        phase: "等待审批 · 用户点击取消 (ctx cancel)",
        explain: "第一个工具 bash 在等待用户确认时，用户点“停止”。Approve 返回 ctx.Err()，触发 tool_approval_resolved(aborted)。",
        messages: [
          "User: 清理构建缓存",
          "Assistant: [bash, write]",
          "ToolResult(bash, isError=true): Operation aborted",
        ],
        events: [
          "tool_execution_start(bash)",
          "tool_approval_request(bash)",
          "tool_approval_resolved(aborted)",
          "tool_execution_end(bash, isError=true)",
          "message_end(toolResult)",
        ],
        loopState: "契约规则 15：绝不能留下没有结局的 toolCall！",
      },
      {
        phase: "同回合补齐剩余工具并退出",
        explain: "goPi 在 prepareToolCall 开头检查 ctx.Err()，立即为剩下的 write 补发 start/end 与 \"Operation aborted\" 结果，再走退出条件 2 直接结束，绝不再请求模型。",
        messages: [
          "User: 清理构建缓存",
          "Assistant: [bash, write]",
          "ToolResult(bash): Operation aborted",
          "ToolResult(write): Operation aborted",
        ],
        events: ["tool_execution_start(write)", "tool_execution_end(write, isError=true)", "message_end(toolResult)", "turn_end", "agent_end"],
        loopState: "退出条件 2：ctx 已取消，会话历史保持完全合法",
      },
    ],
  },
};

export function SimAgentLoop() {
  const [currentKey, setCurrentKey] = useState<string>("normal");
  const [stepIdx, setStepIdx] = useState<number>(0);

  const sc = SCENARIOS[currentKey];
  const st = sc.steps[stepIdx];

  return (
    <div className="sim-box" id="sim-agent-loop">
      <div className="sim-header">
        <span className="sim-title">交互实验室：Agent Loop 单步步进器</span>
        <div style={{ display: "flex", gap: "0.5rem", alignItems: "center", flexWrap: "wrap" }}>
          <select
            className="sim-select"
            aria-label="选择实验场景"
            value={currentKey}
            onChange={(e) => {
              setCurrentKey(e.target.value);
              setStepIdx(0);
            }}
          >
            {Object.entries(SCENARIOS).map(([k, v]) => (
              <option key={k} value={k}>
                {v.name}
              </option>
            ))}
          </select>
        </div>
      </div>
      <div className="sim-body">
        <div className="sim-controls">
          <button
            type="button"
            className="btn btn-sm"
            disabled={stepIdx === 0}
            onClick={() => setStepIdx((i) => Math.max(0, i - 1))}
          >
            ← 上一步
          </button>
          <button
            type="button"
            className="btn btn-sm btn-primary"
            disabled={stepIdx === sc.steps.length - 1}
            onClick={() => setStepIdx((i) => Math.min(sc.steps.length - 1, i + 1))}
          >
            下一步 →
          </button>
          <button type="button" className="btn btn-sm" onClick={() => setStepIdx(0)}>
            重置
          </button>
          <span style={{ marginLeft: "auto", fontSize: "0.84rem", color: "var(--muted)" }}>
            步骤 {stepIdx + 1} / {sc.steps.length} · <strong>{st.phase}</strong>
          </span>
        </div>
        <div className="sim-grid">
          <div className="sim-pane">
            <h4>当前上下文 cur.Messages</h4>
            <ul className="sim-list">
              {st.messages.map((m, idx) => (
                <li key={idx} className={`sim-item${idx === st.messages.length - 1 ? " is-active" : ""}`}>
                  {m}
                </li>
              ))}
            </ul>
          </div>
          <div className="sim-pane">
            <h4>本步发出的事件 Emit(...)</h4>
            <ul className="sim-list">
              {st.events.map((ev, idx) => (
                <li
                  key={idx}
                  className={`sim-item${ev.includes("isError=true") || ev.includes("aborted") ? " is-err" : " is-ok"}`}
                >
                  {ev}
                </li>
              ))}
            </ul>
          </div>
        </div>
        <div className="sim-note">
          <div>
            <strong>循环判定：</strong>
            <code>{st.loopState}</code>
          </div>
          <div style={{ marginTop: "0.35rem" }}>{st.explain}</div>
        </div>
      </div>
    </div>
  );
}
