# 会话持久化和自动重试

阶段 4 做的两件事：对话存进文件、重启后能恢复；模型请求遇到临时性错误时自动重试。代码在 [session/](../session/)、[coding/agent_session.go](../coding/agent_session.go)、[ai/retry.go](../ai/retry.go)、[server/store.go](../server/store.go)。路线图见 [docs/roadmap.md](../docs/roadmap.md) 的阶段 4，事件格式见 [docs/event-contract.md](../docs/event-contract.md) 的规则 24–27。

## 会话文件为什么是"只追加的 JSONL + id/parentId 树"

> 2026-11-14 · 来源：实现阶段 4 时（移植 pi 的 session-manager.ts）

结论：每个条目一行，带自己的 `id` 和父条目的 `parentId`；从不改写旧的行。当前的对话就是从叶子沿 `parentId` 走到根的那条路径（`session.BuildSessionContext`）。

| 设计 | 解决什么 |
|---|---|
| 一行一个 JSON，只往末尾追加 | 进程随时被杀掉，已经写下的行都完整；最后一行写到一半，读的时候跳过它、补个换行，前面的都不丢（`loadEntriesFromFile`，测试 `TestTruncatedLastLineIsSkipped`） |
| 每个条目记 `parentId` | "从历史中某条消息重来"只要把叶子指针挪回去接着追加（`Manager.Branch`），旧路线原样留在文件里，随时能切回去。阶段 5 的分支、压缩都靠它 |
| 只在 `message_end` 写 | 和 agent 的历史一致：流式的半截消息从不落盘，中断时也不会留下残缺的消息 |
| 第一条用户消息出现时才建文件 | 打开又关掉、什么都没说的会话不留空文件；从用户消息（而不是第一条回复）开始写，第一回合崩溃了，用户说的话也还在（pi 的 `_hasConversation`，issue #10000） |
| 写失败时回滚内存 | 没写进文件的条目不能成为后面条目的父条目，否则文件里会出现指向不存在的父条目的行（`appendEntry`） |

格式和 pi 的 v3 完全一样（[study/06-session/session-format.md](../study/06-session/session-format.md)），所以两边的会话文件可以互相打开。goPi 不认识的条目（label、custom……）和消息角色原样保留，只是不进上下文。

Go 里条目写成一个扁平的结构体 `session.Entry`，按 `Type` 用到不同的字段，和 `ai.Event` 的做法一样；`parentId` 在 JSON 里用 `*string`，因为根条目要写成 `null`。

相关：`session/manager.go`、`session/entry.go`、`session/session_test.go`

## 事件日志不存盘，消息才是持久的状态

> 2026-11-14 · 来源：实现阶段 4 时（Web 端重启后怎么还原界面）

server 的事件日志（`message_update` 之类，一次运行上千个）只在内存里。重启之后不需要重放"消息是怎么一点点生成的"，只需要结果。所以从磁盘打开的会话，事件日志的第一个事件是 `session_loaded`，带着恢复出来的全部消息，前端的 `fromMessages` 直接把消息变成界面状态，之后的事件照常增量处理。

两个连带的细节：

- **SSE 的 id 要带启动 epoch**（`<epoch>-<编号>`）。重启后编号从 1 重来，如果 id 只是编号，浏览器带着旧的 `Last-Event-ID: 500` 重连，服务器会以为它什么都不缺。epoch 对不上就从第 1 个事件补发；前端收到 `session_loaded` 时总是重建界面，不管 id 见没见过。（实际上每次启动的 token 也不同，旧页面会先看到"需要启动 token"；epoch 是防止以后 token 固定下来时出错。）
- **恢复出来的只有消息**。"正在重试""第 2 次重试成功"这类提示是事件，不是消息，恢复后不再显示；失败的那次回复是消息，仍然显示为"出错"。

pi 没有 `session_loaded`：TUI 启动时直接读会话文件画出历史，RPC 客户端用 `get_messages` 命令取。goPi 的前端坚持"界面 = reduce(事件)"，所以把快照也做成一个事件。

相关：`server/session.go` 的 `newSession`、`server/sse.go` 的 `parseEventID`、`web/src/state/reducer.ts` 的 `fromMessages`

## 自动重试：判断、退避、事件顺序

> 2026-11-14 · 来源：实现阶段 4 时（移植 pi 的 retry.ts 和 agent-session.ts 的 `_prepareRetry`）

**哪些错误重试**：只看 `errorMessage` 的文字（`ai.IsRetryableAssistantError`）。先排除"额度、账单用完"（也常是 429，但几小时内不会恢复），再匹配一长串临时性错误：overloaded、rate limit、429/5xx、各种网络断开、流提前结束。被中断的（aborted）不重试。上下文超长也不该重试（要压缩），阶段 5 加上这一步排除。

**等多久**：`BaseDelay * 2^(attempt-1)`，封顶 60 秒；pi 的默认是最多 3 次、从 2 秒开始（2 s、4 s、8 s）。指数退避是因为 429 / 529 说明服务端正忙，立刻重试只会让它更忙。

**怎么重试**：把失败的回复从 agent 的历史里拿掉，然后 `agent.Continue`（从现有历史继续，不加新消息）。所有重试都在同一次 `Run` 里，运行时最后只发一个 `agent_settled`：

```
agent_start … message_end(error) … agent_end
auto_retry_start {attempt: 1, delayMs: 2000}
agent_start … message_end(stop)
auto_retry_end {success: true, attempt: 1}     ← 紧跟在成功回复的 message_end 后面
… turn_end, agent_end
agent_settled
```

`auto_retry_end {success: true}` 在成功回复一结束就发（而不是等整次运行结束），因为重试成功后的那次运行可能还要跑很多轮工具，界面应该尽早撤掉"正在重试"。它是 `AgentSession` 订阅 agent 的进程内事件补发的：`agent.processEvent` 先把事件交给 `RunIO.Emit`，再通知订阅者，所以补发的事件一定排在触发它的 `message_end` 后面。

**失败的回复去哪了**：agent 的历史里没有（否则 `Continue` 会接着一条失败的回复往下说），会话文件里有（只追加，不删）。恢复会话时它会进上下文，但 `ai.TransformMessages` 在发给模型前会去掉出错的 assistant 消息。pi 新版用 `context_edit` 条目把它从"模型看到的上下文"里标记删除，goPi 暂不移植那种条目，效果一样。

相关：`ai/retry.go`、`coding/agent_session.go` 的 `handlePostAgentRun` / `prepareRetry`、`protocol/testdata/retry.jsonl`、`coding/agent_session_test.go`

## 和 pi 不一样的地方

> 2026-11-14 · 来源：实现阶段 4 时

1. **被中断的不算"重试成功"**。pi 在 `stopReason !== "error"` 时就发 `auto_retry_end {success: true}`，中断（aborted）也算；goPi 只认正常结束的回复，中断时发 `success: false, finalError: "Retry cancelled"`。
2. **恢复会话不恢复当时的模型**。pi 打开会话时用会话里记录的模型和思考强度；goPi 的模型来自全局设置，恢复的会话用现在的设置，变了就在下一次运行前写一条 `model_change`（`AgentSession.recordSettings`）。
3. **不迁移旧版本的文件**。pi 能把 v1、v2 的文件自动迁移到 v3；goPi 只读 v3（goPi 从没写过旧版本）。
4. **正则改写**。Go 的 RE2 没有后行断言，pi 的 `(?<![a-z0-9])429(?![a-z0-9])` 改成 `(?:^|[^a-z0-9])429(?:[^a-z0-9]|$)`；另外加了 529 和 Go 标准库的网络错误说法（`no such host`、`connection reset`、`unexpected EOF`……）。
5. **多会话**。pi 一个进程一个会话，启动时用 `--continue` / `--session` 选；goPi 的 Web 端同时管理很多会话，所以多了 `server.SessionStore`：列表合并"这次打开过的"和"磁盘上保存的"，保存的会话第一次被访问时才打开，而且整个打开过程在一把锁里，保证不会有两个 agent 往同一个文件里追加。

相关：[go-design.md](go-design.md) 里 agent 循环的另外几处差别
