# pi 的消息模型

## 三层消息类型

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

```
ai 层          Message      = User | Assistant | ToolResult (+ System)   ← LLM 认识的
agent 层       AgentMessage = Message | 应用自定义的消息                    ← agent 循环处理的
coding-agent   再加 4 种：bashExecution, custom, branchSummary, compactionSummary
```

TS 用"声明合并"让应用往联合类型里添加自定义角色，所以消费方要能容忍不认识的角色。

**在 Go 里怎么做？** 可以考虑用一个带 `Role()` 方法的接口，再让应用自己提供 `convertToLlm`。这个问题留给你实现时决定。

## 四种内容块，签名一律原样保存

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

| 内容块 | 要点 |
|---|---|
| `text` | `textSignature` 是 provider 专用的元数据 |
| `image` | base64 编码的数据 + mimeType |
| `thinking` | `thinkingSignature` 要原样发回去；`redacted: true` 的块可能没有文字，只有加密数据 |
| `toolCall` | `arguments` 存的是**解析后的对象**；流式输出时参数是一段段残缺的 JSON |

签名都是不透明数据：原样保存、原样发回，不要解析。

## 错误和中断也是消息，不是异常

> 2026-11-13 · 来源：阅读 study/00-overview；依据是 study/01-ai-types/README.md 第 1152 行

请求一旦开始，失败就不再抛异常。流里会出现一个 `error` 事件，最后得到一条 `stopReason: "error"` 或 `"aborted"` 的 AssistantMessage，错误信息放在 `errorMessage` 字段里。只有请求开始之前出的错（比如缺少 API key）才直接抛出。

好处：
- 错误会被记进会话，UI 正常显示；
- 循环不需要到处写 try/catch。

**Go 里要想清楚的问题**：流式接口什么情况下返回 `error`，什么情况下把错误写进消息？

## stopReason 的取值

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

| 值 | 含义 |
|---|---|
| `pending` | 还在流式输出中，**不会持久化** |
| `stop` | 正常结束 |
| `length` | 达到 max_tokens 被截断 |
| `toolUse` | 要求执行工具，循环会继续 |
| `error` | 出错 |
| `aborted` | 被用户中断 |
| `deferred` | 异步取回结果，goPi 用不到 |

## 每条 AssistantMessage 都记录 api、provider、model

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

因为会话中途可以换模型。下一次请求时，需要知道每条历史消息是哪个模型生成的，才能判断 thinking 签名能不能原样发回去（同一模型），还是要丢弃（换了模型，见 llm-provider-pitfalls.md）。

相关：`study/07-openai-provider/transform-messages.ts`

## ToolResult 的 `content` 和 `details` 是分开的

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

- `content` 发给模型；
- `details` 只给 UI 用。

比如 edit 工具返回给模型的只是"成功"，diff 放在 `details` 里给界面显示。Web 原型里的 diff、行号、退出码都是从 `details` 里渲染出来的。

`isError` 是必填的：工具失败了，也要以结果消息的形式回给模型，让它自己去修正。

## Usage 的两个计算陷阱

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

- `reasoning` **已经包含在** `output` 里了，不要再加一遍；
- `cacheWrite1h` 是 `cacheWrite` 的一部分。

费用（`cost`）是根据模型价格表算出来的，不是 API 返回的。
