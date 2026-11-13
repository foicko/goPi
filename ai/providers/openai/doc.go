// Package openai 手写 OpenAI 的两种线上协议客户端：
//   - Chat Completions（POST /chat/completions），也用于兼容接口：Ollama、vLLM、OpenRouter、DeepSeek 等；
//   - Responses（POST /responses），以 item 为单位，带加密的 reasoning item。
//
// 两者共用鉴权、HTTP/SSE 读取等基础设施，建议分成 completions.go 和 responses.go 两个文件。
//
// 实现阶段：7。参考：study/07-openai-provider（openai-completions.ts；
// Responses 是 openai-responses.ts 与 openai-responses-shared.ts）。
//
// TODO(学习)：消息转换、工具调用流式拼接、跨 provider 消息转换。
package openai
