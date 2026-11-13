// Package agent 是 agent 循环：流式获取 assistant 消息 → 执行工具调用 → 追加结果 → 重复。
//
// 约束：本包不得依赖 HTTP 或任何 UI；只发出事件、接收命令（prompt / steer / abort）。
//
// 实现阶段：2（循环 + 事件），6（中断、插话、工具审批）。参考：study/03-agent-loop。
//
// TODO(学习)：AgentEvent、Tool 接口、runLoop、工具执行（顺序/并行）、beforeToolCall 钩子。
package agent
