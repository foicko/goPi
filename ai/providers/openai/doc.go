// Package openai 手写 OpenAI Responses 协议（POST /responses）的客户端：
// 以 item 为单位，推理内容以 reasoning item 返回，回放时原样带回。
//
// Chat Completions（POST /chat/completions）暂不实现：它没有块边界，各家兼容差异
// （思考字段名、max_tokens 字段、usage 的位置……）太多。以后要加时放在 completions.go，
// 和 responses.go 共用鉴权与 SSE 读取；testdata/ 里已经录好了 completions-* 数据。
//
// 实现阶段：7。参考：study/07-openai-provider（openai-responses.ts 与
// openai-responses-shared.ts，以及 transform-messages.ts）。
//
// TODO(学习)：消息转换（item 化）、流解析、跨 provider 消息转换。
package openai
