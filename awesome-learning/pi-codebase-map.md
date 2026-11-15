# pi-mono 代码地图

## goPi 只移植三块：ai、agent 和 coding-agent 的核心

> 2026-11-12 · 来源：用户问"mcp、durable、codemode、chord、env、schema、telemetry、evals 这些都需要实现吗"

依赖关系：agent 只依赖 `ai` 和 `schema`；coding-agent 在此基础上再依赖 `mcp`、`codemode`、`tui`。

| 包 | 它是什么 | goPi 的处理 |
|---|---|---|
| schema | 自己写的 JSON Schema 校验器 | 用 Go 的库替代（`santhosh-tekuri/jsonschema`） |
| mcp | 独立的 MCP 客户端（stdio 和 Streamable HTTP） | 后期可选，可以手写，也可以用官方的 go-sdk |
| codemode | 让模型写 JS，在 QuickJS 沙箱里调用工具 | 后期可选（Go 里可以用 goja） |
| durable | 实验性的持久化运行时，进程崩溃后能恢复 | 不做，只借鉴思路 |
| env | 通过 SSH 在远程机器上执行工具 | 不做远程部分，但**借鉴执行环境接口的思路** |
| chord | 跨进程的通用对象运行时 | 不做，和 agent 无关 |
| telemetry | 遥测接口 | 不做，用 Inspector 加 `log/slog` 代替 |
| evals | 在 Docker 里跑的行为评测 | 暂时不做；参考 `faux.ts` 写确定性的单元测试 |
| tui | 终端界面 | 不做，goPi 用 Web UI |

延伸思考：pi 早期刻意不内置 MCP，现在却依赖 `pi-mcp` 了。等你做完核心，可以回头想想为什么。

## pi 的仓库搬家了，项目越来越大

> 2026-11-12 · 来源：下载 pi 源码时

- npm 包的作用域现在是 `@earendil-works/*`，文档链接指向 `earendil-works/pi`，但 `badlogic/pi-mono` 仍然能克隆。
- 原来的 `pi-web-ui` 包没有了，和 Web 相关的代码在 `packages/chord/src/web`。对 goPi 更有参考价值的是 `coding-agent/src/modes/rpc/`，也就是给非 TUI 前端用的事件协议。
- 本地参考：`reference/pi-mono/`（完整源码，被 git 忽略），`study/`（学习用的摘录）。

## 值得精读的文件和大小

> 2026-11-12 · 来源：整理 study/ 目录时

| 文件 | 行数 | 说明 |
|---|---|---|
| `agent/src/agent-loop.ts` | 959 | 最该精读的一个文件 |
| `ai/src/types.ts` | 925 | 只看消息、内容、事件、Usage、Tool 这几部分 |
| `ai/src/api/anthropic-messages.ts` | 1967 | 大部分是 OAuth、Copilot、诊断这些边角情况，先找主流程 |
| `coding-agent/src/core/session-manager.ts` | 2036 | 先读 `session-format.md` |
| `coding-agent/src/core/agent-session.ts` | 4579 | 把所有部分组装起来的地方，goPi 暂时不需要读 |

完整的阅读顺序见 [study/README.md](../study/README.md)。

## study/ 里的中文注释怎么用

> 2026-11-13 · 来源：用户要求"为 study 中的代码添加适合学习的中文注释"

- 每个 `.ts` 文件开头有一段 `/** 【学习导读】 */`：这个文件对应 goPi 的哪一层、按什么顺序读、哪些可以跳过、在 Go 里怎么实现。**先读导读，再读代码。**
- 关键位置有 `// 【注】`：设计意图、坑，以及和 goPi 的对应关系。全仓库可以用 `grep -rn "【注】" study` 浏览。
- 代码本身没有任何改动（用 TypeScript scanner 比对过去掉注释后的 token 序列）。英文注释都是 pi 原文。
- 加注释后行号和原仓库不一致，所以笔记里引用代码时**写函数名，不写行号**。
- （2026-11-13 补充，来源：用户要求"将 README.md 中的内容也翻译成中文"）`study/01-ai-types/README.md`（pi-ai 包说明）和 `study/03-agent-loop/README.md`（agent 包说明）已整篇译成中文。代码块里只译了注释，用脚本核对过代码行与原文一致；文件开头有术语对照（steering = 插话、follow-up = 追加、provider 不译等）。pi-ai 的 README 很长，开头标出了 goPi 需要读的章节：快速开始、工具、思考、停止原因、错误处理与中断、Faux Provider、跨 provider 交接、System 消息、上下文序列化。英文原文在 `reference/pi-mono/packages/{ai,agent}/README.md`。
- （同日补充，来源：用户要求"把 study 里其他英文 md 文档也翻译成中文"）其余 7 篇文档（`how-pi-works.md`、`message-types.md`、`json.md`、`rpc.md`、`session-format.md`、`sessions.md`、`compaction.md`）也译完了，现在 `study/` 下没有英文 `.md`。ASCII 示意图、JSON 示例和压缩摘要模板（这是发给模型的提示词）保持英文，图下附了中文图解。这些文档原本互相链接，复制进 study/ 后分散在不同阶段目录，链接已改成 `../06-session/session-format.md#条目基类` 这样的正确相对路径。

相关：[study/README.md](../study/README.md)

## 学习和实现的顺序：按路线图，每阶段"读 → 写 → 测 → 记"

> 2026-11-13 · 来源：用户问"我该按照怎样的顺序学习 Pi 代码和实现 goPi"

大顺序就是 [docs/roadmap.md](../docs/roadmap.md) 的 8 个阶段。（2026-11-13 调整顺序后，`study/` 的文件夹编号和阶段编号不再一一对应，对照表在路线图末尾。）在路线图之外补充几条：
- **开工前先做阶段 0**：读 `00-overview`，回答 [open-questions.md](open-questions.md) 里的自测题，并定下两个 Go 设计决定（消息联合类型怎么表示；流用 channel 还是 `iter.Seq2`）。阶段 1 的类型都依赖这两个决定。
- **每个阶段的主线是"一条能跑通的竖切"**，不追求一次写全：阶段 1 先只做文本流，工具参数先累积原始字符串、`toolcall_end` 时再整体解析，`streaming-json` 以后再补；阶段 2 先只做顺序执行，并行执行以后再补。
- **离线测试是前提**：阶段 1 录一份真实的 SSE 响应存成测试数据，SSE 解析写成 `io.Reader → 事件` 的纯函数；阶段 2 **先移植 `faux.ts`**，再写 `runLoop`，这样循环的测试不需要网络，也不花钱。
- **工具按坑的多少排序**：read → write → edit（`edit-diff`，含 CRLF）→ truncate → bash（Git Bash/PowerShell、进程树、GBK 最多坑，放最后）。
- **两件事要提前做**，不要等到它们所在的阶段：`context.Context` 从阶段 1 就贯穿到底（阶段 3 的中断依赖它）；provider 从阶段 1 就保留原始请求和原始 SSE（阶段 7 的 Inspector 依赖它，平时调试也最有用）。
- **Provider 接口分两步**：阶段 2 加假 provider 时先抽一个最小的接口（agent 需要它），阶段 8 加 Responses 时再根据两种真实协议完善（见 [llm-provider-pitfalls.md](llm-provider-pitfalls.md) 的"Provider 要手写"）。
- **Web 层复用原型**：阶段 3 的事件契约和 reducer 直接参考 `web/prototype/` 与 [docs/webui-prototype.md](../docs/webui-prototype.md)；安全措施（127.0.0.1、启动 token、Origin 校验）在第一个接口就加上。
- （同日补充，来源：用户说"以给我一些任务的形式，让我开始学习"）这套顺序已经拆成带编号的任务清单 [docs/learning-tasks.md](../docs/learning-tasks.md)，目前展开到阶段 1（T0.1–T0.4、T1.1–T1.8）。录制 SSE 测试数据时注意：当前 API 版本头是 `anthropic-version: 2026-10-21`；Claude Opus 5.5 总是会思考（`thinking` 只能是 adaptive 或不写，深度用 `output_config.effort` 控制），思考文本默认为空，要设 `display: "summarized"` 才看得到摘要；工具定义加 `eager_input_streaming: true` 能看到参数一小段一小段地流式到达。

相关：[study/README.md](../study/README.md)（每个文件夹的阅读路线）

## pi 支持图像生成，但只在 pi-ai 层；goPi 不移植

> 2026-11-13 · 来源：用户问"Pi 也支持图像生成模型吗？"

- **pi-ai 支持。** 图像模型是 `type: "image"` 的 `ImageModel`，和聊天模型放在同一个 `Models` 集合、同一个 `Provider` 上，共用一份凭据。它们通过 `models.generateImages()` 调用：这是一次性的请求，不走流式，不参与工具调用，`stream()` 会拒绝图像模型。失败时不抛异常，返回 `stopReason: "error"` 的 `AssistantImages`。目前内置的只有 OpenRouter（比如 `google/gemini-2.5-flash-image`）。自定义 provider 通过 `createProvider({ images: { [api]: { generateImages } } })` 声明。
- **coding agent 没有内置的"生成图片"工具。** 只有可选的 codemode 扩展把 `models.generateImages` 暴露给模型写的脚本。
- 要区分：**图像输入**（`ImageContent` 块，`model.input` 含 `"image"`）是聊天模型的能力，用户消息和工具结果都能带图；**图像生成**是另一种模型类型。分类器（`type: "classifier"`、`classify()`）也是同样的"同一个 Provider、不同操作"的设计。
- **goPi**：不移植图像生成和分类器。图像输入可以放在后期再做。

相关：`study/01-ai-types/README.md` 的"图像生成""图像输入"两节

## 代码量：pi 约 27 万行源码，goPi 预计 1 万行上下的 Go

> 2026-11-13 · 来源：用户问"我要实现 goPi 的话，代码量大概有多少？Pi 的代码量有多少？"

**pi**（commit `275dde4`，`.ts`/`.tsx` 行数，含注释和空行；测试指 `*.test.ts` 和 `test/` 目录）：整个仓库约 **27 万行源码 + 32 万行测试**。goPi 要移植的三个包：

| 包 | 源码 | 测试 | 主要构成 |
|---|---|---|---|
| ai | 3.3 万 | 5.0 万 | `api/` 1.4 万（十几种协议）、`auth/` 0.4 万、厂商目录 `providers/` 0.4 万 |
| agent | 0.28 万 | 0.42 万 | `agent-loop.ts` 959、`agent.ts` 623、`types.ts` 551 |
| coding-agent | 9.5 万 | 8.0 万 | 终端交互界面 2.3 万、扩展系统 1.3 万、`agent-session.ts` 4579 |

其余包里大的是 chord（6.1 万）、durable（3.6 万）、tui（2.0 万），goPi 都不做。

**goPi 真正对应的 pi 源码只有约 1.8 万行**：ai 核心（types、event-stream、streaming-json、anthropic-messages、openai-responses + shared、transform-messages、faux）5920 行；agent 2133 行；工具约 2500 行；session-manager 2036 + 压缩 1673 + system-prompt/resource-loader 1547 行；RPC 事件协议约 1900 行。其中很多是 goPi 不要的分支（`anthropic-messages.ts` 一半是 OAuth、Copilot、诊断）。

**goPi 估算**（不含测试）：

| 模块 | 估计行数 |
|---|---|
| `ai/` 类型、事件流、SSE 解析、跨模型消息转换 | 1000–1300 |
| Anthropic provider | 700–900 |
| Responses provider | 700–900 |
| 假 provider（测试用） | 200–300 |
| `agent/` 循环、事件、插话/中断/审批 | 900–1200 |
| `tools/` 四个工具 + 截断 + 执行环境 + Windows 进程树/编码 | 1500–2000 |
| `session/` JSONL 树 + 压缩 + system prompt / AGENTS.md | 1400–1900 |
| `server/` HTTP + SSE + 重连重放 + 安全 + CLI | 1000–1400 |
| **Go 合计** | **约 7500–10000** |

另外：测试大约和源码一样多（5000–8000 行，加上 testdata）；前端按 `web/prototype/` 的规模约 2500 行 JS/CSS/HTML，接真实事件后可能到 3000 行。全部加起来 1.5 万–2 万行。Go 写同样的逻辑通常比 TS 长 1.2–1.5 倍（错误处理、类型定义），但 goPi 砍掉了厂商目录、OAuth、TUI、扩展系统，所以总量只有 pi 的二十分之一左右。按阶段看，阶段 1（类型 + Anthropic）大约 1500–2000 行，就占了 Go 部分的五分之一。

相关：[docs/roadmap.md](../docs/roadmap.md)、本文件"值得精读的文件和大小"

## study/01-ai-types 三个文件的分工：词汇表、管道、调度台

> 2026-11-13 · 来源：用户问"types.ts、compat.ts、event-stream.ts 中做的主要工作是什么"

| 文件 | 角色 | goPi 要的部分 | 可以跳过 |
|---|---|---|---|
| `types.ts`（925 行） | **词汇表和约定**：只有类型，几乎没有逻辑 | 内容块、`Usage`/`StopReason`、四种消息、`AssistantMessageEvent`、`Tool`/`Context`、`Model` 的几个字段、`StreamFunction` 的 Contract 注释 | 几十个 provider 名、各家 Options、图像生成、分类器、Deferred、类型体操 |
| `event-stream.ts`（135 行） | **管道**：provider push 事件，调用方 `for await` 消费或 `await result()` | 整个文件的思路（goPi 用 channel + `iter.Seq` 实现，见 [go-design.md](go-design.md)） | 双栈队列、`durationMs` 计时 |
| `compat.ts`（约 300 行） | **调度台**：Api 名 → 实现的注册表，加上 `stream`/`complete`/`streamSimple` 入口（规范化 Context → 查表 → 补环境变量里的 key → 调用） | 注册表就是 `map[string]Provider`；`complete` = `stream` + 等结果，所以只需实现流式 | 它本身是"旧 API 的临时兼容入口"，新代码用 `createModels()`；cloudflare、内置 provider 实例、图像都跳过 |

三者的关系：`compat.ts` 的 `stream()` 按 `model.api` 查到实现 → 实现按 `types.ts` 的 `StreamFunction` 约定返回一个 `event-stream.ts` 的流 → 流里的事件和最终消息都是 `types.ts` 定义的类型。

相关：`study/01-ai-types/` 三个文件开头的【学习导读】

## anthropic-messages.ts：近 2000 行里只有约 1/3 是主流程

> 2026-11-13 · 来源：用户问"介绍一下 anthropic-messages.ts 的主要工作"

按"数据从哪来、到哪去"分成四段，正好对应阶段 1 的任务：

| 段 | 函数 | 做什么 | 对应任务 |
|---|---|---|---|
| 出站：消息 | `convertMessages`（+ `convertContentBlocks`、`convertToolResult`、`normalizeToolCallId`） | 统一消息 → Anthropic `messages`：连续的 toolResult 合并成一条 user 消息；thinking 带签名原样回传（无签名降级为 text）；最后一个 user 块打 `cache_control` | T1.4 |
| 出站：请求体 | `buildParams`（+ `convertTools`、`streamSimple`、`mapThinkingLevelToEffort`） | system 放顶层字段并打缓存标记；tools；thinking 三种配置（disabled / adaptive+effort / 旧式 budget）；开 thinking 时不能设 temperature | T1.4 |
| 线路：SSE | `consumeLine`、`decodeSseLine`、`flushSseEvent`、`iterateSseMessages`、`iterateAnthropicEvents` | 字节流 → `{event, data}` → 只保留 Anthropic 的 6 种事件（`ping` 忽略） | T1.3 |
| 入站：翻译 | `stream`（主 if/else 链）、`mapStopReason` | 维护一个就地修改的 `output`；每个原始事件更新它并 push 统一事件；`openBlocks` 把 Anthropic 的块 index 映射到 content 下标；工具参数在 `content_block_stop` 时严格解析；所有异常进同一个 catch → `error` 事件 | T1.5、T1.6 |

goPi 不要的部分（约 2/3）：OAuth 与 Claude Code 伪装（`toClaudeCodeName`）、GitHub Copilot、workload identity federation（`getAnthropicFederation`）、message threads（`sendThreadRequest` 等服务端续接）、strict tools 被拒后降级重试的 `for(;;)`、beta 头选择（`getBetaFeatures`）、对话中途改 effort（`insertThinkingLevelMessages`）、诊断信息。另外 pi 用官方 SDK 发请求，但 SSE 是自己解析的；goPi 两者都手写。

相关：`study/02-anthropic-provider/anthropic-messages.ts` 开头的【学习导读】、[llm-provider-pitfalls.md](llm-provider-pitfalls.md) 的"provider 的统一结构"

## 路线图调整：先可用、再安全、再好用，学习和扩展用的功能放最后

> 2026-11-13 · 来源：用户问"一共有多少个阶段，做到第几个阶段就可用了"，随后要求"适当调整一下后面的规划"

原来的顺序按"pi 的模块"排；调整后按"每个阶段做完能不能用"排，见 [docs/roadmap.md](../docs/roadmap.md) 开头的表。

| 原来 | 调整后 | 理由 |
|---|---|---|
| 阶段 6 才有工具审批 | 阶段 2 命令行确认、阶段 3 Web 弹窗 | pi 没有沙盒，bash 一能跑就该先问用户；钩子本身很简单（`beforeToolCall`），CLI 和 Web 只是两种实现 |
| 阶段 6 才有中断 | 阶段 3 | 中断只是取消 ctx，阶段 1 起就贯穿了；Web 页面没有中断按钮几乎没法用 |
| 阶段 8 才有 system prompt | 阶段 2 先做基础版，阶段 5 加 AGENTS.md | 没有 system prompt，模型不太会主动用工具 |
| 阶段 8 上下文管理 | 阶段 5 | 会话一能持久化（阶段 4）就会越来越长；压缩条目也要写进会话树，所以紧跟在阶段 4 之后 |
| 重试没有归属 | 阶段 4 | 日常使用一定会碰到 429 / 529 |
| 阶段 5 Inspector | 阶段 7 | 不影响能不能用；在这之前用 `gopi -raw` 看请求体，数据钩子阶段 1 已经留好 |
| 阶段 7 Responses | 阶段 8 | 只用一种协议时不需要 |

可用性的里程碑：**阶段 2 命令行可用，阶段 3 浏览器可用且安全，阶段 4 日常可用，阶段 5 长任务可用**。代价：`study/` 的目录编号和阶段编号不再一一对应，对照表在路线图末尾。

## 学习价值排序：循环、上下文、事件、工具最重要；Windows 细节和第二种协议最不重要

> 2026-11-13 · 来源：用户问"哪些部分对于学习最重要"

按"对理解 agent 架构的帮助"排，不按代码量：

| 档次 | 内容 | 在哪个阶段 | 为什么 |
|---|---|---|---|
| 必须亲手写 | agent 循环（`runLoop`）：一轮的定义、何时继续、错误变成工具结果交还给模型 | 2（T2.3） | agent 的本质就是这几十行 |
| 必须亲手写 | 上下文就是状态：消息模型、`convertToLlm`、`TransformMessages`、tool_use 和 tool_result 的配对、签名回传 | 1（已由 Claude 实现）、5 | 几乎所有 400 错误和"模型变笨"都出在这里 |
| 必须亲手写 | 压缩：什么时候压、压成什么、压缩后怎么拼上下文 | 5 | 长任务能不能做完取决于它 |
| 必须亲手写 | 工具设计：定义和执行分开、content 和 details 分开、截断、错误信息怎么写 | 2 | 模型通过工具描述和返回的文字"理解"世界，这部分直接影响模型表现 |
| 必须亲手写 | 事件驱动：核心只发事件，CLI 和 Web 都是对事件的 reduce | 2（T2.2）、3（T3.1、T3.2） | 决定了整个系统怎么分层 |
| 值得写 | 审批钩子、中断、插话 | 2、3、6 | agent 和人的交互协议 |
| 值得写 | 会话树（id / parentId、分支、从树上拼出上下文） | 4、5 | 事件溯源思路的具体应用 |
| 通用工程，可以快速过 | SSE 解析、HTTP 服务、扇出、断线重连、重试 | 1、3、4 | 学的是 Go 和 Web，不是 agent |
| 学习价值低，可以交给 Claude | bash 的 Windows 细节（进程树、GBK）、Responses 第二种协议、Inspector 和前端打磨 | 2、7、8 | 主要是体力活和平台适配 |

阶段 1 是 Claude 写的，所以建议补一个练习：对照 `anthropic-messages.ts` 读一遍 `ai/transform.go` 和 `ai/providers/anthropic/request.go`，或者删掉自己重写 `TransformMessages`，用现有测试验证。

最有效的几个练习：用 `gopi -raw` 看每一轮实际发出的请求；故意破坏一个不变量（例如不调用 `TransformMessages`）看真实 API 怎么报错；改工具的 description 或 system prompt，观察模型的行为变化。

相关：[docs/roadmap.md](../docs/roadmap.md)、[docs/learning-tasks.md](../docs/learning-tasks.md)、[agent-architecture.md](agent-architecture.md)

## 分工计划草案：Claude 写基础设施，用户只研究四个核心模块

> 2026-11-13 · 来源：用户要求"把通用工程和学习价值低的部分都写好，后面只研究 Agent Loop、Tool Use、Context、Event，做一个和 pi 效果一样好的 harness"

完整计划见 [docs/harness-plan.md](../docs/harness-plan.md)（草案，待确认）。要点：
- 两边通过五个固定接口接上：`ai.Provider`、`tools.Env`、线上事件格式（pi 的 JSON 事件流 + goPi 扩展）、`server.Runner`、`session.Store`。用户模块写好之前，用假实现跑通整条链路。
- **"效果一样好"主要取决于用户那四块里的文字和行为**：system prompt、工具描述、截断提示、错误信息、压缩提示词。pi 是 MIT 许可，可以直接移植这些文字（注明出处）。
- pi 的 `evals` 包主要评测文档，没有编码能力的基准，所以 goPi 要自己建一组小任务来量化效果，每改一处提示词或工具行为就跑一遍。

## 阶段 2 的阅读顺序：先看"要交付什么"，再看 pi 怎么做

> 2026-11-13 · 来源：用户问"批次 2 是要做什么？我接下来首先要看哪些源码，学什么东西？"

批次 2（Claude 做）：会话存储（A5）、Web 服务（A6）、React 前端的对话部分（A7）、CLI 接线和终端审批（A8）。做完后，用户的 agent 只要实现 `protocol.Runner`，CLI 和浏览器就都能用。批次 2 不阻塞用户：用户现在就可以写 agent，用 `faux` + `protocol.Check` 离线验收。

推荐顺序（大约 2500 行 TS，重点不到一半）：

1. **目标**：[docs/event-contract.md](../docs/event-contract.md) + `protocol/testdata/tools.jsonl`、`abort.jsonl`：一个正确的 agent 要发出什么。
2. **接口**：`protocol/protocol.go`（`Runner`、`RunIO`）、`ai/provider.go`、`ai/stream.go`（怎么消费事件流）、`ai/providers/faux/faux.go`（测试怎么写）。
3. **pi 的类型**：`study/03-agent-loop/types.ts` 的 `AgentTool`、`AgentToolResult`、`AgentEvent`、`AgentLoopConfig`。
4. **pi 的循环**（核心）：`study/03-agent-loop/agent-loop.ts`，按调用链读 `runLoop` → `streamAssistantResponse` → `executeToolCalls` → `executeToolCallsSequential` → `prepareToolCall` → `executePreparedToolCall` → `finalizeExecutedToolCall`，再看 `failToolCallsFromTruncatedMessage`。第一遍跳过 steering / follow-up / `prepareNextTurn` / 并行执行（阶段 6）。
5. **工具**：`study/04-tools/read.ts`、`write.ts`、`edit.ts` + `edit-diff.ts`（只看匹配和 CRLF/BOM，diff 已经提供）、`truncate.ts`、`bash.ts`（只看工具层，进程管理已经在 `tools/shell`）。
6. `agent.ts`（pi 的有状态外壳）可以最后看：它对应的是 goPi 的 server 会话运行时，由 Claude 在批次 2 写。

要学会的东西：一轮的边界和循环的终止条件；为什么错误要变成工具结果交还模型；事件发出的顺序和配对；工具结果里 content（给模型）和 details（给 UI）的分工；工具描述文字怎么写才能让模型用对。

## 八个阶段做完后，goPi 和 pi 在功能上还差什么

> 2026-11-15 · 来源：用户问"当前 goPi 还有什么问题，是否已经在功能上复刻 pi，后续怎么打磨"

检查结果：`go build/vet/test ./...` 和 `npm --prefix web test`（20 个）全部通过，代码里没有 TODO/FIXME。结论是**核心路径（ai → agent 循环 → 四个工具 → 会话/压缩/重试 → 插话/追加）已经按 pi 复刻**，差距集中在 coding-agent 外围的"产品功能"，分三类：

1. **故意不做**（已写在 CLAUDE.md）：TUI、Chat Completions、模型目录、轮次之间的压缩检查、`branch_summary`、树形浏览。
2. **pi 有、goPi 还没有，值得补**：
   - 用户消息带图片：`RunRequest` 只有 `Prompt`，server 的 prompt 只收 `text`，前端没有粘贴/上传图片（read 工具读图片已经支持，但不缩放，pi 会缩小大图，见 `tools/read.go`）。
   - `grep`/`find`/`ls` 三个只读工具（pi `core/tools/` 里有，默认不开，`--tools` 打开）。
   - skills 和提示词模板（`skills.ts`、`prompt-templates.ts`；`coding/resource_loader.go` 头注释里写了没移植）。
   - RPC 命令里的会话管理：新建/切换/fork/clone 会话、设置会话名、`clear_queue`、`abort_retry`、开关自动压缩/自动重试、`get_session_stats`、`export_html`（对照 `modes/rpc/rpc-mode.ts` 的 `case`）。
3. **只有 goPi 才需要解决的**：模型元数据（单价、是否支持图片）仍是 [open-questions.md](open-questions.md) 里未决的问题；`TestLiveSwitchProtocols` 从没对真实端点跑过；`contextWindow` 的默认值有两个（`config/providers.go` 里 pi 的 128000，旧格式迁移和环境变量那条路是 200000）。

**进展**（2026-11-15，同一天用户要求"补充实现这些功能和小问题"）：第 2 类全部补上了，第 3 类里的窗口默认值统一了、"能不能看图"有了来源；`TestLiveSwitchProtocols` 和单价仍然没有。实现时的取舍记在 [go-design.md](go-design.md#补齐-pi-的外围功能时的几个决定)，范围见 [docs/roadmap.md](../docs/roadmap.md) 的"补齐"一项。
