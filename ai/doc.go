// Package ai 是统一的 LLM 层：消息、内容块、流式事件、Usage、工具定义，
// 以及一个让上层不必关心具体厂商的流式调用接口。
//
// 只支持两种线上协议：Anthropic Messages、OpenAI Responses（Chat Completions 暂不实现）。
// 不做厂商目录；兼容端点通过配置 baseUrl + key + 协议类型接入，前提是它支持这两种协议之一。
//
// 实现阶段：1（类型 + Anthropic），7（加入 Responses 后重构抽象）。
// 参考：study/01-ai-types、study/07-openai-provider。
//
// TODO(学习)：定义 Message / Content / AssistantMessageEvent / Usage / Tool / Provider。
package ai
