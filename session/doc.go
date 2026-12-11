// Package session 把会话存成只追加写入的 JSONL；每条记录带 id/parentId，构成一棵树。
//
// 对应 pi 的 packages/coding-agent/src/core/session-manager.ts，文件格式和 pi 的 v3 相同
// （pi 的文档是 packages/coding-agent/docs/session-format.md）：
//
//	entry.go     文件头和条目的类型、JSON 格式
//	manager.go   Manager：内存里的树 + 追加写文件；从叶子走到根还原上下文（考虑压缩）
//	messages.go  压缩摘要在上下文里的样子
//	list.go      列出、查找会话文件
//
// 阶段 4 实现了持久化和恢复，阶段 5 加了压缩条目和分支（Branch）。分支摘要（branch_summary）没有移植。
// 谁往里写：coding.AgentSession 在每条消息的 message_end 时调用 AppendMessage（pi 的 AgentSession 也是这样）。
package session
