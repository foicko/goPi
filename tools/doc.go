// Package tools 实现编码工具：read、write、edit、bash，以及输出截断。
// 工具只通过 tools/env 的 Env 接口访问文件系统和 shell，测试跑在 env.NewMemory 上。
//
// 实现阶段：2。参考：study/04-tools。
//
// 已由 Claude 提供（子包）：env（执行环境接口 + 本地 / 内存实现）、shell（找 shell、超时、
// 杀进程树、GBK 解码）、diff（edit 的 details 用的 diff）。
//
// TODO(学习)：四个工具（参数 schema、描述文字、执行逻辑、结果和错误信息）、输出截断、edit 的 CRLF / BOM 处理。
package tools
