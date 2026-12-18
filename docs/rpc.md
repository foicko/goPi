# RPC 模式（`gopi -rpc`）

> 入口在 [cmd/gopi](../cmd/gopi/)。[mode.go](../rpc/mode.go) 负责命令分发与并发控制，[sessions.go](../rpc/sessions.go) 负责会话切换和分支，[history.go](../rpc/history.go) 负责历史读取与分页，[settings.go](../rpc/settings.go) 负责设置命令。
> pi 的原文档：`reference/pi-mono/packages/coding-agent/docs/rpc.md`。本文只写 goPi 的用法和与 pi 的差别。

直接在 Go 进程中嵌入 RPC 时，`rpc.Options.Runner` 和 `rpc.Host` 的会话方法使用 `coding.Runtime`。普通会话可直接传入 `*coding.AgentSession`。支持切换模型的实现还需提供 `protocol.ModelSelector`。通过 stdin/stdout 通信的客户端无需适配这些 Go 接口。

RPC 模式把 gopi 当成一个长期运行的子进程：宿主程序（桌面端界面、IDE 插件……）往它的 **stdin 写命令**，从 **stdout 读回应和事件**。子进程的生命周期由宿主管理。

```bash
gopi -rpc                      # 新建会话（保存到默认会话目录）
gopi -rpc -c                   # 接着这个工作目录最近的会话
gopi -rpc -no-session          # 不保存
gopi -rpc -demo                # 假模型，不联网
gopi -rpc -cwd D:\proj -tools read,bash,edit,write,grep,find,ls
```

其他参数包括 `-model`、`-settings`、`-session-dir`、`-system-prompt`、`-yes` 等。缺 API key 时照常启动，运行会以 `agent_settled.errorMessage` 报错。

## 记录格式

- 每条记录是一行 JSON，以 `\n` 结尾；只按 `\n` 切分，行尾的 `\r` 会被去掉。一行没有长度上限（可以带 base64 图片）。
- stdout 只放协议记录；日志、诊断（`-raw` 的请求体等）都写到 stderr。
- 三类记录：

| 方向 | 记录 | 说明 |
|---|---|---|
| stdin | 命令 `{"id"?: string, "type": "...", ...}` | `id` 可选，回应里原样带回 |
| stdout | 回应 `{"id"?, "type":"response", "command", "success", "data"?, "error"?}` | 命令是异步处理的，按 `id` 对应，不要按顺序对 |
| stdout | 事件 `{"type":"agent_start", ...}` | 和 [event-contract.md](event-contract.md) 是同一套事件，**但没有 Envelope 外层**（和 pi 一样直接是事件对象） |

解析失败的行回 `{"type":"response","command":"parse","success":false,"error":"Failed to parse command: …"}`。

## 生命周期

1. 启动后第一条输出是 `session_loaded`（goPi 增加，pi 没有）：默认带着当前会话的全部消息。换了会话（`new_session`、`switch_session`、`fork`、`clone`、`branch`）之后也会发。客户端用该事件重建会话界面。
2. `prompt` 的回应只表示"已接受"（`disposition: "started"`），之后事件流式到来；**等到 `agent_settled` 才算做完**（中间可能有自动重试、压缩、插话、追加）。
3. 一次只能有一个操作（运行或手动压缩）。运行中再发 `prompt` 要写 `streamingBehavior: "steer" | "followUp"`，否则报错。
4. 工具审批（goPi 增加）：需要审批时发 `tool_approval_request` 事件，客户端回 `approve` 命令；`-yes` 或设置里的 Turbo 模式不问，`auto_edit` 模式不问工作区内的 write / edit（越出工作区、`..`、`.git` 和符号链接指向外面时仍然问）。审批的"总是允许"只在当前会话里有效，换会话后重新问。
5. 向用户提问（goPi 增加）：模型调用 `ask_user` 时发 `user_question` 事件，客户端回 `answer` 命令；中断运行等于放弃回答。
6. 后台命令（goPi 增加）：bash 超过让出时间（30 秒，演示模式 3 秒）还没结束时，工具先返回已有输出和 `bgN`，命令留在后台继续跑，模型用 `process` 工具 `wait` / `stop` / `list`。后台命令属于 gopi 进程，进程退出时一起结束（Windows 上靠 Job Object）。
7. 会话标题（goPi 增加）：开启 `sessionTitles` 时，会话第一次运行结束后后台请求一次当前模型，生成不超过 40 字的标题，写进会话文件并发 `session_renamed`。手动命名过、或者期间切换了会话时放弃。演示模式不生成。
8. 关闭 stdin 或收到退出信号后，后端中断当前操作，等待运行和未完成命令结束，然后尝试补写会话。补写失败会写入 stderr 并以非零状态退出。需要保留重试机会的客户端应先发送 `prepare_close`，收到成功回应后再关闭 stdin。

## 命令

| 命令 | 参数 | `data` | 说明 |
|---|---|---|---|
| `prompt` | `message`, `images?`, `streamingBehavior?` | `{disposition}` | 空闲时 `started`；运行中带 `streamingBehavior` 时 `queued` |
| `steer` / `follow_up` | `message`, `images?` | `{disposition}` | 运行中 `queued`；**空闲时直接开始一次运行，`started`**（pi 会排队） |
| `abort` | | | 中断，等会话空闲后才回复 |
| `prepare_close` | `cancelRunning?`、`checkOnly?` | | `checkOnly: true` 优先，仅检查空闲会话能否补写，不中断任务。 等待收尾并补写记录。默认拒绝关闭正在运行的会话。显式传入 `true` 时先中断任务。命令本身不退出进程，失败时保留当前会话 |
| `clear_queue` | | `{steering, followUp}` | 返回实际撤回的插话和追加消息。准备下一轮上下文时仍可撤回 |
| `history_page` | `historyId`、`before` | 历史页 | 读取更早的消息 |
| `history_detail` | `historyId`、`index` | `{content}` | 加载图片或工具结果 |
| `fork_for_edit` | `entryId` 或 `editTimestamp` | `{text, images}` | 切换到分支并返回待编辑的消息 |
| `export_markdown` | | `{markdown}` | 导出当前分支 |
| `manage_session` | `sessionId`、`action` | 导出时返回 `{markdown}` | 按工作区会话 ID 操作，无需切换。支持 rename（传 name）、archive（传 archived）、export。非当前会话的 rename / archive 直接校验头链并追加元数据行，不解码历史消息体；正在运行的当前会话不能操作。 |
| `set_session_archived` | `sessionId`、`archived` | | 归档或恢复当前会话 |
| `new_session` | | `{cancelled:false}` | 空闲时才行；pi 的 `parentSession` 被忽略 |
| `get_state` | | `SessionState` | `model` 是 `{provider, model, thinkingLevel, label}`（演示模式没有）；`steeringMode` / `followUpMode` 固定 `one-at-a-time`；goPi 加了 `approvalMode` |
| `set_model` | `provider`, `modelId` | 新的 `model` | 同时成为新会话的默认模型（pi 的 persist） |
| `get_available_models` | | `{models}` | 设置里的全部模型，带 `hasApiKey` |
| `set_thinking_level` | `level` | | `off` / `low` / `medium` / `high` / `xhigh` |
| `cycle_thinking_level` | | `{level}` 或 `null` | 只有一个可选时 `null` |
| `get_available_thinking_levels` | | `{levels}` | 不支持思考的模型只有 `off` |
| `compact` | `customInstructions?` | 压缩结果 | 等压缩做完才回复；它是一个单独的操作，事件里也有 `compaction_*` 和 `agent_settled` |
| `set_auto_compaction` / `set_auto_retry` | `enabled` | | 写进设置文件（演示模式只改当前会话） |
| `abort_retry` | | | 收到 `auto_retry_start` 后即可取消正在等待的重试 |
| `get_session_stats` | | `SessionStats` | |
| `switch_session` | `sessionPath` | `{cancelled:false}` | 只允许打开会话头中工作目录与当前工作区一致的文件。`-no-session` / `-demo` 时不可用 |
| `fork` | `entryId` | `{text, cancelled:false}` | 从某条用户消息之前分出新会话并切过去，`text` 是那条消息 |
| `clone` | | `{cancelled:false}` | 复制整条当前路线成新会话并切过去 |
| `get_fork_messages` | | `{messages:[{entryId, text}]}` | 可以作为 `fork` / `branch` 起点的用户消息（不含压缩摘要） |
| `get_last_assistant_text` | | `{text}` | 没有时 `text` 为 `null` |
| `set_session_name` | `name` | | 空名字报错 |
| `get_messages` | | `{messages}` | 界面要显示的全部消息 |
| `get_commands` | | `{commands}` | 提示词模板和技能（`/name`、`/skill:name`） |
| **`approve`**（goPi） | `toolCallId`, `decision` | | `once` / `always` / `deny` |
| **`answer`**（goPi） | `toolCallId`，`answer` 或 `skip: true` | | 回答当前的 `user_question`；没有对应的问题时报错 |
| **`branch`**（goPi） | `entryId` | `{text}` | 同一个会话文件里从那条消息重新开始，之后发 `session_loaded` |
| **`reload_context`**（goPi） | | `{files}` | 空闲时重读 AGENTS.md / CLAUDE.md、技能、模板 |
| **`list_sessions`**（goPi） | | `{sessions}` | 这个工作目录保存过的会话（`path`、`id`、`title`、`archived`、时间、消息数），最近的在前；已落盘的当前会话直接复用内存摘要 |
| **`delete_session`**（goPi） | `sessionId` | | 删除这个工作目录里保存的会话。删除当前会话时须等运行结束，成功后切到新会话并发出 `session_loaded` |
| **`set_approval_mode`**（goPi） | `mode` | | `default` / `auto_edit` / `turbo`；写进 `settings.json` 的 `approvalMode`（演示模式只改内存），跟随全局设置的会话在下一次调用时生效。`get_state` 的 `approvalMode` 表示全局模式（`-yes` 时是 `turbo`） |
| `set_session_approval` | `sessionId`、`mode` | | 仅当前空闲会话。default、auto_edit 或 turbo 覆盖全局值，inherit 恢复跟随。每次选择清除工具许可。切换运行实例后重置。存在覆盖时 `get_state.sessionApproval` 优先于 `approvalMode`。 |
| **`get_settings`**（goPi） | | 整份设置 | `config.Public`（服务商、默认模型、开关、`path`）。**永远不带 key 本身**，只有 `hasApiKey` / `apiKeyHint` / `apiKeyEnv` / `keyError`。下面的设置命令都在 `rpc/settings.go`，宿主不实现 `rpc.SettingsHost` 时回 `success:false` |
| **`set_defaults`**（goPi） | `defaults`（`config.DefaultsUpdate`：`defaultProvider`、`defaultModel`、`defaultThinkingLevel`、`autoCompaction`、`autoRetry`、`systemPrompt`、`approvalMode`、`sessionTitles`，只改给了的字段） | 新的整份设置 | 所有工作区共用，其他 gopi 进程下次运行前重新读 |
| **`put_provider`**（goPi） | `providerId`、`providerUpdate`（`name`、`api`、`baseUrl`、`apiKey`（空 = 保留原来的）、`clearApiKey`、`models[]`） | 新的整份设置 | 新建或整个替换，先校验整份结果再原子写入 |
| **`delete_provider`**（goPi） | `providerId` | 新的整份设置 | 删除默认服务商时改选首个可用模型。如果没有可用模型，则清空默认选择。桌面端隐藏默认服务商的删除按钮 |
| **`discover_models`**（goPi） | `providerId`、`api`、`baseUrl`、`apiKey`（空时用 `providerId` 已保存的 key） | `{models}` | 去服务商的 `/v1/models` 或 `/models` 查；等网络回来才回复，期间可以发别的命令 |
| **`list_system_prompts`**（goPi） | | `{active, overridden, dirs, presets}` | 系统提示词预设（每次重新扫描），选哪个用 `set_defaults` 的 `systemPrompt` |

**pi 有、goPi 没有实现的**：`cycle_model`、`set_steering_mode`、`set_follow_up_mode`、`bash`、`abort_bash`、`export_html`、`get_entries`、`get_tree`，以及扩展 UI 记录（`extension_ui_*`，goPi 没有扩展系统）。收到时回 `success:false`，`error` 是 `Command not supported by goPi: <type>`；完全不认识的命令是 `Unknown command: <type>`。

## 例子

```json
→ {"id":"1","type":"prompt","message":"把 README 里的错别字改掉"}
← {"type":"session_loaded","sessionId":"…","messages":[]}          （启动时就发了）
← {"id":"1","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}
← {"type":"agent_start"}
← …
← {"type":"tool_approval_request","toolCallId":"call_1","toolName":"edit","args":{…}}
→ {"id":"2","type":"approve","toolCallId":"call_1","decision":"once"}
← {"id":"2","type":"response","command":"approve","success":true}
← …
← {"type":"agent_settled","aborted":false}
```

## 检查事件流

事件没有 Envelope。去掉回应、给每个事件包上 `{"id":n,"at":n,"event":…}` 后交给 `protocol.CheckStream`（`rpc/mode_test.go` 的 `checkEvents` 就是这样做的）。

## 桌面端历史分页

桌面端启动时传入 `-paged-history`。此时 `session_loaded` 只发送最新一页，通常 48 条。页首遇到工具结果时会向前扩展，确保包含对应的工具调用。消息中的图片和工具输出用 `detailIndex` 指向原始内容。默认 RPC 和 `get_messages` 仍返回完整消息。

分页模式下，`get_state` 在 `stats` 字段中一并返回 `get_session_stats` 的结果。桌面端按 `sessionId` 校验后同时更新模型与上下文用量。独立的 `get_session_stats` 命令仍然可用。`messageCount` 统计当前分支中可显示的消息和压缩条目，`stats.totalMessages` 统计整个会话文件中的消息条目。`stats.systemTokens` 是系统提示词和工具定义的估算 token 数（按字符估，模型还没返回用量时也计入 `contextTokens`），`stats.compactions` 是当前分支上的压缩次数，桌面端的上下文面板用它们拆分占用。

分页返回的 `messages` 中，压缩条目使用 `{"role":"compaction","summary":"摘要正文","tokensBefore":123456}`（`tokensBefore` 是压缩前的上下文大小，旧条目可能没有）。该格式适用于 `session_loaded` 和 `history_page`。普通用户消息即使包含相同的摘要文本也保留 `user` 类型。使用分页的客户端应与后端一起更新。

- `history_page` 接收 `historyId` 和上一页返回的 `before`，按时间顺序返回更早的一页。返回的 `before` 为零时已经到达开头。
- `history_detail` 接收 `historyId` 和 `index`（消息的 `detailIndex`），返回 `content` 数组。
- 每次 `session_loaded` 更新 `historyId`，旧快照的请求会失败。后续实时消息照常通过事件发送。

分页模式下，`session_loaded` 还包括已保存会话的 `sessionFile`。历史分页中的用户消息和新用户消息的 `message_end` 事件都提供 `entryId`。桌面端用该 ID 调用 `fork_for_edit`，成功时先收到新分支的 `session_loaded`，随后响应携带 `text` 和 `images`。仅在未提供 ID 时才按 `editTimestamp` 查找，时间戳重复或目标已不在当前分支时会拒绝请求。

如果上一轮有消息写入失败，新建、切换、删除当前会话、分支、克隆和压缩前会先尝试补写。补写仍失败时，命令返回错误并保留当前会话。待补写的消息只保存在当前进程内，退出前请先恢复写入。

分页模式的 `request_phase` 事件有 `connecting` 和 `waiting` 两个阶段，分别表示开始获取连接和请求写入完成。预检失败且用户消息尚未进入对话时，`prompt_returned` 将原文和图片退回桌面端。分页模式中，任务中断或出错时，每条未送出的队列消息也会单独触发该事件，随后清空队列。非分页模式继续使用 `queue_update.discarded`。

- 桌面分页中的任务起始用户消息带有 taskTokens，按完整任务汇总模型返回的用量，跨页也只计一次。
- export_markdown 返回 data.markdown 字符串，包含当前分支的用户和助手正文。客户端负责保存文件。

- set_session_archived 接收当前会话的 sessionId 和布尔值 archived。传 true 归档，传 false 恢复。会话 ID 不匹配或未传布尔值时拒绝操作。list_sessions 同时返回普通和归档会话。
- taskUsage 与 taskTokens 使用同一任务范围，包含 input、output、cacheRead、cacheWrite 和 totalTokens。输出已包含推理用量。

## 异常恢复

- 其他进程已追加会话记录时，后端把未保存消息与当前分支一起另存为冲突副本。请从会话列表打开副本继续，或重新加载原会话。副本保存失败时保留内存记录，修复写入条件后重试。
- 服务商模型发现请求最多等待 30 秒。关闭时取消模型发现。流式请求等待响应头或单次读取超过 3 分钟时取消，不限制整次生成时长。
- stdout 写入失败或积压超过队列容量（4096 条或 128 MiB）会终止 RPC 连接并报告错误。客户端应持续读取 stdout。
