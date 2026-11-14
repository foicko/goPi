// Package session 把会话存成只追加写入的 JSONL；每条记录带 id/parentId，构成一棵树。
//
// 实现阶段：4（持久化 + 断线重放），5（压缩、分支）。参考：study/06-session、study/08-context-management。
//
// TODO(学习)：记录格式、追加写入、从叶子节点还原上下文。
package session
