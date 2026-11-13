# RPC 模式

> 【中文译本】这是 pi 的 `packages/coding-agent/docs/rpc.md` 的中文翻译。代码块未改动。英文原文见 `../../reference/pi-mono/packages/coding-agent/docs/rpc.md`。文中链接到的 `rpc-commands.md`、`rpc-extension-ui.md`、`sdk.md`、`cli.md` 没有复制进 study/，去原文目录里找。

RPC 模式把 Pi 作为一个长期运行的子进程，通过 stdin 和 stdout 上的 JSON 记录来控制。它适用于与语言无关的集成、进程隔离、IDE 和自定义用户界面。

如果是进程内的 Node.js 或 Bun 集成，优先使用 [SDK](sdk.md)。如果是基于子进程的 TypeScript 集成，优先使用导出的 `RpcClient`：它负责启动 Pi、对应响应、提供带类型的命令方法，并把事件派发给监听器。

| 接口 | 进程边界 | 控制方式 | 最适合 |
|---|---|---|---|
| [SDK](sdk.md) | 进程内 | 直接调用 TypeScript 方法、订阅事件 | 想要完整 API 访问能力的 Node.js 或 Bun 宿主 |
| RPC | 子进程 | JSONL 命令、响应和事件 | 其他语言、隔离的进程、IDE 或自定义客户端 |

## 启动 RPC 模式

```bash
pi --mode rpc --no-session
```

常规的命令行选项仍然用来选择工作目录、模型、工具、资源和会话行为。常用的有 `--provider`、`--model`、`--name`、`--no-session` 和 `--session-dir`。完整的、与版本相关的接口见 [Command Line](cli.md)；以已安装版本的 `pi --help` 为准。

RPC 模式不接受 `@file` 形式的提示词参数。请改用 [`prompt`](rpc-commands.md#prompt) 命令发送提示词。

## 协议记录

协议有四类记录：

| 方向 | 记录 | 用途 |
|---|---|---|
| stdin | 命令 | 让 Pi 处理提示词、查看状态、修改配置或管理会话 |
| stdout | `response` | 报告某条命令是否成功，并返回命令的数据 |
| stdout | 会话事件 | 流式输出运行、消息、工具、队列、压缩和重试的活动 |
| 双向 | 扩展 UI 记录 | 在 Pi 和客户端之间转发受支持的扩展交互 |

各类记录的权威定义见 [RPC Commands](rpc-commands.md)、[JSON Event Stream](json.md) 和 [RPC Extension UI](rpc-extension-ui.md)。

### 对应命令和响应

每条命令都接受一个可选的字符串 `id`。对应的响应会重复这个 id：

```json
{"id":"req-1","type":"get_state"}
{"id":"req-1","type":"response","command":"get_state","success":true,"data":{"...":"..."}}
```

只要可能同时有多条命令未完成，就使用唯一的 ID。命令的处理是异步的，所以客户端应该按 ID 对应，而不是按响应的顺序。

会话事件一般没有命令 ID，因为它们描述的是会话的活动。`bash_execution_update` 是例外：如果发起的 [`bash`](rpc-commands.md#bash) 命令带有 ID，它的输出事件会重复这个 ID。

`extension_ui_response` 使用它所对应的 `extension_ui_request` 提供的 ID。它不会产生普通的命令响应。

## 分帧

RPC 使用严格的 JSONL 分帧。每条记录写一个完整的 JSON 对象，并以 LF（`\n`）结尾。把 stdout 当作字节流或 UTF-8 流读取，只在 LF 处切分记录。去掉 LF 前面可能有的回车符，以接受 CRLF 输入。

不要使用会把 Unicode 行分隔符或段落分隔符当作记录边界的通用按行读取器。特别是 Node.js 的 `readline`，它也会在 `U+2028` 和 `U+2029` 处切分，而这两个字符在 JSON 字符串内是合法的。

要持续读取 stdout。Pi 会遵守 stdout 的背压，但停止读取的客户端可能让进程卡住。写入命令时也要遵守 stdin 的背压。stdout 专用于协议记录；诊断信息和应用日志都写到 stderr。

## 运行的生命周期

`prompt` 返回成功响应，表示提示词已被接受、排队或处理。它并不表示模型的工作已经完成：

```json
{"id":"req-2","type":"prompt","message":"Review this repository"}
{"id":"req-2","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}
```

`data.disposition` 报告提示词被如何处理了。如果是 `"handled"`，说明这条提示词没有启动运行，所以不要等 `agent_settled`。所有取值见 [RPC Commands](rpc-commands.md#prompt)。

收到这个响应后要继续消费[事件](json.md)。`agent_end` 标志一次底层 agent 运行的结束，但后面仍可能有重试、溢出恢复、压缩、插话或追加的工作。当客户端需要知道 Pi 不会再自动继续时，请等待 `agent_settled`。

在发送提示词之前先订阅事件，以免错过很快就完成的运行。`RpcClient.promptAndWait()` 内部就是这样做的。如果分开调用 `RpcClient` 的方法，请在 `prompt()` 之前装好事件监听器，并且只在有运行进行中时才调用 `waitForIdle()`。

## 错误

失败的命令返回一个 `success: false` 的响应：

```json
{"id":"req-3","type":"response","command":"set_model","success":false,"error":"Model not found: invalid/model"}
```

格式错误的 JSON 会产生一个 parse 响应，不带请求 ID：

```json
{"type":"response","command":"parse","success":false,"error":"Failed to parse command: Unexpected token..."}
```

成功响应只说明命令被处理了。提示词被接受之后发生的 provider 失败和中断，会出现在消息和事件流里。

客户端还必须处理子进程启动失败、意外退出、stderr 里的诊断信息、取消，以及自己的超时。不要把 stderr 当作协议数据来解析。

## 关闭

关闭子进程的 stdin，即可请求有序关闭。Pi 会释放当前的运行时，等待未完成的工作结束后再退出，所以在强行杀掉它之前，给它一些退出的时间。客户端仍然应该处理进程信号和意外退出。

SIGTERM 和 SIGHUP 也会启动有序关闭。一旦关闭已经开始（无论是因为 stdin 读到 EOF 还是收到信号），再来一个 stdin EOF 或单个信号都不会打断它；第二个信号会让它立即退出。同时关闭 stdin 并发送 SIGTERM 是安全的。

扩展也可以通过 `ctx.shutdown()` 请求关闭。如果会话空闲、也没有正在处理的命令，Pi 会立即关闭。否则它会在当前命令完成后（对于 `prompt`，是在提示词处理完毕后）或当前运行发出 `agent_settled` 时关闭。（如果请求发生在扩展启动的压缩正在运行期间，会等到下一条命令或下一次运行结束。）

## 最小客户端

这个 Python 示例使用二进制管道读取器，它只在 LF 处切分，不会把 Unicode 分隔符当作协议边界：

```python
import json
import subprocess

process = subprocess.Popen(
    ["pi", "--mode", "rpc", "--no-session"],
    stdin=subprocess.PIPE,
    stdout=subprocess.PIPE,
)

assert process.stdin is not None
assert process.stdout is not None

command = {"id": "prompt-1", "type": "prompt", "message": "Hello"}
process.stdin.write(json.dumps(command).encode("utf-8") + b"\n")
process.stdin.flush()

while line := process.stdout.readline():
    record = json.loads(line)
    if record.get("type") == "message_update":
        update = record["assistantMessageEvent"]
        if update["type"] == "text_delta":
            print(update["delta"], end="", flush=True)
    elif record.get("type") == "agent_settled":
        print()
        break

process.stdin.close()
process.wait()
```

想要一个持续维护的 TypeScript 客户端，请使用经过检查的 [RPC 客户端示例](../examples/rpc-client.ts)。它需要先构建好 Pi CLI，因为仓库里的示例指向 `dist/cli.js`。

## 参考

- [RPC Commands](rpc-commands.md)：所有 stdin 命令及其响应
- [JSON Event Stream](json.md)：共用的 stdout 会话事件，以及流式消息的重建
- [RPC Extension UI](rpc-extension-ui.md)：对话框、通知、响应和限制
- [Message Types](../00-overview/message-types.md)：响应和事件里用到的消息和内容块
- [Session File Format](../06-session/session-format.md)：会话类命令返回的条目
- [`rpc-types.ts`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/modes/rpc/rpc-types.ts)：导出的 TypeScript 协议定义
- [`RpcClient`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/modes/rpc/rpc-client.ts)：子进程客户端的实现

## 已迁移的参考锚点

这一页以前的详细参考内容现在都有了专门的页面。下面这些锚点用于保持已有链接可用。

<a id="prompt"></a>
<a id="steer"></a>
<a id="follow_up"></a>
<a id="abort"></a>
<a id="clear_queue"></a>
<a id="new_session"></a>
<a id="get_state"></a>
<a id="get_messages"></a>
<a id="set_model"></a>
<a id="cycle_model"></a>
<a id="get_available_models"></a>
<a id="set_thinking_level"></a>
<a id="cycle_thinking_level"></a>
<a id="get_available_thinking_levels"></a>
<a id="set_steering_mode"></a>
<a id="set_follow_up_mode"></a>
<a id="compact"></a>
<a id="set_auto_compaction"></a>
<a id="set_auto_retry"></a>
<a id="abort_retry"></a>
<a id="bash"></a>
<a id="abort_bash"></a>
<a id="get_session_stats"></a>
<a id="export_html"></a>
<a id="switch_session"></a>
<a id="fork"></a>
<a id="clone"></a>
<a id="get_fork_messages"></a>
<a id="get_entries"></a>
<a id="get_tree"></a>
<a id="get_last_assistant_text"></a>
<a id="set_session_name"></a>
<a id="get_commands"></a>

命令的详细说明已迁移到 [RPC Commands](rpc-commands.md)。

<a id="message_update-streaming"></a>
<a id="bash_execution_update"></a>
<a id="compaction_start--compaction_end"></a>
<a id="summarization_retry_scheduled--summarization_retry_attempt_start--summarization_retry_finished"></a>

事件的详细说明已迁移到 [JSON Event Stream](json.md)。

<a id="extension-ui-protocol"></a>

扩展交互的详细说明已迁移到 [RPC Extension UI](rpc-extension-ui.md)。
