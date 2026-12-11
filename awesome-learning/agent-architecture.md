# Agent 架构

## agent 核心只做两件事：发出事件、接收命令

> 2026-11-12 · 来源：确定 goPi 改用 Web UI 时的设计讨论

agent 核心（`agent/`）不引用任何 HTTP 或 UI 代码，对外只有两个接口：
- **事件**：agent_start、turn_start、message_*、tool_execution_* ……
- **命令**：prompt、steer、follow-up、abort、approve

CLI 打印模式、JSON 模式、RPC 模式和 Web UI，都只是套在核心外面的**适配器**。pi 的文档里明确写了：

> All interfaces use the same agent and session mechanisms.

这样分层有三个好处：
- 核心不依赖 UI 就能测试（配合假 provider）；
- 接入新界面不需要改核心；
- 事件流可以原样持久化或重放。

相关：`study/00-overview/how-pi-works.md` 第 35–39 行，`study/05-event-protocol/`

## "一轮（turn）"的定义

> 2026-11-13 · 来源：阅读 study/00-overview

一轮 = 一次 assistant 回复 + 执行其中所有的工具调用 + 记录结果。只要还有工具结果或排队消息需要发给模型，就开始下一轮；没有了，这次运行（run）就结束。

```
拼请求（system prompt + active branch + 工具定义 + 模型参数）
  → provider 流式返回 assistant 消息
  → 记录消息 → 执行工具 → 记录工具结果      = 一轮
  → 需要继续？ 是：下一轮　否：结束运行
```

相关：`study/03-agent-loop/agent-loop.ts` 里的 `runLoop`

## 插话（steering）、追加（follow-up）、中断（abort）的区别

> 2026-11-13 · 来源：阅读 study/00-overview

| | 什么时候生效 | 用户的意思 |
|---|---|---|
| 插话 | 当前这一轮的 assistant 回复结束后，马上插进对话 | "等等，换个方向" |
| 追加 | agent 把手头的活全部做完以后 | "做完之后再帮我做这个" |
| 中断 | 立刻停止当前运行，排队中的消息退回输入框 | "停！" |

在 Web 原型里可以体验：运行中按 Enter 是插话，Alt+Enter 是追加，Esc 是中断。

相关：`study/00-overview/how-pi-works.md` 第 13 行，`study/03-agent-loop/types.ts` 里 `getSteeringMessages` / `getFollowUpMessages` 的注释

## 存下来的 ≠ 发给模型的：每一轮都要调用 `convertToLlm`

> 2026-11-13 · 来源：阅读 study/00-overview

会话里存的是 `AgentMessage`（可以包含 bashExecution、custom、压缩摘要等应用自己的消息），模型只认识 user、assistant、toolResult。所以**每一轮发请求之前**，都要把 `AgentMessage[]` 转换成 `Message[]`。

为什么不在保存时就转换好？
- 同一份历史在不同场景下要转成不同的样子：换了模型、压缩以后、`excludeFromContext` 的消息被排除时；
- 原始记录要保留完整信息（比如 `details`），转换时才决定发什么。

相关：`study/03-agent-loop/agent-loop.ts` 里 `streamAssistantResponse` 对 `convertToLlm` 的调用，`study/06-session/messages.ts` 的 `convertToLlm`，`study/00-overview/message-types.md` 第 218、235 行

## 会话是一棵树；压缩不删除数据

> 2026-11-13 · 来源：阅读 study/00-overview

- 每条记录有 `id` 和 `parentId`。从根节点到当前节点的路径叫 active branch，下一次请求用的历史就是这条路径。从历史中某条消息重新开始，会产生一条新分支，旧分支不会被删掉。
- 压缩是在树上插入一条摘要记录，之后的请求用摘要代替更早的消息，原来的记录仍然留在树上。所以**压缩只改变"怎么从树里拼出上下文"，不改变存储本身**。

相关：`study/06-session/session-format.md`，`study/08-context-management/compaction.md`

## SystemMessage 也作为消息记录，按顺序回放得到当前状态

> 2026-11-13 · 来源：阅读 study/00-overview/message-types.md

pi 比较新的设计：system prompt 的增删改、工具的增减，都作为 `SystemMessage` 记录在历史里，按顺序回放就能得到当前状态。这就是事件溯源的思路。goPi 的第一版可以先把 system prompt 当成请求里的一个字段，到阶段 5（上下文管理）再考虑要不要改。

相关：`study/00-overview/message-types.md` 第 94–107 行

## Agent 自己的状态也是 reduce(事件)

> 2026-11-13 · 来源：给 study/03-agent-loop/agent.ts 加注释时

`Agent.processEvents` 先根据事件更新自己的状态，再把事件转发给订阅者：
- `message_end` 时把消息追加进 `state.messages`。这是对话记录**唯一的写入点**；
- `message_start` / `message_update` 时记录 `streamingMessage`；
- `tool_execution_*` 时维护正在执行的工具集合。

交给循环的是消息数组的拷贝，循环往里追加的东西不会直接改动 state。所以 Agent 的状态和 Web UI 的状态是用同一种方式得到的：都是对同一串事件做 reduce。会话持久化也一样，在 `message_end` 时调用 `appendMessage` 就行。

相关：`study/03-agent-loop/agent.ts` 的 `processEvents`、`createContextSnapshot`

## 并行执行工具：审批串行，执行并发，结果按原顺序

> 2026-11-13 · 来源：给 study/03-agent-loop/agent-loop.ts 加注释时

`executeToolCallsParallel` 的做法：
1. **准备阶段串行**（查找工具、校验参数、`beforeToolCall` 审批）：不会同时弹出好几个审批框；
2. 准备好的调用包成闭包，用 `Promise.all` 并发执行；
3. `tool_execution_end` 按**完成顺序**发出（UI 能尽早显示结果）；toolResult 消息按**模型给出的顺序**追加（历史记录是确定的）；
4. 对同一个文件的写操作，再由 `withFileMutationQueue` 串行化。

Go 版本：准备阶段用普通 for 循环；执行阶段用 `errgroup` 或 `WaitGroup`，结果按下标写进切片。

相关：`study/03-agent-loop/agent-loop.ts` 的 `executeToolCallsParallel`、`prepareToolCall`；`study/04-tools/file-mutation-queue.ts`

## pi 没有内置沙盒：安全边界交给操作系统，工具留好"换执行环境"的口子

> 2026-11-13 · 来源：用户问"Pi 有做沙盒吗"

**结论：pi 本体故意不做沙盒，也没有内置的权限系统。** 工具以启动 pi 的那个用户的全部权限运行，默认也不会在每次调用工具前请求确认。`SECURITY.md` 把"没有沙盒"、提示注入、在不可信仓库里工作都列为不属于安全漏洞的情况。理由是提示注入防不住（`AGENTS.md`、代码注释都能注入），所以靠"看着它跑"或审查改动都不算安全边界，真正的边界只能来自操作系统或虚拟化。

pi 提供的是**三层可选手段**，都不在核心里：

| 层次 | 做法 | 出处 |
|---|---|---|
| 隔离整个进程 | 把整个 pi 放进 Docker、Docker Sandboxes 或 OpenShell 里跑 | `reference/pi-mono/packages/coding-agent/docs/containerization.md` |
| 只隔离工具 | Gondolin 扩展把内置工具路由进本地 micro-VM（QEMU），pi 本身和凭据留在宿主机 | `examples/extensions/gondolin/index.ts` |
| 拦截危险调用 | 扩展监听 `tool_call` 事件并返回 `{ block: true }`，比如按正则拦截 `rm -rf`/`sudo`，或禁止写 `.env`、`.git/` | `examples/extensions/permission-gate.ts`、`protected-paths.ts` |
| 项目信任 | 只决定是否加载项目里的 `.pi/` 扩展和设置，**不限制工具能访问什么**；`AGENTS.md` 不管信不信任都会加载 | `docs/security.md` |

（另外：`src/bun/restore-sandbox-env.ts` 只是 Bun 在沙盒里跑时 `process.env` 为空的兼容补丁，不是沙盒功能；codemode 的 QuickJS 沙盒属于可选扩展，goPi 不做。）

**能实现"只隔离工具"，靠的是工具的 `*Operations` 接口**：`createBashTool`、`createReadTool` 等都接受 `operations` 参数（`BashOperations`、`ReadOperations`……），默认是本地实现。Gondolin 只是换了一套把操作转发进 VM 的实现，工具的参数校验、截断、返回格式都不用动。

**对 goPi 的启示**：
- 同样不做沙盒，但工具从一开始就通过一个小的执行环境接口（`Exec`、`ReadFile`、`WriteFile`……）去碰系统，以后要接容器或 VM 只需换实现。这就是 CLAUDE.md 里"execution-environment interface"的用意。
- 拦截危险调用就是 agent 的 `beforeToolCall` 钩子；goPi 的命令行确认（阶段 2）和 Web 审批弹窗（阶段 3）是同一个机制。
- 不要把审批和项目信任当成安全边界，它们只是减少误操作。
- Web 层的 127.0.0.1 + token + Origin 校验防的是"别的网页借你的浏览器调用 bash"，和沙盒是两回事（见 [webui-design.md](webui-design.md)）。

相关：`study/04-tools/bash.ts` 的 `BashOperations`、`study/04-tools/read.ts` 的 `ReadOperations`、`study/03-agent-loop/agent-loop.ts` 的 `prepareToolCall`（`beforeToolCall`）

## 事件契约就是 agent 的验收标准：把"容易犯的错"写成可执行的检查

> 2026-11-13 · 来源：用户要求"基础设施由 Claude 写，自己只研究 Agent Loop、Tool Use、Context、Event"，批次 1 定下事件契约时

用户的 agent 和 Claude 写的 server / CLI / Web 之间只隔着一份事件契约（[docs/event-contract.md](../docs/event-contract.md)）。为了让两边能各自开发，契约写成了可执行的检查 `protocol.Check`，再配一组 golden 事件流（`protocol/testdata/*.jsonl`）。`check_test.go` 里的每个变异测试都对应一个实现 agent 时容易犯的错误：

| 错误 | 后果 |
|---|---|
| 中断后某个 tool_use 没有 toolResult | 下一次请求 400（最常见） |
| toolResult 消息发在 `tool_execution_end` 之前 | UI 先看到结果、后看到工具结束 |
| 被拒绝的工具 `isError: false` | 模型以为执行成功 |
| `start` / `done` 混进 `message_update` | 前端重复建消息，或者提前结束 |
| `contentIndex` 跳号、块没结束就开始下一块 | 前端按下标拼内容时错位 |
| `agent_end.messages` 漏了消息 | 会话保存时丢消息 |

两个设计选择：
- **审批事件由运行时发，不由 agent 发**：agent 只调用 `RunIO.Approve` 并等结果；"什么时候问用户、用户怎么回答、always 记在哪里"是运行时（Web 或 CLI）的事。这样 agent 不需要知道审批是弹窗还是终端 y/n。
- **`Check` 拒绝未登记的事件类型**：加新事件必须先改契约文档，避免前后端各自加字段。

相关：[protocol/check.go](../protocol/check.go)、[protocol/check_test.go](../protocol/check_test.go)

## 插话和追加：两个检查点，两层队列

> 2026-11-14 · 来源：实现阶段 6（pi 的 agent-loop.ts `runLoop`、agent.ts `continue`、agent-session.ts `_queueSteer` / `_queueFollowUp`）。三者的区别见上面的"插话、追加、中断的区别"，Web 界面的按键和原型一样（Enter / Alt+Enter / Esc）。

**送进对话的时机**由 agent 循环决定（[agent/loop.go](../agent/loop.go) 的 `runLoop`）：

| | 检查点 | 送进去之后 |
|---|---|---|
| 插话（steer） | 循环开头一次，之后每个回合的工具都执行完之后 | 作为用户消息开始下一回合：模型先看到工具结果，再看到插话 |
| 追加（follow-up） | 内层循环本来要结束时（模型不再调工具、也没有插话） | 外层循环再转一圈，就像用户在 agent 停下后马上又发了一条 |

插话不会打断正在执行的工具，也不会打断正在流式输出的回复：这一回合照常做完，所以不会留下没有结果的工具调用。想立刻停下要用"中断"。

**两层队列**：`agent.Agent` 里的 `pendingMessageQueue` 是真正会被循环取走的消息；`AgentSession.queued` 只是给界面看的文字列表。消息被循环送进对话时 agent 发出它的 `message_start`，`AgentSession` 看到这条用户消息就把它从显示列表里去掉，发 `queue_update`。pi 用 `indexOf(text)` 认消息；goPi 用消息指针，两条文字一样的插话也不会认错。

**最容易漏的竞态：消息到得太晚**。循环过了最后一个检查点、正在发 `agent_end` 时到来的插话，会一直留在 agent 的队列里。pi 把它留给下一次 prompt；goPi 在 `AgentSession.Run` 返回之前再看一次（`closeQueue`），还有就 `Continue` 一次（`Agent.Continue` 在最后一条是 assistant 时取队列，对应 pi 的 `continue` 的同名分支），并且"检查还有没有"和"关上队列"放在同一把锁里，之后再来的消息会收到 `ErrNotRunning`。server 收到 `ErrNotRunning` 时等这次操作结束（`Session.done`）再把消息当作新的 prompt 发出，所以不管多晚到，消息都不会丢。

**中断时**：排着队的消息不送了（pi 的循环在中断后也不看队列），`AgentSession` 清空两层队列，`queue_update.discarded` 带回它们的文字，界面上出现一行提示和"放回输入框"按钮。没有直接改输入框，是因为打开页面时事件会整段重放，自动改输入框会把很久以前丢掉的消息又塞回来。

相关：[coding/agent_session_queue.go](../coding/agent_session_queue.go)、[server/session.go](../server/session.go) 的 `Queue`、[docs/event-contract.md](../docs/event-contract.md) 规则 30

## goPi 的 system prompt：内容和 pi 一样，"分段增量更新"没有移植

> 2026-11-15 · 来源：用户问 goPi 的系统提示词是怎么设计的、和 pi 是否一样

**相同的部分**（[coding/system_prompt.go](../coding/system_prompt.go) 逐函数对应 pi 的 `system-prompt.ts`）：提示词由有序的"段"组成，`preamble` 不加标签，其余每段包在同名标签里，段之间空一行。顺序是 preamble → `<tools>`（每个启用工具一行，文字来自工具自己的 `Snippet`，末尾 "Additional tools may be available."）→ `<rules>`（`buildRules`：没有 grep/find/ls 时先加"用 bash/PowerShell 做文件操作"，再加各工具的 `Guidelines`、额外规则，最后两条通用规则，去重）→ `<addendum>` → `<project_context>`（AGENTS.md/CLAUDE.md，包在 `<project_instructions path=…>` 里）→ `<skills>` → `<cwd>`（统一成正斜杠）。英文原文照抄，只把 "inside pi" 改成 "inside goPi"。

**有意不同**：
- 没有 `<docs>` 段（指向 pi 自己的文档，goPi 没有）。
- 只有 PowerShell 时 goPi 仍列出技能（pi 只认 read/bash）。

**没有移植**：
- pi 把 system prompt 存成会话历史里的 `SystemMessage`（`sections`），变化时用 `diffSystemPromptSections` 只发改了的段（`renderSystemMessageUpdate`："Updated system prompt section …"），这正是分段加标签的用途。goPi 把它当成 agent 状态里的一个字符串（`Agent.SetSystemPrompt`），重载说明文件时整段重建，下一次请求生效，不写进会话文件。
- `forceSystemPrompt`（扩展整体替换）、`hiddenTools`、自定义 `sections`：都是 pi 扩展系统用的，goPi 没有扩展。
- `CustomPrompt`、`AppendSystemPrompt` 字段在，但命令行和设置都还没有入口（pi 有 `--system-prompt`/`--append-system-prompt` 和 SYSTEM.md/APPEND_SYSTEM.md）。

### 追问：分段增量更新难不难做？

> 2026-11-15 · 来源：用户问分段增量更新实现起来复杂吗

pi 的链路（只读了代码，没有移植）：`AgentSession._preparePromptAndToolLoadout` 用 `diffSystemPromptSections` 比较"历史里回放出的当前各段"（`getCurrentSystemMessage`，`ai/src/utils/transcript.ts`）和新算出的各段，有变化就往历史里追加一条 `role: "system"` 的 `SystemMessage`（只带改了的段，`null` 表示删除；还能带 `toolsAdded`/`toolsRemoved`）。发请求时 `resolveTranscript` 看模型的 `compat.supportsMidConvoSystemMessages`：
- **false（自定义模型的默认值）**：`collapseSystemMessages` 把所有系统消息合成开头的一条完整提示词——发出去的请求和 goPi 现在"整段重建"**完全一样**。
- **true**（pi 的模型目录给官方 Anthropic、OpenAI、DeepSeek 等打开）：更新留在原位，渲染成 "Updated system prompt section …"。好处是**提示词缓存**：开头的 system 一改，整个缓存前缀作废；把更新追加在末尾，前面的缓存还能命中。

在 goPi 里做要动的地方：`ai` 加 `SystemMessage` 角色（JSON 分派、`TransformMessages` 在工具调用未结束时暂存它）；两个 provider 各写"合并 / 原位"两种发法；模型设置加一个能力开关（goPi 没有模型目录）；`session` 存取系统消息、恢复时回放；压缩切点和摘要要跳过它；agent 循环处理排队的系统消息；事件契约、golden 流、前端 reducer。工具定义的增删（`tool_addition` 块）是更大的一块，可以不做。大约是阶段 5 压缩那样的规模，跨 6–8 个包。

结论：goPi 的提示词只在重载 AGENTS.md / 技能时才变，变得很少；不开能力开关时请求和现在一模一样，收益只在"中途改提示词 + 支持的服务商"时的缓存命中。暂时不值得做。

### 追问：自定义 / 追加系统提示词是中途插进对话的吗？

> 2026-11-15 · 来源：用户问自定义和追加系统提示词是对话中途追加，还是在原来的提示词上追加、只在开头用

都不是对话中途的消息，而是**系统提示词本身的一部分**，从第一次请求起每次都在开头发送：
- **自定义**（pi 的 `--system-prompt <文字|文件>`，或 `.pi/SYSTEM.md`，项目的优先于全局的）：替换开场白，同时去掉 `<tools>` 和 `<rules>` 两段；`<addendum>`、`<project_context>`、`<skills>`、`<cwd>` 照常保留（`buildSystemPromptSections` 的 `customPrompt` 分支，goPi 同）。
- **追加**（`--append-system-prompt <文字|文件>`，可以给多次，用空行拼接；或 `.pi/APPEND_SYSTEM.md`）：放进 `<addendum>` 段，位置在规则之后、项目说明之前，默认内容一字不少。
- 来源在启动时读（`resource-loader.ts` 的 `discoverSystemPromptFile` / `discoverAppendSystemPromptFile`），`/reload` 时重读。只有这时提示词才会变；变了以后就是上面"分段增量更新"那条路：模型支持中途系统消息时发 "Updated system prompt section "addendum"…"，否则合并回开头。
- goPi：`coding.Options.AppendSystemPrompt` 和 `SystemPromptOptions.CustomPrompt` 字段都在，但没有命令行参数、设置项或 SYSTEM.md 文件去填它们。

### 后续：goPi 加上了自定义 / 追加 system prompt 的入口

> 2026-11-15 · 来源：用户说"如果已经实现了功能，就写一下入口吧"

移植了 pi 的入口（[coding/system_prompt_files.go](../coding/system_prompt_files.go)）：命令行 `-system-prompt <文字|文件>`、`-append-system-prompt <文字|文件>`（可以写多次，Go 里用实现了 `flag.Value` 的 `stringList`）；没写时找 `<cwd>/.gopi/SYSTEM.md` / `APPEND_SYSTEM.md`，再找 `<用户配置目录>/gopi/` 下同名文件。参数"是存在的文件就读文件，否则当文字"是 pi 的 `resolvePromptInput`。和 pi 的差别：pi 只在项目受信任时读 `.pi/` 里的文件，goPi 没有信任机制，直接读。它们由 `LoadResources` 一起读，所以 Web 的"重新读取项目资源"改了文件也会生效；启动时 Web 模式会打印用了哪些。测试：[coding/system_prompt_files_test.go](../coding/system_prompt_files_test.go)。

## 怎么检查"核心功能还有没有问题"：读代码 + 真实端到端冒烟

> 2026-11-18 · 来源：用户问"核心功能还有问题吗"

做法分三层，每层回答不同的问题：

1. **单元测试和覆盖率**（`go test -race -count=1 -cover ./...`）：agent、coding、tools、ai 都在 80% 左右，中断（流式中、审批中、工具执行中）、截断的工具调用、重试、压缩、插话/追加都有专门的测试（[agent/agent_test.go](../agent/agent_test.go)、[coding/agent_session_test.go](../coding/agent_session_test.go)）。`cmd/gopi` 只有 25%，接线代码主要靠下面的端到端检查。
2. **读关键路径**：[agent/loop.go](../agent/loop.go) 的三个退出条件、[agent/tool_execution.go](../agent/tool_execution.go) 的"每个工具调用都有结果"、[coding/agent_session.go](../coding/agent_session.go) 的 `Run` 里"重试 → 压缩 → 送迟到的队列消息"三层循环。这次没发现会出错的地方。
3. **真实模型冒烟**（用 DeepSeek，会话放在临时目录）：
   - 打印模式 `-no-session -yes -json`：写文件、改 CRLF 文件（`\r\n` 保留）、bash 输出中文、读文件，把输出交给 `cmd/eventcheck` 检查，结果符合契约。
   - Web 模式走 HTTP：`/api/auth` 换 cookie → 建会话 → 订阅 SSE → prompt 让它 `sleep 30` → `approve`（decision 是 `once` / `always` / `deny`）→ 5 秒后 `abort`。结果：`sleep` 进程立刻被杀掉（Job Object），工具结果是 `Command aborted`，紧接着再发一条消息，模型正常回答，说明孤立的 tool_use 没有留下，下一次请求没有 400。

还没覆盖到的：OpenAI Responses 中途切换协议的真实测试（`TestLiveSwitchProtocols`），以及 pi 的"两个回合之间检查压缩"（没移植，一次运行里上下文超长只能靠"超长 → 压缩 → 重试一次"兜底）。

## RPC 模式：把 agent 当成一个用 stdin/stdout 控制的子进程

> 2026-12-10 · 问题："RPC 模式是啥？"（讨论桌面端用 GPUI 做界面、Go 做后端时提出）

pi 的 RPC 模式（`pi --mode rpc`，代码在 `modes/rpc/rpc-mode.ts`，中文文档见 [study/05-event-protocol/rpc.md](../study/05-event-protocol/rpc.md)）让 agent 作为长期运行的子进程，宿主程序往它的 **stdin 写命令**、从它的 **stdout 读回应和事件**，每条记录是一行 JSON（JSONL，只按 `\n` 切分）：

- 命令：`{"id":"req-1","type":"prompt","message":"..."}`，另有 `steer`、`follow_up`、`abort`、`compact`、`set_model`、`fork`、`get_messages`、`get_session_stats` 等约 30 种（`rpc-mode.ts` 里的 `switch`）。
- 回应：`{"id":"req-1","type":"response","command":"prompt","success":true,...}`，按 `id` 对应命令（命令是异步处理的，不能按顺序对）。`prompt` 成功只表示"已接受"，要等 `agent_settled` 才算做完。
- 事件：和 Web 的 SSE、`-json` 输出是同一套事件（见 [docs/event-contract.md](../docs/event-contract.md)），没有 id。
- stdout 只放协议记录，日志一律写 stderr。

它和 goPi 现有入口的关系：本质上就是 **把 Web 模式的 "POST 命令 + SSE 事件" 换成 "stdin 命令 + stdout 事件"**，核心（`protocol.Runner`）完全不变，又一个"适配器"。比 HTTP 少了端口、token、Origin 校验，生命周期跟着父进程走，适合 IDE 插件和桌面壳（例如 Rust/GPUI 界面 + Go 后端）。goPi 现在只有单向的 `-json`（只出事件、不收命令）；移植时还要加 goPi 特有的 `approve` 命令（pi 没有工具审批，`tool_approval_request` 是 goPi 的事件）。

**2026-12-10 更新：已移植**（`gopi -rpc`，代码在 [rpc/](../rpc/)，说明在 [docs/rpc.md](../docs/rpc.md)，分支 `rpc-mode`、回退标签 `pre-rpc-mode`）。移植时做的几个决定：

- **命令按到达顺序同步处理，只有要等的命令放进 goroutine**（`rpc/mode.go` 的 `Run` / `later`）。pi 是 Node，每行 `void handleInputLine(line)` 并发跑；Go 里如果每条命令一个 goroutine，`prompt` 后面紧跟的 `steer` 可能先执行、变成另一次 prompt。所以 `prompt` 的"开始运行"是同步的，`abort`（要等空闲）、`compact`（要等结果）这类才异步回复。否则 `compact` 阻塞主循环时 `abort` 就进不来。
- **事件不带 Envelope**，和 pi 一样直接写事件对象：没有断线重连，就不需要 `id`；而且回应的 `id` 是命令的字符串 id，两个 `id` 放在同一层会混淆。代价是 `cmd/eventcheck` 要先包一层再检查。
- **启动和换会话后发 `session_loaded`**（pi 没有）：客户端可以直接复用 Web 前端"界面 = reduce(事件)"的写法，不用再调 `get_messages`。
- **`fork` / `branch` 用条目 ID**（沿用 pi 的接口），在 RPC 层换成用户消息的 timestamp 再调 `protocol.Forker` / `Brancher`（它们为 Web 设计，Web 前端只拿得到消息）。
- **背压不用专门写**：Go 往管道写满时 `Write` 会阻塞，agent 的 `Emit` 跟着阻塞，等价于 pi 的 `waitForRawStdoutBackpressure`。
- **保护 stdout**：`cmd/gopi/rpc.go` 把 `os.Stdout` 换成 stderr，真正的 stdout 只交给 `rpc.Run`（pi 的 `takeOverStdout`）。

## 多个文件夹作为工作区：一个文件夹一个 agent 进程（2026-12-10）

**问题**：桌面端要像 Codex、Claude 那样添加多个文件夹作为工作区，后端怎么组织？（同时用户把 deepseek-harness 定为 pi 之外的第二个指导项目，规则写在 CLAUDE.md。）

- **决定：一个工作区 = 一个文件夹 = 一个 `gopi -rpc -cwd <文件夹>` 子进程**，工作区列表由桌面端自己存（`desktop.json`），模型和服务商仍用 gopi 的 `settings.json`。理由：gopi 的工具环境、AGENTS.md、技能、会话目录全都按 cwd 决定，固定一个 cwd 的进程不用改 RPC；不同工作区天然隔离、可以同时运行，一个崩溃不影响其他。代价是每个打开的工作区约 13 MB，所以按需启动、空闲 10 分钟关闭。
- **另一种做法**（没选）：一个进程服务多个工作区，命令带 `cwd`。要把 `rpc.Run` 改成多会话、多 cwd，基本等于在 RPC 里再写一个 `server.SessionStore`，对原型来说太重。
- **借鉴 deepseek-harness（dsh）的两点**：会话固定一个目录、只有宿主（用户）能改、模型没有换目录的工具（dsh `docs/subsystems/working-directory.md`，goPi 的会话本来就按 cwd 分目录存）；桌面宿主拥有 agent 子进程，等它的第一条就绪记录（goPi 里就是 `session_loaded`）再标记工作区可用。dsh 的 Cordis 插件框架不借鉴：对 goPi 太重。
- dsh 自己的文档没写一个服务进程是否服务多个工作区（见 [docs/desktop-prototype.md](../docs/desktop-prototype.md) 第 2 节和 [open-questions.md](open-questions.md)）。
