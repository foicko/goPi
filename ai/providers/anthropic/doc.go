// Package anthropic 用 net/http + SSE 手写 Anthropic Messages API 客户端（不用官方 SDK）。
//
// 文件：
//   - client.go  Client.Stream：发请求、处理 HTTP 错误、把响应流交给 translator
//   - request.go buildRequest / convertMessages：统一上下文 → 请求体（tool_result 合并、thinking 回传、cache_control）
//   - stream.go  translator：SSE 事件 → 统一事件 + 就地构建 AssistantMessage；mapStopReason、usage
//
// 测试数据在 testdata/（T0.4 从 DeepSeek 的 Anthropic 兼容端点录制）。
// live_test.go 默认跳过，设 GOPI_LIVE_TEST=1 才真实调用。
//
// 实现阶段：1（已完成）。参考：study/02-anthropic-provider。
package anthropic
