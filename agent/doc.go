// Package agent 是 agent 循环：流式获取 assistant 消息 → 执行工具调用 → 追加结果 → 重复。
// 对应 pi 的 packages/agent（study/03-agent-loop）。
//
// 文件和 pi 的对应：
//
//	types.go           ← types.ts      Tool、ToolResult、Context、LoopConfig、钩子的类型
//	events.go          ← types.ts      AgentEvent 联合类型（Go 里是密封接口 Event）
//	loop.go            ← agent-loop.ts runAgentLoop、runAgentLoopContinue、runLoop、streamAssistantResponse
//	tool_execution.go  ← agent-loop.ts executeToolCalls 及其串行 / 并行版本、prepare / execute / finalize
//	agent.go           ← agent.ts      Agent 类：状态、一次只跑一次、processEvents；实现 protocol.Runner
//
// 约束：本包不得依赖 HTTP 或任何 UI；它只发出事件、接收命令（prompt / abort / approve）。
// 对外接口是 protocol.Runner；事件的 JSON 格式见 docs/event-contract.md，用 protocol.Check 验收。
// 测试用 ai/providers/faux 和 protocol.Recorder。
package agent
