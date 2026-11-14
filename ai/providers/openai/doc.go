// Package openai 手写 OpenAI Responses 协议（POST /responses）的客户端，不用官方 SDK。
// 对应 pi 的 packages/ai/src/api/openai-responses.ts 和 openai-responses-shared.ts
// （study/07-openai-provider 里有带注释的副本）。
//
//   - request.go：ai.Context → 请求体。历史拆成扁平的 item（reasoning / message / function_call /
//     function_call_output），推理以 reasoning item 原样回放（store: false，服务端不保存对话）；
//   - stream.go：SSE 事件 → ai.Event。item ≈ 内容块，output_index ≈ 块的序号；
//   - client.go：鉴权（Authorization: Bearer）、地址（<BaseURL>/responses）、错误处理。
//
// Chat Completions（POST /chat/completions）暂不实现：它没有块边界，各家兼容差异
// （思考字段名、max_tokens 字段、usage 的位置……）太多。testdata/ 里已经录好了 completions-* 数据。
package openai
