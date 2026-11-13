// Package ai 是统一的 LLM 层：消息、内容块、流式事件、Usage、工具定义，
// 以及一个让上层不必关心具体厂商的流式调用接口。
//
// 实现阶段：1（类型 + Anthropic），7（加入 OpenAI 后重构抽象）。
// 参考：study/01-ai-types、study/07-openai-provider。
//
// TODO(学习)：定义 Message / Content / AssistantMessageEvent / Usage / Tool / Provider。
package ai
