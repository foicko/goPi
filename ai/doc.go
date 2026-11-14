// Package ai 是统一的 LLM 层：消息、内容块、流式事件、Usage、工具定义，
// 以及一个让上层不必关心具体厂商的流式调用接口。
//
// 只支持两种线上协议：Anthropic Messages、OpenAI Responses（Chat Completions 暂不实现）。
// 不做厂商目录；兼容端点通过配置 baseUrl + key + 协议类型接入，前提是它支持这两种协议之一。
//
// 文件：
//   - content.go   内容块（封闭接口 Content + 按 type 分发的 JSON 编解码）
//   - message.go   三种消息、StopReason、Usage、DecodeMessage
//   - model.go     Tool、Context、Model、ThinkingLevel、StreamOptions
//   - event.go     流式事件 Event（只带增量，不带 partial）
//   - stream.go    EventStream：内部 channel，对外 iter.Seq，break 即取消
//   - transform.go TransformMessages：发请求前清洗历史（跨模型 thinking、孤儿工具调用）
//   - sse/         与协议无关的 SSE 切分
//
// 实现阶段：1（类型 + Anthropic，已完成），4（重试），8（加入 Responses 后完善 Provider 接口）。
// 参考：study/01-ai-types、study/07-openai-provider；设计推导见 docs/notes/00-overview.md、01-anthropic-provider.md。
package ai
