# pi-mono 学习材料

这些文件摘自 [badlogic/pi-mono](https://github.com/badlogic/pi-mono)，版本是提交 `275dde4`（2026-11-12），按 MIT 协议使用，协议原文见 `LICENSE-pi-mono`。import 路径指向的是原仓库的位置，如果需要看被引用的文件，去 `../reference/pi-mono/` 里找。

## 中文学习注释

`.ts` 文件里加了中文学习注释，**代码本身一个字符都没改**。改动前后去掉注释的 token 序列完全一致，用 TypeScript scanner 校验过。注释有两种：
- **文件开头的 `/** 【学习导读】… */`**：说明这个文件在 goPi 里对应哪一层、建议的阅读顺序、哪些部分可以跳过，以及在 Go 里怎么实现。**每个文件先读这一段。**
- **代码中的 `// 【注】…`**：放在关键函数和关键分支前面，解释设计意图、容易踩的坑，以及和 goPi 的对应关系。

其余英文注释都是 pi 的原文。想看干净的原文件，去 `../reference/pi-mono/` 里找对应路径。所有 `.md` 文档都已整篇译成中文：代码块里只译了注释，代码、JSON 和 ASCII 示意图保持原文（示意图下面附中文图解），每篇开头写明原文路径和术语对照。跨阶段目录的文档链接已改成正确的相对路径；指向没有复制进 study/ 的文档（如 `rpc-commands.md`、`settings.md`）的链接仍然失效，去 `../reference/pi-mono/packages/coding-agent/docs/` 找。引用代码位置时，请写函数名而不是行号（加注释后行号和原仓库不一致）。

文件夹编号就是推荐的阅读顺序，和 goPi 的实现顺序对应：读完一个文件夹，就在 goPi 里实现对应的那一层。

## 00-overview：全局概念（先读）

| 文件 | 原路径 |
|---|---|
| how-pi-works.md | packages/coding-agent/docs/how-pi-works.md |
| message-types.md | packages/coding-agent/docs/message-types.md |

读这一组时要弄清楚：pi 里有哪几种消息，一次用户输入会经过哪些层。

## 01-ai-types：统一 LLM 层的类型 → goPi `ai/`

| 文件 | 原路径 |
|---|---|
| types.ts | packages/ai/src/types.ts |
| compat.ts | packages/ai/src/compat.ts（`stream` / `streamSimple` 入口，在文件末尾） |
| event-stream.ts | packages/ai/src/utils/event-stream.ts |
| README.md | packages/ai/README.md |

读这一组时要弄清楚：
- `Message` 有哪三种（user、assistant、toolResult），内容块有哪几种。
- `AssistantMessageEvent` 有哪些事件（start、各种 delta、done、error），以及 `stopReason` 有哪些取值。
- event-stream 是怎么同时做到"可以逐个迭代事件"和"可以等待最终结果"的。在 Go 里，你会用 channel 还是 `iter.Seq`？
- `types.ts` 里有大量和多 provider、图像、分类器相关的类型，**只看消息、内容、事件、Usage、Tool 这几部分就够了**。

## 02-anthropic-provider：第一个 provider → goPi `ai/providers/anthropic`

| 文件 | 原路径 |
|---|---|
| anthropic-messages.ts | packages/ai/src/api/anthropic-messages.ts |
| streaming-json.ts | packages/ai/src/utils/streaming-json.ts |
| json-parse.ts | packages/ai/src/utils/json-parse.ts |

读这一组时要弄清楚：
- 统一的 `Message[]` 是怎么转换成 Anthropic 请求体的（system 放在哪里，`tool_result` 放进哪种角色的消息里）。
- 原始的 SSE 事件（`content_block_start`、`content_block_delta`、`message_delta` 等）是怎么映射成统一事件的。
- thinking 签名、`cache_control`、usage 分别在哪里处理。
- 这个文件有 2000 行，大部分在处理 OAuth、Copilot、诊断这些边角情况。**先只找主流程**。

## 03-agent-loop：Agent 循环（核心中的核心）→ goPi `agent/`

| 文件 | 原路径 |
|---|---|
| types.ts | packages/agent/src/types.ts |
| agent-loop.ts | packages/agent/src/agent-loop.ts |
| agent.ts | packages/agent/src/agent.ts |
| README.md | packages/agent/README.md |
| faux.ts | packages/ai/src/providers/faux.ts（用来测试的假 provider） |

建议的阅读路线：
1. 先读 `types.ts` 末尾的 `AgentEvent`。这是 agent 对外的全部"语言"，后面 Web UI 收到的就是这些事件。
2. 读 `agent-loop.ts` 里的 `runLoop`，重点看它什么时候继续循环、什么时候退出，以及 steering 和 follow-up 消息在哪里注入。
3. 读 `streamAssistantResponse`，看流式输出是怎么变成 `message_start`、`message_update`、`message_end` 这几个事件的。
4. 读 `executeToolCallsSequential` 和 `executeToolCallsParallel`，再读 `prepareToolCall`，看参数校验和 `beforeToolCall` 钩子。工具审批就是基于这个钩子实现的。
5. 读 `failToolCallsFromTruncatedMessage`，看中断或截断之后，是怎么保证每个 toolCall 都有对应结果的。
6. 最后读 `agent.ts`，看有状态的 `Agent` 类是怎么把无状态的循环包装起来的，包括消息队列、中断、订阅。

## 04-tools：编码工具 → goPi `tools/`

| 文件 | 原路径 |
|---|---|
| read.ts / write.ts / edit.ts | packages/coding-agent/src/core/tools/ |
| edit-diff.ts | 同上（精确替换、唯一性检查、生成 diff） |
| bash.ts / powershell.ts | 同上（Windows 下的 shell 选择） |
| bash-executor.ts | packages/coding-agent/src/core/bash-executor.ts |
| truncate.ts | 同上（按行数和字节数截断，保留头部或尾部） |
| path-utils.ts | 同上 |
| file-mutation-queue.ts | 同上（并行执行工具时，对同一个文件的写操作按顺序进行） |

读这一组时要弄清楚：每个工具返回给模型的内容和返回给 UI 的内容有什么不同（`details` 字段）；截断以后是怎么提示模型的；进程树是怎么被杀掉的。

## 05-event-protocol：给非 TUI 前端用的事件协议 → goPi Web 层（SSE + POST）

| 文件 | 原路径 |
|---|---|
| json-event.ts | packages/coding-agent/src/modes/json-event.ts |
| rpc-types.ts / rpc-mode.ts / jsonl.ts | packages/coding-agent/src/modes/rpc/ |
| rpc.md / json.md | packages/coding-agent/docs/ |

读这一组时要弄清楚：RPC 模式里有哪些命令（prompt、steer、abort……），会推送哪些事件。你的 HTTP API 基本就是把这套协议换成 POST 加 SSE。

## 06-session：会话树 → goPi `session/`

| 文件 | 原路径 |
|---|---|
| session-manager.ts | packages/coding-agent/src/core/session-manager.ts |
| messages.ts | packages/coding-agent/src/core/messages.ts |
| session-format.md / sessions.md | packages/coding-agent/docs/ |

读这一组时要弄清楚：JSONL 每一行的结构；`id` 和 `parentId` 是怎么组成一棵树的；从树里的某个叶子节点出发，是怎么还原出发给模型的上下文的。**建议先读 `session-format.md`**。

## 07-openai-provider：OpenAI 的两种协议和跨 provider 转换 → goPi `ai/providers/openai`，并重构 `ai/`

| 文件 | 原路径 |
|---|---|
| openai-completions.ts | packages/ai/src/api/openai-completions.ts（Chat Completions） |
| openai-responses.ts | packages/ai/src/api/openai-responses.ts（Responses：发请求、构建请求体） |
| openai-responses-shared.ts | packages/ai/src/api/openai-responses-shared.ts（Responses：消息转换、流解析） |
| transform-messages.ts | packages/ai/src/api/transform-messages.ts |

goPi 只支持三种线上协议：Anthropic Messages（02）、Chat Completions 和 Responses（本组）。建议先读 `openai-completions.ts`，再读 Responses 的两个文件（先 `openai-responses.ts` 的 `stream`、`buildParams`，再 shared 文件的 `convertResponsesMessages`、`processResponsesStream`），最后读 `transform-messages.ts`。

读这一组时要弄清楚：
- 和 Anthropic 相比，Chat Completions 在消息格式、工具调用流式输出、usage 上有哪些不同。
- Responses 为什么以 item 为单位：一条 assistant 消息怎么拆成 reasoning / message / function_call 几个 item，工具调用的 `call_id` 和 item id 各有什么用，加密的 reasoning 为什么要原样带回。
- 中途切换模型时，消息需要做哪些转换（thinking 块、图像、工具调用 id）。

## 08-context-management：上下文管理 → goPi 后期阶段

| 文件 | 原路径 |
|---|---|
| system-prompt.ts | packages/coding-agent/src/core/system-prompt.ts |
| resource-loader.ts | packages/coding-agent/src/core/resource-loader.ts（加载 AGENTS.md：`loadContextFileFromDir`、`loadProjectContextFiles`） |
| compaction.ts / utils.ts / branch-summarization.ts | packages/coding-agent/src/core/compaction/ |
| overflow.ts | packages/ai/src/utils/overflow.ts（识别各家的上下文溢出错误） |
| compaction.md | packages/coding-agent/docs/compaction.md |

读这一组时要弄清楚：system prompt 为什么能写得这么短；什么时候触发压缩，切分点怎么选，摘要用的是什么提示词；溢出以后是怎么自动恢复的。
