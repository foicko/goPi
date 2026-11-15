# 分工计划：Claude 写基础设施，用户研究核心

> 2026-11-13 · 来源：用户要求"把可以快速过掉的通用工程以及学习价值低的部分都写好，后面我只需要研究 Agent Loop、Tool Use、Context、Event。参照 pi 的实现，做一个和 pi 效果一样好的 harness"。
> 状态：用户确认（选 React；按默认接受下面三个待确认问题），批次 1 完成于 2026-11-13，之后的进度见下面 2026-11-14 那段。
>
> **2026-11-14 分工改变**：用户说"JS 的代码我实在看不太懂，我想直接学习 Go 版本的"。从这天起，下面"用户写"的四块也由 Claude 写，结构、函数名和行为与 pi 一一对应。用户通过带读 Go 代码来学习（`awesome-learning/gopi-tour/`）。本文其余部分保留原样，作为当时的记录；A1–A9 仍然是基础设施的清单。
>
> 2026-11-14 进度（8 个阶段都已完成）：
> - 已完成：A1（重试做在 agent 这一层，即 pi 的 auto-retry，等待时间参考响应头 `retry-after`，见 `ai.AssistantRetryDelay`）、A2（阶段 8）、A3（多个服务商，pi 的 models.json 形状；key 可以写 `$环境变量`；设置页面上"从接口获取模型列表"读端点的 `/models`；每个会话可以单独选模型）、A4、A5（阶段 4）、A6、A7（含阶段 7 的 Inspector；前端后来按 UI Hub 原型重做）、A8。
> - A3 和原计划的差别：`/models` 只在设置页面上按需去读，不在启动时自动补；读到的窗口大小会填进模型行，用户确认后保存。
> - 没做：A9（评测，`evals/` 不存在）。

## 一句话

Claude 先把"管道"全部铺好，并且每一段都能离线测试；用户写的四个核心模块通过几个固定的接口插进来。插进来之前，管道用假实现跑通；插进来之后，CLI、Web、会话、评测全部自动可用。

## 分工

### 用户写（学习的重点）

| 模块 | 内容 | 对应 pi |
|---|---|---|
| **Agent Loop** | `runLoop`：一轮、继续/停止、错误变成工具结果、`length` 截断、调用审批钩子、中断；之后是插话、追加、并行执行 | `agent-loop.ts`、`agent.ts` |
| **Event** | agent 的 Go 事件类型，以及它们到线上格式（pi 的 JSON 事件流）的转换 | `agent/types.ts` 的 `AgentEvent`、`json-event.ts` |
| **Tool Use** | read / write / edit / bash 四个工具本身：参数 schema、描述文字、执行逻辑、结果和错误信息怎么写、输出截断 | `core/tools/*.ts` |
| **Context** | system prompt、AGENTS.md 加载、`convertToLlm`、从会话树拼出上下文、压缩（阈值、摘要提示词、压缩后怎么拼）、token 估算、上下文溢出恢复 | `system-prompt.ts`、`resource-loader.ts`、`compaction/` |

### Claude 写（基础设施）

| 编号 | 模块 | 内容 |
|---|---|---|
| A1 | `ai` 补全 | `Provider` 接口和按协议的注册表；假 provider（测试用，对应 `faux.ts`）；重试（429 / 529 / 5xx / 网络错误，指数退避，遵守 `retry-after`）；工具参数的边流边宽松解析（`streaming-json.ts`）；工具参数的 JSON Schema 校验 |
| A2 | `ai/providers/openai` | Responses 协议完整实现，用已经录好的 testdata 测试 |
| A3 | 配置和模型元数据 | 配置文件（端点：协议类型 + baseUrl + key 的环境变量名；模型：id、上下文窗口、最大输出、是否支持思考），启动时尝试读端点的 `/models` 补全元数据（DeepSeek 会返回窗口大小） |
| A4 | `tools` 底层 | 执行环境接口（读写文件、列目录、执行命令）+ 本地实现 + 内存实现；命令执行：找 Git Bash、退回 PowerShell、超时、ctx 取消、**杀整棵进程树**（Windows Job Object / Unix 进程组）、GBK → UTF-8；生成 unified diff（给 edit 的 details 用） |
| A5 | `session` 存储 | 只追加的 JSONL、条目的 id / parentId、读取和索引、"从叶子走到根"的路径、会话文件放在哪里。**从路径拼出上下文**（哪些条目变成消息、压缩条目怎么替换）是 Context 的一部分，留给用户 |
| A6 | `server` | 与具体 agent 无关的会话运行时（事件日志、扇出、慢订阅者断开、`Last-Event-ID` 补发、刷新后取快照）；HTTP API；SSE；安全中间件；审批和中断的转发；静态资源 |
| A7 | `web` | 把原型移植成 React 应用并接上真实后端；审批弹窗；会话列表；模型和思考强度选择；Inspector（实际请求、原始 SSE、用量）。技术栈：React + TypeScript + Vite，构建产物用 `go:embed` 打包；状态是对事件的 `useReducer`；Markdown 用 react-markdown 渲染（不用 `innerHTML`，顺带解决原型的 XSS 风险）；依赖固定版本，不走 CDN |
| A8 | `cmd/gopi` | 打印模式和 Web 模式的命令行；终端里的审批确认；按线上格式的事件打印输出（CLI 和 Web 消费同一种事件） |
| A9 | 评测 | `evals/`：一组小任务（fixture 仓库 + 提示词 + 自动检查），无头运行 gopi，统计通过率、轮数、token、耗时，结果存档便于前后对比 |

## 接口：两边在哪里接上

这几个接口由 Claude 先定下来并写好测试，用户的模块实现或使用它们：

1. **`ai.Provider`**（Claude 定义，用户的 agent 使用）：`Stream(ctx, model, conversation, options) *ai.EventStream`，见 `ai/provider.go`；`ai.Registry` 按 `model.API` 分派。测试用 `ai/providers/faux`。
2. **`env.Env`**（`tools/env`，Claude 定义并实现，用户的工具使用）：文件读写、目录列表、执行命令（`shell.Request` → `shell.Result`，带流式输出回调）。工具测试用 `env.NewMemory`。
3. **线上事件格式**（按 pi 的 JSON 事件流 + goPi 的扩展，写成 `docs/event-contract.md` 和一组 golden 文件）：用户的 agent 发出的事件转换成这个格式后，server、Web、CLI、评测都只认它。**这是 Event 模块的验收标准**：用户实现后跑契约测试。
4. **`protocol.Runner`**（Claude 定义，用户的 agent 实现）：`Run(ctx, RunRequest, RunIO) error`。中断 = 取消 ctx；`RunIO.Emit` 交出事件，`RunIO.Approve` 阻塞等待审批。放在 `protocol` 而不是 `server`，因为 CLI 和评测也用它。server 不认识 agent 的内部类型。
5. **`session.Store`**（Claude 定义并实现，用户的 Context 模块使用）：追加条目、读取路径。

在用户的模块写好之前，Claude 用最简单的假实现（假 agent、假工具）把整条链路跑通，用户写好一个就替换一个。

## 怎样算"和 pi 效果一样好"

效果主要取决于用户那四块里的**文字和行为**，而不是基础设施：

- **直接移植 pi 的文字**（pi 是 MIT 许可，注明出处即可）：system prompt、每个工具的描述和参数说明、截断提示、错误信息、压缩摘要的提示词。
- **对齐 pi 的行为**：read 的 offset / limit 和截断方式；edit 的精确匹配和多处编辑；bash 的超时和输出截断；同一轮的多个工具调用并行执行；prompt caching 的位置；压缩阈值。
- **用评测说话**（A9）：pi 自己的 `evals` 包主要评测文档，没有编码能力的基准，所以 goPi 自己建一组任务。每改一处提示词或工具行为就跑一遍，看通过率和 token 有没有变好。条件允许时，同一组任务也可以用 npm 安装的 pi 跑一遍做对照（不用 `reference/` 里的源码）。

## 顺序

每一批都能单独提交、单独测试：

| 批次 | 内容 | 做完后用户能开始做什么 |
|---|---|---|
| 1 | A1 的 Provider 接口和假 provider、A4、线上事件契约（接口 3、4 的定义 + golden） | 立即开始写 Agent Loop、Event、四个工具 |
| 2 | A5、A6、A7 的对话部分、A8 | 用户的 agent 一实现 `Runner`，Web 和 CLI 就能用 |
| 3 | A1 的重试和 streaming-json、A3 | 日常使用不再因为 429 失败；模型元数据有了来源（Context 的压缩阈值要用） |
| 4 | A2、A7 的 Inspector、A9 | 能接第二种协议、能看每轮请求、能量化效果 |

## 对路线图和任务清单的影响（确认后再改）

- `docs/learning-tasks.md` 只保留用户的四个模块；已经列出的 T2.1（假 provider）、T2.4 的执行环境部分、T2.7 的进程管理部分、T3.x 的服务端部分改成"Claude 提供"。
- `docs/roadmap.md` 的阶段不变，每个阶段注明哪部分由 Claude 提供。
- CLAUDE.md 里"stages 0–1"那句改成按这个分工：基础设施（A1–A9）由 Claude 实现，四个核心模块由用户实现。

## 需要用户确认的事

1. 这个分工边界对不对？特别是：**会话树拼上下文**、**输出截断**、**token 估算**放在用户这边（都直接影响模型看到什么），**执行环境接口**和**进程管理**放在 Claude 这边。
2. 线上事件格式由 Claude 按 pi 的格式先定下来，用户的 Event 模块去实现它。这样可以吗？还是想自己设计事件，再让基础设施去适配？
3. 允许引入的依赖：JSON Schema 校验库（例如 `santhosh-tekuri/jsonschema`）。GBK 解码打算直接调 Windows API，不引入依赖。
   - 实际：用了 `santhosh-tekuri/jsonschema/v6`；GBK 解码改用 `golang.org/x/text`（它本来就是 jsonschema 的间接依赖，而且跨平台可测），Job Object 用 `golang.org/x/sys/windows`。

## 批次 1 交付清单（2026-11-13）

| 位置 | 内容 |
|---|---|
| `ai/provider.go` | `Provider` 接口、`ProviderFunc`、`Registry`、`ErrorStream` |
| `ai/providers/faux` | 脚本化假 provider：`Reply`/`Text`/`Thinking`/`ToolCall`/`Truncated`/`Error`，分块流式输出、响应 ctx 取消、记录每次收到的上下文 |
| `ai/validate.go` | `ValidateToolCall` / `ValidateToolArguments`：JSON Schema 校验 + pi 的宽松类型转换，错误信息格式同 pi |
| `tools/shell` | 找 shell（Git Bash → PowerShell）、超时、取消时杀整棵进程树、流式输出、GBK 解码、去 ANSI、输出上限 |
| `tools/env` | `Env` 接口、`Local`、`Memory` |
| `tools/diff` | 手写 Myers 行 diff；`Display`（pi 的展示格式）和 `Unified`（标准 patch） |
| `protocol` | 事件类型常量、`Runner` / `RunIO` / `Envelope` / `Recorder`、`Check` / `CheckStream`，`testdata/*.jsonl` 五个 golden 事件流 |
| `docs/event-contract.md` | 线上事件契约全文 |
