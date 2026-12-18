# RPC 模式（`gopi -rpc`）

RPC 模式把 gopi 当成长期运行的子进程：宿主（桌面端、IDE 插件……）往 **stdin 写命令**，从 **stdout 读回应和事件**，子进程的生命周期由宿主管理。本文只写 goPi 的用法以及和 pi 的差别；pi 的原文档在 `reference/pi-mono/packages/coding-agent/docs/rpc.md`。

代码：入口在 [`cmd/gopi`](../cmd/gopi/)，[`rpc/mode.go`](../rpc/mode.go) 负责命令分发与并发，[`sessions.go`](../rpc/sessions.go) 负责会话切换和分支，[`history.go`](../rpc/history.go) 负责历史和分页，[`settings.go`](../rpc/settings.go) 负责设置命令。在 Go 里直接嵌入时，`rpc.Options.Runner` 需要实现 `coding.Runtime`，切换模型还需要 `protocol.ModelSelector`。

```bash
gopi -rpc                      # 新建会话，保存到默认会话目录
gopi -rpc -c                   # 接着这个工作目录最近的会话
gopi -rpc -no-session          # 不保存
gopi -rpc -demo                # 假模型，不联网
gopi -rpc -cwd D:\proj -tools read,bash,edit,write,grep,find,ls
```

其他参数：
- 只对这次运行生效：`-model`、`-api`、`-base-url`、`-effort`、`-max-tokens`。
- 指定位置：`-settings`（默认 `<UserConfigDir>/gopi/settings.json`）、`-session-dir`。
- 改写 system prompt：`-system-prompt`、`-append-system-prompt`。
- 行为开关：`-yes` 不询问审批，`-raw` 把请求体打到 stderr，`-paged-history` 开启桌面分页，`-sequential-tools` 按顺序执行所有工具。含 `ask_user`、`write` 或 `edit` 的批次自动串行执行。

缺少 API key 时照常启动，运行时通过 `agent_settled.errorMessage` 报错。

## 记录格式

- 一条记录一行 JSON，以 `\n` 结尾（行尾的 `\r` 会被去掉），长度不限。
- stdout 只输出协议记录，日志和诊断写 stderr。

| 方向 | 记录 | 说明 |
|---|---|---|
| stdin | 命令 `{"id"?, "type", ...}` | `id` 可选，回应里原样带回 |
| stdout | 回应 `{"id"?, "type":"response", "command", "success", "data"?, "error"?}` | 命令异步处理，按 `id` 对应，不要按顺序对 |
| stdout | 事件 `{"type":"agent_start", ...}` | 和 [event-contract.md](event-contract.md) 是同一套事件，但没有 Envelope 外层 |

解析失败的行回 `{"type":"response","command":"parse","success":false,"error":"Failed to parse command: …"}`。

## 生命周期

1. 启动后的第一条输出是 `session_loaded`（pi 没有），带着当前会话的消息。`new_session`、`switch_session`、`fork`、`clone`、`branch` 之后也会发，客户端用它重建界面。
2. `prompt` 的回应只表示「已接受」，**等到 `agent_settled` 才算结束**（中间可能有自动重试、压缩、插话、追加）。
3. 一次只能有一个操作（运行或手动压缩）。运行中再发 `prompt` 必须带 `streamingBehavior: "steer" | "followUp"`。
4. **审批**：需要审批时发 `tool_approval_request`，客户端回 `approve`。
   - `-yes` 或 `turbo` 模式不询问。
   - `auto_edit` 模式不询问工作区内的 write / edit。
   - 「总是允许」只对当前会话有效。
5. **提问**：模型调用 `ask_user` 时发 `user_question`，客户端回 `answer`。中断运行等于放弃回答。
6. **后台命令**：bash 超过让出时间（30 秒，演示模式 3 秒）时，工具先返回已有输出和编号 `bgN`，命令留在后台。
   - 模型用 `process` 工具对它 `wait` / `stop` / `list`。
   - 后台命令属于 gopi 进程，正常退出时一起结束。最多同时运行 8 个，最多保留 32 条任务记录，优先淘汰最早启动且已结束的任务。同一任务只允许一个等待者。单条命令的完整日志上限为 64 MiB，超过后只保留输出尾部。
7. **会话标题**：开启 `sessionTitles` 时，首次成功回答后后台请求一次当前模型生成标题，写进会话文件并发 `session_renamed`。
   - 手动命名过、或期间切换了会话时放弃。
   - 演示模式不生成。
8. **退出**：关闭 stdin 或收到退出信号后，后端中断当前操作，等命令结束后尝试补写会话，补写失败时以非零状态退出。需要重试机会的客户端先发 `prepare_close`，成功后再关 stdin。

## 命令

**会话和运行**（pi 的同名命令）

| 命令 | 参数 | `data` | 说明 |
|---|---|---|---|
| `prompt` | `message`, `images?`, `streamingBehavior?` | `{disposition}` | 空闲时 `started`，运行中带 `streamingBehavior` 时 `queued` |
| `steer` / `follow_up` | `message`, `images?` | `{disposition}` | 运行中排队；**空闲时直接开始一次运行**（pi 会排队） |
| `abort` | | | 等会话空闲后才回复 |
| `abort_retry` | | | 取消正在等待的自动重试 |
| `compact` | `customInstructions?` | 压缩结果 | 单独的一次操作，同样有 `compaction_*` 和 `agent_settled` 事件 |
| `new_session` | | `{cancelled:false}` | 空闲时才行 |
| `switch_session` | `sessionPath` | `{cancelled:false}` | 只能打开工作目录相同的会话；`-no-session` / `-demo` 下不可用 |
| `fork` | `entryId` | `{text, cancelled:false}` | 从某条用户消息之前分出新会话并切过去 |
| `clone` | | `{cancelled:false}` | 复制当前路线成新会话并切过去 |
| `get_fork_messages` | | `{messages:[{entryId, text}]}` | 可作为 `fork` / `branch` 起点的用户消息 |
| `get_state` | | `SessionState` | goPi 增加了 `approvalMode`、`sessionApproval`，分页模式下还有 `stats` |
| `get_session_stats` | | `SessionStats` | |
| `get_messages` | | `{messages}` | 当前分支的完整消息 |
| `get_last_assistant_text` | | `{text}` | 没有时为 `null` |
| `get_commands` | | `{commands}` | 提示词模板和技能 |
| `set_session_name` | `name` | | |
| `set_model` | `provider`, `modelId` | 新的 `model` | 同时成为新会话的默认模型 |
| `get_available_models` | | `{models}` | 带 `hasApiKey` |
| `set_thinking_level` / `cycle_thinking_level` / `get_available_thinking_levels` | | | `off` / `low` / `medium` / `high` / `xhigh` |
| `set_auto_compaction` / `set_auto_retry` | `enabled` | | 写进设置文件（演示模式只改内存） |

**goPi 增加的**

| 命令 | 参数 | `data` | 说明 |
|---|---|---|---|
| `approve` | `toolCallId`, `decision` | | `once` / `always` / `deny` |
| `answer` | `toolCallId`，`answer` 或 `skip: true` | | 回答当前的 `user_question` |
| `branch` | `entryId` | `{text}` | 在同一个会话文件里从那条消息重新开始 |
| `fork_for_edit` | `entryId`（或 `editTimestamp`） | `{text, images, cancelled: false}` | 切到分支，并返回待编辑的消息 |
| `prepare_close` | `checkOnly?`、`cancelRunning?` | | `checkOnly` 只检查能否补写；默认拒绝关闭正在运行的会话，`cancelRunning` 先中断 |
| `clear_queue` | | `{steering, followUp}` | 撤回排队的插话和追加 |
| `reload_context` | | `{files}` | 重读 AGENTS.md / CLAUDE.md、技能、模板 |
| `list_sessions` | | `{sessions}` | 这个工作目录的会话，含归档，最近的在前 |
| `delete_session` | `sessionId` | | 删除当前会话后切到新会话 |
| `manage_session` | `sessionId`、`action` | export 时为 `{markdown}` | `rename`（`name`）、`archive`（`archived`）、`export`，不需要切换会话 |
| `set_session_archived` | `sessionId`、`archived` | | 归档或恢复当前会话 |
| `export_markdown` | | `{markdown}` | 当前分支的用户和助手正文 |
| `history_page` / `history_detail` | 见下文 | | 桌面分页 |
| `set_approval_mode` | `mode` | | `default` / `auto_edit` / `turbo`，写进 `settings.json` |
| `set_session_approval` | `sessionId`、`mode` | | 只用于当前空闲会话：三档之一覆盖全局，`inherit` 恢复跟随；切换实例后重置 |
| `get_settings` | | `config.Public` | **从不带 key 本身**，只有 `hasApiKey` / `apiKeyHint` / `apiKeyEnv` / `keyError` |
| `set_defaults` | `defaults` | 新的设置 | 只改给出的字段：`defaultProvider`、`defaultModel`、`defaultThinkingLevel`、`autoCompaction`、`autoRetry`、`systemPrompt`、`approvalMode`、`sessionTitles` |
| `put_provider` | `providerId`、`providerUpdate` | 新的设置 | 新建或整个替换服务商；`apiKey` 为空时仅同源地址保留旧密钥，跨源需重新填写或用 `clearApiKey: true` 清除 |
| `delete_provider` | `providerId` | 新的设置 | 删除默认服务商时改选第一个可用模型 |
| `discover_models` | `providerId`、`api`、`baseUrl`、`apiKey?` | `{models}` | 请求服务商的 `/models`，最多等 30 秒，不跟随重定向。仅当协议和地址与保存值一致时复用密钥，也支持显式填写 `$ENV` |
| `list_system_prompts` | | `{active, overridden, dirs, presets}` | 系统提示词预设 |

设置命令需要宿主实现 `rpc.SettingsHost`，没有实现时回 `success:false`。

pi 有、goPi 没有实现的命令：`cycle_model`、`set_steering_mode`、`set_follow_up_mode`、`bash`、`abort_bash`、`export_html`、`get_entries`、`get_tree`。收到时回 `Command not supported by goPi: <type>`，其他命令（含 `extension_ui_*`）回 `Unknown command: <type>`。

## 例子

```json
← {"type":"session_loaded","sessionId":"…","messages":[]}
→ {"id":"1","type":"prompt","message":"把 README 里的错别字改掉"}
← {"id":"1","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}
← {"type":"agent_start"}
← {"type":"tool_approval_request","toolCallId":"call_1","toolName":"edit","args":{…}}
→ {"id":"2","type":"approve","toolCallId":"call_1","decision":"once"}
← {"id":"2","type":"response","command":"approve","success":true}
← …
← {"type":"agent_settled","aborted":false}
```

测试时去掉回应，给每个事件包上 `{"id":n,"at":n,"event":…}`，再交给 `protocol.CheckStream` 检查（见 `rpc/mode_test.go` 的 `checkEvents`）。

## 桌面端历史分页

桌面端启动子进程时加 `-paged-history`，默认 RPC 和 `get_messages` 仍返回完整消息。

- **分页**：
  - `session_loaded` 只带最新一页（通常 48 条），并带上 `historyId` 和已保存会话的 `sessionFile`。
  - 页首如果是工具结果，会向前多取，保证和它的工具调用在同一页。
  - 图片和工具输出不直接发送，用 `detailIndex` 指向原文。
- **读取**：
  - `history_page {historyId, before}` 返回更早的一页；返回的 `before` 为 0 表示已到开头。
  - `history_detail {historyId, index}` 返回 `{content}`。
  - 每次 `session_loaded` 都会换新的 `historyId`，用旧 id 的请求会失败。
- **压缩条目**：`{"role":"compaction","summary":"…","tokensBefore":123456}`（旧条目可能没有 `tokensBefore`）。普通用户消息即使内容和摘要一样，仍是 `user`。
- **用户消息**：
  - 历史里和新消息的 `message_end` 都带 `entryId`，`fork_for_edit` 用它定位。
  - 开始一个任务的用户消息带 `taskTokens` / `taskUsage`：整个任务的用量，包括 input、output、cacheRead、cacheWrite、totalTokens。
- **统计**：`get_state.stats` 就是 `get_session_stats` 的结果，桌面端按 `sessionId` 校验后使用。
  - `messageCount` 是当前分支的可见消息数，`totalMessages` 是整个文件的消息数。
  - `systemTokens` 是系统提示词和工具定义的估算值，`compactions` 是当前分支上的压缩次数。
- **请求阶段**：`request_phase` 事件有 `connecting`、`waiting` 两个阶段。
- **退回消息**：用户消息还没进入对话就失败时，`prompt_returned` 把原文和图片退回。中断或出错时，没送出的排队消息也逐条退回（非分页模式用 `queue_update.discarded`）。

## 异常恢复

- 上一轮有消息没写进会话文件时，新建、切换、删除、分支、克隆和压缩前会先补写；补写失败时命令报错，当前会话保持不变。待补写的消息只在内存里。
- 其他进程已经往同一会话追加了记录时，未保存的消息连同当前分支另存为冲突副本。
- 流式请求等待响应头或单次读取超过 3 分钟就取消，整次生成的时长不限。
- stdout 写入失败或积压超过 4096 条 / 128 MiB 时断开连接。客户端要持续读取 stdout。
