// Package agent 是 agent 循环：流式获取 assistant 消息 → 执行工具调用 → 追加结果 → 重复。
//
// 约束：本包不得依赖 HTTP 或任何 UI；只发出事件、接收命令（prompt / steer / abort / approve）。
//
// 实现阶段：2（循环 + 事件 + 审批钩子），3（中断），6（插话、追加、并行执行工具）。参考：study/03-agent-loop。
//
// 对外接口：实现 protocol.Runner；事件格式见 docs/event-contract.md，用 protocol.Check 验收。
// 测试用 ai/providers/faux 和 protocol.Recorder。
//
// TODO(学习)：AgentEvent、Tool 接口、runLoop、工具执行（顺序，阶段 6 加并行）、BeforeToolCall 审批钩子。
package agent
