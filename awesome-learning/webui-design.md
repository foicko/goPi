# Web UI 设计

这里记录 goPi Web UI 的设计原则与演进决策；正式实现位于 [web/src/](../web/src/)，线上事件契约见 [docs/event-contract.md](../docs/event-contract.md)。

## 用 SSE + POST，不用 WebSocket

> 2026-11-12 · 来源：确定 goPi 改用 Web UI 时的设计讨论

事件本来就是单向的（服务器推给浏览器），用 SSE 推送；命令（prompt、steer、abort、approve）用普通 POST 发送。这样做：
- 比 WebSocket 简单；
- 在 DevTools 里能直接看到事件流；
- 断线重连有现成的 `Last-Event-ID` 机制。

Go 1.22 起，`net/http` 的 ServeMux 已经支持按方法和路径参数路由，不需要 Web 框架。

## agent 运行和 HTTP 连接要分开

> 2026-11-12 · 来源：确定 goPi 改用 Web UI 时的设计讨论

每个会话的 agent 在自己的 goroutine 里运行，浏览器刷新或断线都不会中断它。重新连上时，服务器根据 `Last-Event-ID` 把漏掉的事件补发一遍。

## 本地 Web 服务 + bash 工具 = 必须做安全防护

> 2026-11-12 · 来源：确定 goPi 改用 Web UI 时的设计讨论

- 只监听 `127.0.0.1`；
- 启动时随机生成一个 token，所有 API 都要求带上它；
- 校验 `Origin` 和 `Host` 请求头，防止 **DNS rebinding**。

否则你随便打开的一个恶意网页，就能通过浏览器调用你本机的 bash 工具。

## 界面 = reduce(事件)

> 2026-11-13 · 来源：设计 Web UI 原型时

前端从不直接读取 agent 的内部状态，只对事件流做归约，按顺序追加或就地更新 DOM。好处是模拟后端和真实 SSE 后端可以互换，界面代码一行都不用改。

## 已经发生的记录只追加，不改写

> 2026-11-13 · 来源：设计 Web UI 原型时，依据 ui-hub-mcp 的反例 `activity-must-be-append-only`

活动记录是 agent 做过什么的证据，事后改写会破坏用户的信任。失败要就地标记，不要把它删掉或替换掉。

## 工具卡片：运行时展开，成功后收起，失败保持展开

> 2026-11-13 · 来源：设计 Web UI 原型时，借鉴 ui-hub-mcp 的 beui:tool-result

用户最需要看到的是正在发生的事情和出了问题的地方。已经成功的步骤收起成一行摘要，保持对话紧凑。推理（thinking）也一样，是次要信息，结束后收起。

## 跟随模式：离底部 56px 以内才自动滚动

> 2026-11-13 · 来源：设计 Web UI 原型时，借鉴 ui-hub-mcp 的 beui:message-scroller

流式输出时，如果用户已经往上滚动去看历史，就不要再把他拉回底部，改为显示一个"跳到最新"按钮。

## 进度指示只绑定真实的生命周期

> 2026-11-13 · 来源：设计 Web UI 原型时，依据 ui-hub-mcp 的反例 `fake-loading`

进度条和计时器只在 `agent_start` 到 `agent_end` 之间出现。审批等待时要显示"等待你的审批"，而不是假装还在运行。

## Web UI 选不了服务端的文件夹，目录列表必须来自服务端

> 2026-11-13 · 来源：设计"打开文件夹"时

浏览器的 `showDirectoryPicker()` 返回的是一个句柄，拿不到路径；而且即使拿到，那也是浏览器所在机器上的路径，不一定是 goPi 服务端所在的机器。所以要由服务端提供 `GET /api/fs/list?path=`：只返回目录名，并由服务端限制可以浏览的范围（比如只允许用户目录下）。前端只负责展示一个文件夹浏览器。

## 工作区决定了什么

> 2026-11-13 · 来源：设计"打开文件夹"时

工作目录（cwd）不只是一个显示用的标签，它决定了：
- 工具能读写哪些文件、在哪个目录执行命令；
- 加载哪些上下文文件：pi 从 cwd **一路向上**找 AGENTS.md / CLAUDE.md，再加上全局的 `~/.pi/agent/AGENTS.md`。所以打开子目录时，父目录的 AGENTS.md 也会被加载；
- 会话存在哪里：pi 按工作目录分组存放会话，`--continue` 打开的是当前目录最近的那个会话。

所以切换工作区就等于开始一个新会话；打开文件夹之前，要先告诉用户 agent 将获得哪些权限。

## 网页快捷键别用 Ctrl+N / Ctrl+T / Ctrl+W

> 2026-11-13 · 来源：设计原型快捷键时

这些组合被浏览器占用，网页的 `preventDefault` 拦截不到。原型改用 Alt+N / Alt+O / Alt+I。另外，在输入框里拦截 Shift+Tab 来切换思考强度（照搬 pi 的习惯）是有代价的：用户就不能用 Shift+Tab 把焦点移出输入框了，要在可访问性和习惯之间权衡。

## 打磨组件时的几条经验

> 2026-11-13 · 来源：用户要求优化粗糙的组件

- **图标要成套**：用 Unicode 字符（✓ ▶ ⑂ ☾）当图标，在不同字体下大小和基线都不一致，是"粗糙感"最大的来源。换成一套统一网格、统一描边粗细的 SVG 图标，效果立竿见影。
- **同一排的控件交互要一致**：原生 `<select>` 和自绘的按钮 + 浮层放在一起，外观和键盘交互都对不上。要么全用原生控件，要么全部自绘。
- **已经处理完的交互要收起来**：审批做完决定后还占一整行，时间线就会越来越长。把结果折进标题行的一个小标记，完整记录仍然留在事件流里，这并不违反 append-only，因为事实没有被改写，只是换了一种呈现方式。
- **被隐藏的东西要有交代**：过滤掉 delta 事件以后，序号从 #8 直接跳到 #38，会让人困惑。折叠成一行"… 30 个 delta"就清楚了。
- **提示文字不要和控件挤在一起**：快捷键提示放在输入框里会被截断，挪到输入框下方，用 `<kbd>` 呈现。
- **用无头浏览器批量截图**：每改一轮就截一遍深色、浅色、桌面、手机，加上各个交互状态，问题一眼就能看出来。

## 中文输入法：组字时按 Enter 不能触发发送

> 2026-11-13 · 来源：设计 Web UI 原型时

在 keydown 处理函数里先判断 `if (e.isComposing) return;`，否则用户用拼音输入法选词时按的 Enter 会把消息发出去。

## 服务端写 SSE 的几个坑，以及慢订阅者怎么处理

> 2026-11-13 · 来源：用户要求"规划一下第三阶段"

- **`http.Server.WriteTimeout` 会切断 SSE**：它限制的是整个响应的写入时间，长连接迟早超时。要么不设，要么在 SSE 处理函数里用 `http.NewResponseController(w).SetWriteDeadline(time.Time{})` 单独放开。
- **压缩、缓冲类中间件会让 SSE 不再实时**：gzip 要攒够数据才输出。SSE 路由不要套这类中间件，每个事件写完都要 `Flush`。
- **浏览器连接数上限**：HTTP/1.1 下同一个源最多同时 6 个连接，每个打开的标签页的 `EventSource` 都占一个。标签页开多了，POST 请求会排队卡住。
- **心跳**：每 15 秒左右写一行 `: ping` 注释，既能保持连接，也能及时发现客户端已经断开（写入失败）。
- **`EventSource` 不能自定义请求头**：token 只能放在 URL 查询参数里，或者用 cookie。查询参数会出现在日志和浏览器历史里；cookie 设成 `HttpOnly; SameSite=Strict` 更干净，再配合 Origin 校验防 CSRF。
- **慢订阅者：断开，而不是丢事件**。一个事件发给多个订阅者时，给每个订阅者一个带缓冲的 channel，满了就断开它，不能阻塞 agent。不要只丢掉几个事件：丢了一个 delta，浏览器拼出来的消息就是错的，而且自己察觉不到；断开后 `EventSource` 会自动重连，配合 `Last-Event-ID` 补发（阶段 4）就能恢复到正确状态。
- **agent 用会话自己的 context**：`POST /prompt` 立即返回 202，agent 在新的 goroutine 里运行，不能用 `r.Context()`，否则请求一结束 agent 就被取消了。

相关：`study/05-event-protocol/rpc-mode.ts` 的命令分派、[docs/event-contract.md](../docs/event-contract.md)

## goPi 的 Web 层哪些对齐 pi，哪些是自己的设计

> 2026-11-13 · 来源：用户问"这些功能都对齐 pi 的实现吗"（指阶段 3 的规划）

pi 本身**没有给 agent 用的 Web 服务**（`chord` 里的 HTTP/WebSocket 是通用的对象运行时，和 coding agent 无关；早期的 `pi-web-ui` 包已经没有了）。它给非终端前端的是 RPC 模式：stdin 收 JSONL 命令，stdout 输出 JSONL 事件，一个进程一个会话一个客户端。

| | 对齐 pi | goPi 自己的 |
|---|---|---|
| 事件 | 种类、顺序、去掉 partial 的线上格式（`json.md`、`json-event.ts`） | 外面包一层 `{id, at}`，用于 SSE 的 `id:` 和断线补发 |
| 命令 | prompt 先预检再应答、不等运行结束、返回 `disposition`；运行中没指明 `streamingBehavior` 的 prompt 报错；abort 等中断完成再返回（`rpc-mode.ts` 的 `handleCommand`、`agent-session.ts` 的 `prompt`） | 命令走 HTTP POST，用状态码表达结果（202 / 409 / 404） |
| 传输 | — | SSE 推事件；一个进程多个会话，一个会话多个订阅者（扇出、慢订阅者断开） |
| 安全 | — | 127.0.0.1、启动 token、Origin/Host 校验（stdio 天然只有父进程能访问，不需要这些） |
| 前端 | 核心不认识任何前端（"All interfaces use the same agent and session mechanisms"） | 嵌入的网页，界面 = reduce(事件) |

还有两个 pi 有、goPi 阶段 3 先不做的：`agent_settled` 事件（pi 用它区分"底层运行结束"和"连重试、压缩、排队消息都处理完了"，goPi 在阶段 3 没有这些自动续跑，`agent_end` 就够了）；`new_session` / `switch_session` 之类的会话命令（goPi 用 URL 里的会话 id 代替）。

相关：`study/05-event-protocol/`、[docs/event-contract.md](../docs/event-contract.md)

## 前端技术栈：React + TypeScript + Vite，构建产物打进可执行文件

> 2026-11-13 · 来源：用户问"前端你打算使用什么技术栈"，随后说"我想使用 React 技术栈"。随后重做时加上了 Tailwind 4 和 beUI 组件（版本见 [web/package.json](../web/package.json)）。

最初曾尝试原生 HTML + ES modules（无构建步骤）的原型方案，确定改用 React 后作废并由正式前端取代。现在的做法和代价：

- **仍然是单个可执行文件**：`web/dist/` 用 `go:embed` 打进二进制，但 `go build` 之前要先 `npm run build`。`dist/` 不进 git，只提交一个占位文件，让没有构建过的 `go build` 也能通过，运行时提示"先构建前端"。
- **开发时**跑 Vite 的开发服务器（热更新），把 `/api` 代理到 Go 服务；token 和 Origin 校验要把开发服务器的源也考虑进去（`-dev-origin`）。
- **"界面 = reduce(事件)"对应一个纯函数 reducer**，用 Vitest 单独测；流式输出时按动画帧合并更新，每帧最多渲染一次。
- **不要用 `innerHTML` 插入模型输出**：模型输出（或被提示注入的文件内容）就能往页面里塞脚本，而这个页面能调用 bash。Markdown 用 react-markdown，它生成 React 元素而不是 HTML 字符串，默认不渲染原始 HTML。
- **依赖固定版本，不走 CDN**：本地工具要能离线用；字体也打包进来（`@fontsource-variable`）。

相关：[web/package.json](../web/package.json)、[server/static.go](../server/static.go)

## 实现时的四个细节：token 换 cookie、settled 和 running 同锁、慢订阅者直接断开、只认事件

> 2026-11-14 · 来源：Claude 实现 `server/` 和 `web/` 时

- **token 怎么交给浏览器**：`EventSource` 不能自定义请求头，token 没法放进 `Authorization`。终端打印 `/api/auth?token=…`，服务器验证后设一个 HttpOnly、SameSite=Strict 的 cookie，再 303 跳转到 `/`，地址栏里就不留 token 了。`/api/` 下其余接口都要 cookie 或请求头里有 token（`server/security.go`）。
- **`agent_settled` 必须和 `running = false` 在同一把锁里**：先改 `running` 再发 settled，新一次运行的 `agent_start` 可能插到上一次的 settled 前面，违反契约规则 23。反过来先发 settled 再改，前端收到 settled 立刻发下一条 prompt 时又会被 409 拒绝（`server/session.go` 的 `Prompt`）。
- **慢订阅者直接断开**：每个 SSE 连接一个缓冲 1024 的 channel，`emit` 用非阻塞发送，满了就关掉这个 channel。浏览器会带着 `Last-Event-ID` 自动重连，从内存日志补齐。agent 永远不会因为某个卡住的标签页而变慢（测试：`TestSlowSubscriberIsDropped`）。
- **刷新页面 = 从第 1 个事件重放**：前端不向服务器要"当前状态"。会话列表之外的一切都由 `reduce(事件)` 算出来，reducer 忽略已经见过的 id，所以重连时收到重复的事件也没关系（`web/src/state/reducer.ts`，测试回放 `protocol/testdata` 的 golden 流）。

## 坑：滚动容器里的 `position: absolute` 元素撑出了整页滚动条

> 2026-11-14 · 来源：在浏览器面板里验证 Web UI 时

工具卡片里有给读屏器用的 `.sr-only` 文字（`position: absolute`，没写 top/left）。对话区 `.thread` 是滚动容器，但它自己不是定位元素，这些元素就相对外层的 `.main` 定位。它们的"原本位置"在很长的对话内容里面，于是跑到了 `.main` 的下方，把整个页面撑出了滚动条，点按钮时整页会往上跳。修法：给滚动容器加 `position: relative`。排查办法：比较 `document.scrollingElement.scrollHeight` 和 `innerHeight`。（当时的 `.thread` 和 `app.css` 属于第一版 React 前端，已经删掉；现在的对话区是 beUI 的 `message-scroller`，规律仍然适用。）

> 2026-11-15 又遇到一次（用户截图：浏览器自带的滚动条出现，整页往上偏）。这次是 beUI `file-diff` 里的 `<span class="sr-only">文件改动</span>`，从它到 body 的祖先全是 `position: static`，包括 `message-scroller` 的滚动区域。用户那段 37 条的对话把页面撑到 6378px 高。修法有两层：给对话滚动区加 `relative`（[App.tsx](../web/src/App.tsx) 的 `viewportClassName`）；再给 `#root` 加 `position: relative; overflow: clip` 兜底（[layout.css](../web/src/layout.css)），这样以后再有漏网的也撑不高页面。用 `clip` 而不是 `hidden`，因为 `overflow: hidden` 的元素仍然能被 `scrollIntoView` / `focus()` 滚动。演示对话短，复现不出来；复制一份用户的会话文件到临时目录，用 `-demo -cwd <那个目录> -session-dir <临时目录>` 打开，就复现了。

## 设置页面：key 只进不出，设置在每次运行开始时读

> 2026-11-14 · 来源：用户要求"给 Web 端添加设置页面，用来配置模型等"

代码：[config/config.go](../config/config.go)、[cmd/gopi/settings.go](../cmd/gopi/settings.go)、[server/server.go](../server/server.go) 的 `handlePutSettings`、[web/src/components/SettingsPage.tsx](../web/src/components/SettingsPage.tsx)。

> 当天晚些时候改成了多个服务商，下面"优先级"和"换模型后的历史"两条已经过时，以下一节"多个模型服务商"为准；其余几条（key 只进不出、每次运行开始时读、没有 key 也能启动）仍然成立。

- **存在哪里**：`os.UserConfigDir()/gopi/settings.json`（Windows 是 `%AppData%\gopi\settings.json`），在仓库外面，key 不会被误提交。pi 把设置和 key 分成 `~/.pi/agent/settings.json` 和 `auth.json` 两个文件；goPi 只有一个。写文件先写 `.tmp` 再改名，中途出错不会留下半个文件。
- **优先级**：命令行上明确写出的参数 > 设置文件 > 环境变量 > 默认值。为了分辨"用户写了 `-model`"和"用的是默认值"，模型相关的 flag 默认值都改成零值，零值就表示没写。保存时只把用户改过的字段写进文件，其余字段继续跟随环境变量。
- **key 只进不出**：`GET /api/settings` 返回的是 `config.Public`，只有 `hasApiKey`、首尾几位（`sk-…b679`）和来源（设置文件 / 环境变量）。key 一旦到了浏览器，页面上的任何脚本都能读到。输入框留空表示"不修改"，删除要单独发 `clearApiKey`。
- **设置怎样到达已有的会话**：设置是全局的，会话各有一个 agent。没有在保存时去改每个 agent，而是用 `settingsRunner` 包住 agent：每次 `Run` 开始前读一次当前设置，调用 `SetModel` / `SetThinkingLevel`。provider 则在每次请求时才取 key。效果是"改完从下一条消息起生效，正在运行的回复不受影响"，也不需要任何锁之外的同步：server 保证一个会话同一时刻只有一次运行。对应 pi 的 `AgentSession.setModel`（换模型改的也是 agent 的状态，下一次请求生效）。
- **换模型后的历史**：`modelFor` 用端点主机名当 `Provider`。`ai.TransformMessages` 按 Provider + 模型 ID 判断历史里的思考块是不是同一个模型产生的，换了模型就不再把旧模型带签名的思考块发出去，避免 400。
- **没有 key 也能启动 Web**：以前缺 `ANTHROPIC_API_KEY` 直接退出；现在 Web 模式照常启动，首页自动打开设置页，侧栏显示"缺 API key"。这时发消息，`Run` 立刻返回错误，server 把它放进 `agent_settled.errorMessage`，对话区显示"没能开始"，不用为这种情况新增事件类型。
- **坑：`<input type="number" step={1024}>`**：默认值 16384 不是 `min(256) + 1024 × n`，浏览器认为表单不合法，静默拦下了提交（没有网络请求，也没有看到提示气泡）。改成表单加 `noValidate`、去掉 `step`，校验统一交给服务器的 `Settings.Validate`，错误信息显示在保存按钮旁边。排查办法：`form.checkValidity()`。

## 多个模型服务商：照搬 pi 的 models.json，每个会话自己选模型

> 2026-11-14 · 来源：用户给了一张"模型服务商列表"的截图，要求"能够配置和使用不同的模型……重新设计一下设置页面"

代码：[config/providers.go](../config/providers.go)（服务商、模型、key 的写法、旧格式迁移）、[config/config.go](../config/config.go)（`Store`、`Resolve`、`Overrides`）、[cmd/gopi/settings.go](../cmd/gopi/settings.go)（`settingsRunner`、`discoverModels`）、[ai/model_list.go](../ai/model_list.go)、[web/src/components/SettingsPage.tsx](../web/src/components/SettingsPage.tsx)、[web/src/App.tsx](../web/src/App.tsx) 的模型菜单。

- **数据形状照 pi**：pi 把自定义服务商放在 `~/.pi/agent/models.json`（`providers.<id>{name, api, baseUrl, apiKey, models[]}`），默认模型放在 settings.json（`defaultProvider`、`defaultModel`、`defaultThinkingLevel`）。goPi 合进一个文件，字段名不变。模型没写 `contextWindow` / `maxTokens` 时用 pi 的默认值 128000 / 16384。goPi 没有内置模型目录（pi 有 pi.dev/models），所以每个服务商都是"自定义"的。
- **key 的写法照 pi**：字面值，或者 `$NAME` / `${NAME}`，用的时候才读环境变量，这样 key 可以不落在文件里。`$$` 和 `$!` 是转义。pi 还支持 `!命令`（拿命令输出当 key），goPi 直接拒绝：设置页面能改这个字段，等于让浏览器能指定一条在本机执行的命令。
- **服务商的顺序**：JSON 对象在 Go 的 `map` 里没有顺序，设置页面上的卡片会乱跳。`Providers` 自己实现了 `MarshalJSON` / `UnmarshalJSON`，用 `json.Decoder.Token` 逐个读键，保持文件里的顺序。
- **旧格式迁移**：之前的扁平格式（`model`、`api`、`baseUrl`、`apiKey`……）读入时变成一个服务商，ID 从地址推出来（`api.deepseek.com` → `deepseek`，`localhost` / IP → `local`），下次保存时写成新格式。文件里一个服务商都没有时，环境变量 `ANTHROPIC_BASE_URL` / `ANTHROPIC_API_KEY` / `GOPI_MODEL` 组成第一个。
- **命令行参数不写进文件**：`-model`（`模型ID` 或 `服务商ID/模型ID`）选已有的模型；再加 `-api` / `-base-url` 就组成一个 ID 为 `cli` 的临时服务商；`-effort` / `-max-tokens` 只影响这次启动。以前"命令行 > 文件 > 环境变量"的逐字段合并没有了，因为字段现在属于某个服务商，跨服务商合并说不清楚。
- **每个会话自己的模型**：对应 pi 的 `AgentSession.setModel(model, {persist})`。`settingsRunner` 存的是一个 `config.Choice`（服务商 ID、模型 ID、思考强度），不是解析好的模型；每次 `Run` 前 `Store.Resolve` 一次，所以在设置页面改了地址或 key，已有的会话下一条消息就用上。选择器上换模型会同时存成新会话的默认值（pi 的 persist），会话文件里记 `model_change` / `thinking_level_change`，恢复会话时从文件里最后一条开始。模型被删了，`Resolve` 回退到默认模型，界面上显示的也是这个，所以"显示的"和"实际用的"始终一致。
- **`ai.Model.Provider` 改成服务商 ID**：以前用的是地址的主机名。`TransformMessages` 拿 Provider + 模型 ID 判断思考块是不是同一个模型产生的；同一个地址配成两个服务商时，ID 更准确。
- **思考强度按模型能力收窄**：模型没勾"思考"时 `Resolve` 一律给 `off`（pi 的 clamp），输入框里的思考按钮也不显示。
- **从接口获取模型列表**：两种协议都有 `GET …/models`，返回 `{"data":[{"id":…}]}`；Anthropic 还带 `display_name`、`max_input_tokens`。请求由服务器发（浏览器拿不到已保存的 key，而且大多数端点不允许跨域）。出错时只显示 `error.message` 那一句，不显示整段 JSON（`ai.errorMessage`，和 providers 的 `parseErrorBody` 同一个思路）。pi 没有这个功能，它靠内置目录。
- **界面**：服务商是卡片（名称、协议、key 状态、地址、模型标签，默认模型标"默认"），编辑就在卡片里展开（模板、模型表格、获取列表），删除要点两次。布局按设置栏自己的宽度变化，不按窗口宽度（Tailwind 4 的容器查询 `@container` / `@xl:`）：右栏打开时设置栏很窄，按窗口宽度会把两列挤在一起。输入框里的模型菜单列出所有服务商的模型，没有 key 的服务商的模型是灰的。

## 滚动条只在用到时出现，以及 Chromium 不按 :hover 重绘滚动条

> 2026-11-15 · 来源：用户说"浏览器侧边滑动条的设计明显有问题"

代码：[web/src/scrollbars.ts](../web/src/scrollbars.ts)、[web/src/layout.css](../web/src/layout.css) 开头的滚动条样式。

- **问题**：滚动条一直显示，细长条正好落在栏与栏的分界上（设置页的右边、左栏会话列表），看起来像多了一条分隔线，而且顶到栏的上下边。
- **改法**：平时不画滑块，鼠标所在或焦点所在的滚动区域才画；轨道两端各留 6px；指针放到滑块上时加粗。槽位（10px）一直占着，所以出现和消失时内容不跳。
- **坑**：先写的是纯 CSS `:hover::-webkit-scrollbar-thumb`。`el.matches(':hover')` 已经是 false，滑块却还留在那里。在元素上加 / 删一个 class 则马上重绘（拿红色滑块试出来的），所以改成 `scrollbars.ts` 在 `pointerover` / `focusin` 时，给从目标元素往上的每个 `overflow: auto|scroll` 容器写 `data-scroll-active`，CSS 只认这个属性。按着鼠标（拖滑块）时不更新，松开后按指针下的元素重算。
- **验证时的另一个坑**：浏览器工具的 `zoom` 是从截图里裁的，悬停后直接 zoom 可能拿到的是旧画面。判断悬停效果要先截一张新的全图。

## 第一次用真实模型跑 Web 端

> 2026-11-14 · 来源：用户要求用 DeepSeek 测试"生成一个SVG，内容是鹈鹕骑自行车"

条件：`deepseek-flash`，接口 `https://api.deepseek.com/anthropic`，思考强度 low。key 写在 scratchpad 里的临时设置文件中（`-settings`），工作目录也指向 scratchpad（`-cwd`），测完删掉。

- 过程：一共 4 轮工具调用，都经过审批：`write` 写出 pelican-bicycle.svg，`bash` 用 `ls` 检查文件并找 SVG 转换工具，`bash` 试图用 python 的 cairosvg 渲染预览图（本机没装，没有生成图片），`edit` 微调一段路径，最后用文字总结。模型会自己找办法检查产物，所以只读的工具（read）不审批、其余都审批的策略下，一个小任务也会弹好几次审批。
- 事件流：从 `/api/sessions/{id}/events` 抓下 2986 个事件，`go run ./cmd/eventcheck` 校验通过。其中 2278 个是 `toolcall_delta`：写文件时整段 SVG 作为工具参数逐字流过来。
- 用量：最后一轮显示输入 4277、输出 148、缓存命中 4096，说明 DeepSeek 的前缀缓存对 system prompt 加历史生效了。
- 可以改进的地方：等审批时，工具卡片直接显示参数的 JSON，`write` 的 `content` 和 `edit` 的 `oldText`/`newText` 里的换行显示成 `\n`，长内容很难看清。已在同一天改掉，见下一节。

## 审批卡片按工具显示参数

> 2026-11-14 · 来源：上一节的真实测试暴露的问题，用户说"改审批卡片"

代码：[web/src/components/ToolArgs.tsx](../web/src/components/ToolArgs.tsx)，测试在旁边的 `ToolArgs.test.tsx`。

- **原则**：审批的意义在于用户看清"到底要做什么"再决定，所以卡片里不放 JSON，而是按工具渲染。bash / powershell 显示终端样式的 `$ 命令` 和超时；write 显示路径、行数、大小和带行号的内容；edit 显示每处修改的删除行和新增行；read 显示路径和读取范围。
- **edit 的预览没有行号**：模型给的只是要替换的原文片段，要等工具执行、在文件里找到它之后才知道在第几行。执行成功后，结果里有 `tools/diff.Display` 生成的带行号的 diff，这时就不再重复显示预览，只显示真正的 diff。
- **流式阶段和兜底**：参数还在 `toolcall_delta` 里一段段到达时，`tool.args` 还没有，只能显示拼到一半的原文；`toolcall_end` 之后才换成结构化视图。审批发生在参数完整之后，所以审批时一定能看到结构化视图。参数不符合工具的格式（模型偶尔给错字段）或者是不认识的工具时，退回格式化的 JSON：宁可难看，也不能漏掉信息。
- **长内容折叠**：超过 20 行先只显示前 20 行，下面有"展开全部 N 行"。展开后的高度上限是 60vh，在框内滚动。
- **测试方法**：组件测试不装 jsdom，直接用 `react-dom/server` 的 `renderToStaticMarkup` 把组件渲染成 HTML 字符串，再检查里面的内容。vitest 的环境仍然是 node。

## Inspector：原始响应怎么进事件流，前端怎么存几千个事件

> 2026-11-14 · 来源：实现阶段 7

**原始响应为什么是"一次请求一个事件"**：provider 每收到一个 SSE 事件就调一次 `StreamOptions.OnRawEvent`。如果每个原始事件都变成一个线上事件，事件日志里每个片段就有两份（原始的一份、翻译成 `message_update` 的一份），SSE 连接上的量也翻倍。所以 agent 在这次请求里先把它们收集起来（`agent/loop.go` 的 `rawCollector`，带锁，因为 `OnRawEvent` 在 provider 的 goroutine 里调用），等 `message_end` 之后一次发出 `response_raw`，超过 2 MiB 就截断。provider 关闭流之前已经交完了全部原始事件，所以 `message_end` 时拿到的是完整的。

**为什么默认关闭**：`request_sent` 的请求体包含完整的对话历史，每次请求都发一遍；`response_raw` 包含回复的每个片段。打印模式不需要它们，所以是 agent 的选项（`EmitRequestSent` / `EmitResponseRaw`），只有 Web 模式打开。事件日志只在内存里，不写会话文件，重启服务后只剩消息本身（Inspector 的"用量"页会从 `session_loaded` 的消息里补出恢复的那些回复）。

**假 provider 也有"原始流"**：faux 没有线上格式，就把它发出的每个 `ai.Event` 的 JSON 当作原始事件交出来。这样演示模式下"响应"页也有内容，而且能直接对照：真实 provider 的原始流经过 `ai` 层翻译后，正好变成这些 `ai.Event`。

**前端存日志**：Inspector 要列出全部事件，流式输出时每秒几百个。如果每来一个事件就 `setState([...log, env])`，复制数组的总代价是事件数的平方。App 里把日志放在 `useRef` 的数组里原地追加，再用一个版本号通知重新渲染，并且合并到下一帧（`requestAnimationFrame`），一帧最多渲染一次。列表本身在 `useMemo` 里按筛选条件算出来，隐藏的 delta 折叠成一行。

**没有费用**：原型的"用量"页有费用卡片，但 goPi 没有模型价格表（`ai.Usage.Cost` 一直是 0，见 open-questions.md 的"模型元数据从哪来"），所以换成"输入 / 缓存命中 / 输出"三张卡片。

相关：[web/src/components/Inspector.tsx](../web/src/components/Inspector.tsx)、[agent/loop.go](../agent/loop.go) 的 `rawCollector`、[docs/event-contract.md](../docs/event-contract.md) 的 `response_raw`

## 用 UI Hub 的真组件搭第二版原型

> 2026-11-14 · 来源：用户说"我的 UI hub mcp 中有很多 agent 可以使用的组件，参考借鉴和使用，在当前 web 端 UI 的基础上设计一个新的原型"。该方案最终被采纳并落地为正式前端 [web/src/](../web/src/)。

![UI Hub 设计效果，浅色](images/gopi-prototype-hub-light.png)

- **"借鉴"和"使用"的区别**：第一版原型照着 UI Hub 的设计用原生 JS 重写；第二版直接用 `ui_hub_scaffold` 把 React 源码拷进来使用。直接用的好处是交互细节（测量高度的动画、减少动效、焦点管理）都是现成的；代价是多了一套依赖（React 19、Tailwind 4、motion），而且组件里写死的英文需要维护本地汉化补丁。
- **数据层不动，只换画法**：界面重做时直接复用了 `api.ts` 和 `reducer.ts`。这再次验证了"界面 = reduce(事件)"的好处：换一整套界面，状态的来源一行都不用重写，golden 事件流的测试照样覆盖。
- **映射集中在一个文件**：组件说的是 running / success / pending，goPi 说的是 pending / waiting / approval。`adapters.ts` 是唯一翻译的地方，读它就知道两套概念怎么对应。
- **组件状态不够用时，宁可少画也不要画错**：`tool-result` 没有"排队中"，用 running 会让排队的工具看起来在跑。这是 UI Hub 自己写下的反例 `fake-loading`。
- **demo 是参考，不是模板**：UI Hub 的记录里 `demo.tuning` 列出官方预览为了自己的容器写死的值，`demo.omitted` 列出它没传的可选 prop。照抄 tuning 的值，在别的容器里会坏。
- **坑**：Vite 的 `localhost` 在这台机器上只绑 IPv6 `[::1]`，浏览器面板和 curl 都连不上；改成 `host: '127.0.0.1'`。

## 按原型重做正式前端时踩到的坑

> 2026-11-14 · 来源：用户说"按照原型来设计当前的 Web 端"。结果见 `web/src`，架构说明在 CLAUDE.md 的 `web/` 一条。

- **自己写的 CSS 盖过了 Tailwind 工具类**：`layout.css` 没有放进任何 layer，而 Tailwind 4 的工具类在 `@layer utilities` 里；不在 layer 里的样式优先级永远更高，所以元素上写的 `justify-start` 不生效（"设置"按钮的文字居中了）。解决：`@import './layout.css' layer(components);`。
- **shiki 把 11 MB 打进了 dist**：组件写的是 `import { createHighlighter } from "shiki"`，完整包带两百多种语言。dist 要 go:embed 进可执行文件，所以在 Vite 里把裸的 `shiki` 别名到一个只带 5 种语言、用 JS 正则引擎的小模块（`src/shiki-lite.ts`），dist 降到 1.5 MB。组件源码不用改。
- **React 19 去掉了全局的 `JSX` 命名空间**：`JSX.Element` 要改成 `ReactElement`（或 `React.JSX.Element`）。
- **升级时 npm 的 peer 冲突**：Vite 8 要求 `@types/node` ≥ 22.12；旧的 lockfile 还钉着 `@vitejs/plugin-react` 4，要删掉 lockfile 重新解析。
- **审批卡的 Allow once / Approval required 还是英文**：这是组件源码里写死的，UI Hub 的约定是不改组件，要中文得给组件加文案 props。记在待办里。（2026-11-14 已解决，见下一节。）

## 打磨：原生控件、滚动条和中英混排

> 2026-11-14 · 来源：用户截图指出接口地址框右边的粗三角、带上下箭头的滚动条，说"UI 还有很多地方很粗糙"。改动在 `web/src/components/SettingsPage.tsx`、`web/src/layout.css`、`web/src/App.tsx`、`web/src/components/SidePanel.tsx`。

**粗糙感大多来自浏览器自己画的东西。** 页面别处都已经换成了 beUI 的样式，剩下的原生控件就特别显眼，而且没法换肤：

| 原来 | 问题 | 换成 |
|---|---|---|
| `<input list>` + `<datalist>`（模型 ID、接口地址） | 右边的三角和弹出的列表是浏览器画的，深色下是一块白色的系统列表 | 手写的 `Combobox`：输入框 + 右侧 chevron + 自己画的候选列表（WAI-ARIA combobox，↓/↑/Enter/Esc），候选带厂商标签 |
| `<select>`（接口协议、思考强度） | 箭头和展开的菜单是系统样式 | beUI 的 `Select`（`motion/select.tsx`，项目里本来就有） |
| `<input type="checkbox">` | 系统蓝色方框 | `role="switch"` 的开关 |
| `<input type="number">` | 悬停时冒出上下小箭头 | CSS 隐藏小箭头，右侧显示约数（`≈ 384K`），省得数零 |
| Windows 经典滚动条 | 粗、带上下箭头，深色下是灰色的块 | `::-webkit-scrollbar` 细圆滚动条，不要箭头按钮；Firefox 用 `scrollbar-width: thin` |

几个细节：

- **两套滚动条写法要分开**：Chromium 里只要元素上设了标准的 `scrollbar-width`/`scrollbar-color`，`::-webkit-scrollbar` 就全部失效，所以标准属性放进 `@supports not selector(::-webkit-scrollbar)`，只给 Firefox。
- **`color-scheme` 也要挂在 `html` 上**：beUI 只在 `body.beui-scope.dark` 上设 `color-scheme: dark`，页面级的滚动条、自动填充的底色由根元素决定，所以 `main.tsx` 给 `html` 也加 `.dark`。
- **圆角和高度对齐**：beUI `Select` 的触发按钮是 12px 圆角，表单里其他输入框原来是 8px，并排时一眼能看出不齐，统一成 `rounded-xl` 和 36px 高。
- **beUI `Select` 的触发按钮拿不到外部 id**，`<label for>` 连不上，所以 `Field` 组件对这类控件用 `role="group"` + `aria-labelledby`。
- **保存条贴在底部**（`sticky bottom-0`）：窗口矮时不用滚到底才能保存；没保存的修改会显示"有未保存的修改"。

**中英混排：决定改组件源码里的字符串。** 原来的约定是 beUI 源码一字不改，但审批卡的 Allow once、工具结果的 Completed、活动面板的 Run / Read 都没有 props 可以传，界面上中英混排很显眼。权衡后只做最小的例外：**只换字符串，不动结构、样式和逻辑**，清单写在 `web/src/components/beui/LOCAL-PATCHES.md`，以后从 UI Hub 重新同步时照着补回来。活动面板的工具行原来把 `action` 首字母大写显示，现在查一张 `ACTION_LABELS` 表；图标仍然按英文的 `action` 选，所以适配层（`adapters.ts`）不用动。

**窄屏下右栏关不掉。** 1100px 以下右栏是盖在对话上的浮层，原来只能按 Alt+B 关。现在加了遮罩（点外面关）和右栏标题栏的 × 按钮（宽屏时也有用）。

**欢迎页太空。** 加了三条示例（点一下填进输入框并聚焦，不直接发出去，可以先改），以及模型和工作目录。空的"活动 / 改动"页加了图标。

**还剩的两处原生：悬停提示和密码框的小眼睛（2026-11-14，用户问"是否还存在原生组件"后让换掉）。**

- **悬停提示**：`title` 属性的提示由浏览器画（样式、延迟、位置都管不了），我们自己的代码里有 20 处，beUI 组件里也有几处。没有给每个元素包 `<Tooltip>`，而是写了一个全页共用的 `TooltipLayer`（`web/src/components/TooltipLayer.tsx`，挂在 `main.tsx`）：在 document 上监听 `pointerover`/`focusin`，找到最近的带 `title` 的元素，**把 `title` 挪到 `data-tip`**（原生提示就不会出来），再用 portal 画一个反色小框。好处是大家照常写 `title`，beUI 组件里的也一起换掉，组件源码不用改。React 只在 prop 变化时才写 DOM 属性，所以挪走的 `title` 不会被立刻写回来；值变了 React 会重新写上，下次悬停再挪一次。
  - 行为：悬停 450ms 后出现，刚有提示消失不到 300ms 就立即出现（在一排按钮上划过时不用每个都等）；Tab 聚焦（`:focus-visible`）立即出现，鼠标点出来的焦点不算；按下鼠标、Esc、滚动、改窗口大小都会关；默认放在元素下方，放不下放上方，左右夹在视口里；触屏不显示。
  - 读屏：`title` 原本会成为元素的描述，挪走后提示显示期间用 `aria-describedby` 指向提示框；元素没有 `aria-label` 又没有文字时，把提示文字补成 `aria-label`，不让纯图标按钮变成没名字的按钮。
- **密码框的小眼睛**：Edge 会在 `type="password"` 里自己加一个"显示密码"按钮（`::-ms-reveal`），Chrome 没有。CSS 把它隐藏，换成设置页自己的 `SecretInput`：有内容时右侧出现 Eye / EyeOff 按钮（`aria-pressed`），输入框清空（保存或还原后）自动回到隐藏，新粘贴的 key 不会直接明文显示。能显示的只有刚粘贴、还没保存的 key，已保存的 key 服务器根本不发给浏览器。

现在页面上浏览器自己画的只剩输入框本身（原生 `<input>`/`<textarea>`/`<button>`，套了样式，有意保留：输入法、键盘、读屏、自动填充都最可靠）、Firefox 的滚动条（只能调粗细和颜色）和自动填充时的底色。

另一个踩到的坑：Vite 的热更新在**一次保存里先用到、后 import** 的情况下（这次是先写了用 `FolderTree` 的代码，再补 import）可能卡在旧版本，页面报 `FolderTree is not defined` 白屏，刷新也没用；重启 Vite 就好。

## 任务用时：实时的从事件算，恢复的从会话文件算

> 2026-11-15 · 来源：用户要在每个任务后面显示"用时 2分钟 3秒 ›"

"任务"= 一次运行：从第一个 `agent_start` 到 `agent_settled`。中间的自动重试会再发 `agent_start`，插话和追加也在同一次运行里，所以 reducer 另记一个 `taskStartedAt`（第一次 `agent_start` 时记，重试不重置），`agent_settled` 时用两者的 `at` 相减，往对话里追加一个 `duration` 条目（[web/src/state/reducer.ts](../web/src/state/reducer.ts)），被中断或出错的标上"已中断 / 出错"。用时包括等待审批、重试等待的时间——这就是用户实际等了多久。点这一行打开右栏的"活动"页。

难点是**恢复的会话没有事件**：`session_loaded` 只带消息，事件的 `at` 已经没了；消息自己的 `timestamp` 是开始的时间（assistant 消息是开始流式输出的时刻），拿它算会漏掉最后一条回复的生成时间。会话文件里每个条目还有一个写入时间（`Entry.Timestamp`），而条目在 `message_end` 才写入，所以"最后一个条目的写入时间"就是任务结束的时刻。`session.Manager.TaskDurations`（[session/manager.go](../session/manager.go)）据此算出 `{用户消息 timestamp: 毫秒}`，经 `protocol.TaskTimer` 放进 `session_loaded.taskDurations`。

怎么分辨插话和新任务：插话、追加是运行中发出的，它的 `timestamp` 早于上一个条目的写入时间；新任务的用户消息一定是在上一次运行结束后发出的。这样恢复出来的切分和实时的（按整次运行）一致。没有回复的任务记为 0：界面不显示，但仍然知道那里是新任务的开始，不会把上一个任务的用时放错位置。测试：[session/task_durations_test.go](../session/task_durations_test.go)、[web/src/state/reducer.test.ts](../web/src/state/reducer.test.ts)。

## 2026-11-15 的设计检查：还要打磨的地方

> 2026-11-15 · 来源：用户问"Web 端的设计还有什么问题"。用 demo 模型在 1440/1280 宽、375 宽（手机）、深色和浅色下实际走了一遍，并用脚本量了文字大小和对比度

结论按影响排序（同一天用户说"全部都改"，改法见本节末尾）：

1. **小字太多、对比度不够**：工具行的元信息（`已允许 · 113ms`、工具名 `bash`/`read`）只有 11–12px，对比度约 2.5:1（WCAG 正文要 4.5:1）；键盘提示、Inspector 时间戳、"演示"标记都是 10px。
2. **会话操作分散、措辞撞车**：重命名、复制、导出同时在侧栏行菜单和输入框的 + 菜单里；行菜单里"复制会话"（克隆）挨着"复制会话 ID"（拷贝到剪贴板），"复制"一词两义；"打开"是多余项。+ 菜单 8 项、每项两三行说明，又窄又长。
3. **手机宽度**：侧栏堆在对话上面、不能收起，占掉约三分之一屏；桌面上打开过的右栏刷新后在手机上直接盖满全屏；键盘快捷键提示和悬停提示（触屏上点一下就卡住不消失）在手机上没用。
4. **设置页回不去**：唯一的"返回对话"在页面最底部；设置页顶栏还留着 Inspector 按钮；侧栏里会话行和"设置"同时显得被选中。
5. **重复信息**：模型名同时出现在顶栏副标题、输入框的模型按钮和空状态里；顶栏的 Inspector 按钮和右栏的 Inspector 标签页功能相同。
6. 小问题：当前会话在侧栏里的选中底色在浅色主题下几乎看不出；会话名过长时悬停会滚动（跑马灯），读起来晃；"用时"把等审批的时间也算进去，没有区分。

检查时的两个误判，记下来避免再犯：
- 浅色主题下截到"黑色输入框"，其实是切换主题时 `transition-colors` 的过渡帧，算一下元素的 computed style 才确认没问题。
- 浏览器面板隐藏时 `requestAnimationFrame` 不跑，SSE 按帧合批的界面会"卡"两秒才更新，这是测试环境造成的，不是 bug。

**怎么改的（2026-11-15）**，原则是 beui 源码不动，只在 `theme.css` 里覆盖颜色和字号：
- 小字：goPi 自己的 10px 升到 11px（只用于角标），11px 升到 12px；工具行元信息和工具名在 `theme.css` 里恢复成完整的 muted-foreground，浅色下状态字换深一档（emerald/rose/blue-700）。量过：浅色下元信息 5.9:1。
- 菜单：`+` 菜单只剩"压缩上下文 / 重新读取项目资源 / 会话统计"，每项一行说明；当前会话的重命名、克隆、导出放到标题栏新加的"⋯"（[SessionMenu.tsx](../web/src/components/SessionMenu.tsx)）；clone 统一叫"克隆会话"；左栏行菜单去掉"打开"。
- 手机：≤720px 时左栏变成抽屉（标题栏左边的菜单按钮打开，点遮罩或选会话收起）；窄屏（≤1100px）每次打开页面右栏都先关着；`(hover: none) and (pointer: coarse)` 时不显示按键提示。悬停提示卡住是测试工具用鼠标事件模拟触屏造成的，TooltipLayer 本来就忽略 `pointerType === "touch"`。
- 设置页：标题栏右边是"返回对话"，不显示右栏和它的按钮；Alt+I 会先回到对话。
- 重复信息：去掉标题栏的"模型 · 思考"副标题、欢迎页的"模型"一行、标题栏的 Inspector 按钮（Alt+I 照旧）。
- 左栏：选中的会话用主色淡底加左边线；长名字不再跑马灯，改成省略号（CSS 压住 motion 的行内 transform）。
- 用时：reducer 记下等审批的时间（审批一次只问一个，一个起点 `approvalSince` 就够），显示成"用时 10秒（其中等你审批 8秒）"；恢复的会话只有总时长。

## 换会话时从头滑到底、改动页看不清

> 2026-11-15 · 来源：用户反馈"每次切换或进入会话都从第一条消息滑到最下面"，以及右栏"改动"页（截图里四项都显示成 `C:/Users/48174/Desktop/Temp/duck-…`，长行被截在右边）

**滑动的原因**：换会话时 [useGopi.ts](../web/src/useGopi.ts) 把 view 清空、从第 1 个事件重新订阅，内容从空变成整段历史；beui 的 MessageScroller 用 ResizeObserver 盯着内容高度，一长高就 `scrollTo({behavior: "smooth"})`，于是从顶部一路滑下去。改法（[App.tsx](../web/src/App.tsx) 的 `jumpPending`）：
- MessageScroller 按会话 `key` 重新挂载，"是否跟随底部"不从上一个会话带过来；
- 换会话后 `smooth={false}`，等历史第一次画出来，在 `useLayoutEffect` 里（浏览器绘制之前）直接 `scrollTop = scrollHeight`，500ms 后再恢复平滑，之后的新输出照样平滑跟随；
- 一开始按"事件安静 400ms、最多 2 秒"猜时间，从磁盘打开的会话要 1.5 秒以上才有内容，猜不准，所以改成"内容到了再跳"；
- 定时器不放进 effect 的清理里：items 在 500ms 内再变一次，清理会把它取消，平滑就再也不恢复；
- 有历史的会话（有标题或服务器上已有事件）在回放到达前先空着，不再闪一下欢迎页。

**改动页**：
- 路径：模型给的常是绝对路径，FileDiff 标题只有一行、末尾截断。[FileLabel.tsx](../web/src/components/FileLabel.tsx) 把文件名放前面、目录变淡放后面（在工作目录里写相对路径），截掉的是目录；工作目录用 React context 传，不用穿过 Thread 的每一层。
- 同一个文件改几次就有几项、标题一模一样：[SidePanel.tsx](../web/src/components/SidePanel.tsx) 的 `changesByFile` 按文件合并，中间插"── 第 N 次 · edit ──"分隔，+N −M 是合计，标题后面写"4 次"。对话里的每次改动仍然各自显示。
- 长行：代码行 `whitespace-pre`，视口又是 `scrollbar-hide`，看不到也拖不动。`theme.css` 里改成 `pre-wrap` + `overflow-wrap: anywhere`（SVG 的 `d` 属性这种长串也能断开），行号列是 grid 的独立列，折行后对齐在第一行。

验证时的坑：浏览器面板隐藏时不出帧，按帧合批的 SSE 不会更新界面，用定时器采样 `scrollTop` 全是 0；截图会强制出一帧，所以用"点一下、连拍几张"来看有没有滑动。

## 底部输入栏的打磨

> 2026-11-15 · 来源：用户截图"底部输入栏再优化打磨一下"

- **文字被截掉下半截**（"goPi" 的 g）：beui 的 PromptInput 把 textarea 高度设成正好 n × 24px，但 textarea 是 border-box，`pt-1.5` 的 6px 也算在里面，内容区只剩 18px。在 `theme.css` 里把 padding 换成 margin。顺带把字号提到 15px，组件用来量行数的隐藏 div 也要一起改，不然折行位置不同、高度算错。
- **覆盖写在哪个文件**：`layout.css` 是用 `@import … layer(components)` 引进来的，组件自己的 Tailwind 工具类（`border-border/80`、`pt-1.5`、`disabled:opacity-50`）在 utilities 层，层的顺序决定胜负，和选择器优先级无关，所以写在 layout.css 里的覆盖不生效。要覆盖 beui 组件的工具类，就写在不分层的 `theme.css` 里。goPi 自己的类名（`.ws-pill`、`.ws-hint`）放 layout.css 没问题。
- **工具行**：左边一组是往消息里加东西的（+ 菜单、图片），竖线右边一组是这次怎么跑（思考强度、模型；运行中换成插话 / 追加）。按钮都做成有底色的胶囊。思考强度写中文档位并带图标（和设置页用同样的词）。模型按钮上只写模型名，服务商名只在下拉菜单里显示。没字时发送按钮是中性灰底，不是看着像坏掉的暗蓝色。
- **提示行**：只留 Enter / Shift+Enter / `/`，运行中是 Enter / Alt+Enter / Esc。新会话、Inspector、粘贴图片这几条移到各自按钮的悬停提示里。键名改成无描边的浅底小块。
- **手机**：插话 / 追加不折行（`flex-none whitespace-nowrap`）；模型按钮可以缩短，不压到停止按钮；标题栏的进度在手机上不显示，标题才不会被挤成"go…"。

## 表格渲染和悬浮输入栏（2026-11-16）

**问题**：模型回复里的 Markdown 表格显示成一串 `| 序号 | 任务 | … |`；输入栏固定在对话下面，不是悬浮的。

- **表格为什么不显示**：react-markdown 默认只支持 CommonMark，表格、删除线、任务列表、裸链接都是 GFM（GitHub 风格）扩展，要加插件 `remark-gfm`（`remarkPlugins={[remarkGfm]}`）。插件数组和 `components` 写成模块级常量（[Thread.tsx](../web/src/components/Thread.tsx) 的 `MD_PLUGINS`/`MD_COMPONENTS`），不在每次渲染时新建。`components.table` 把表格包进 `.gopi-table`，列多的表格只在自己内部横向滚动，不把对话撑宽。
- **悬浮输入栏的做法**：[App.tsx](../web/src/App.tsx) 里把对话滚动区和输入栏包进 `.ws-stage`（`position: relative`），输入栏 `position: absolute; bottom: 0` 浮在对话上，后面一段渐变遮罩让经过的文字淡出。关键是**给对话底部留出输入栏的高度**，否则最后一条消息被盖住：输入栏高度会变（多行、图片、排队消息、错误提示），所以用 `ResizeObserver` 量出来写成 CSS 变量 `--compose-h`。留白加在**内容**元素上而不是滚动视口的 padding 上：MessageScroller 观察的是内容的高度，内容变高它才会跟随滚到底。

## 右栏的性能和重新设计（2026-11-16）

> 来源：用户问"右侧栏怎么优化，提高性能，设计更合理方便"，然后要求"性能和设计一起"做。

**性能：找到的几个热点和修法**
- **隐藏的页签一直在渲染**：beui 的 `TabsContent` 为了让隐藏内容留在 DOM 里，不卸载不显示的页，只加 `hidden`。于是看"活动"时 Inspector 的事件列表每帧也重算。修法在宿主里，不改组件：[SidePanel.tsx](../web/src/components/SidePanel.tsx) 只给当前页传 children。教训：用第三方 Tabs 之前，先确认它会不会卸载隐藏的页。
- **每秒的计时让整个会话重绘**：`runsOf(view, now)` 依赖 `now`，运行中每秒一次，所有段都重建。现在 `runsOf` 只依赖 view，进行中那段的秒数在外面算。每段是一个 `memo` 组件，比较的是 `run.deps`（这段用到的 Item 和 ToolView 对象）：reducer 不可变，引用没变就是内容没变。这和 Thread 的 `Turn` memo 是同一个思路。
- **diff 每个 delta 都重新解析**：[adapters.ts](../web/src/components/adapters.ts) 的 `fileChange` 用 `WeakMap<ToolView, …>` 按对象缓存。同样是靠不可变性，WeakMap 也不挡垃圾回收。`useChangesByFile` 再记住上一次的输入，输入都没换就返回上次合并好的结果。
- **只追加的日志要增量扫描**：Inspector 的 `useLogScan` 记住扫到了第几个，只处理新来的事件；log 被清空（第一个元素换了或者长度变短）时从头扫。行里只存 log **下标**，不存 Envelope：useGopi 会把旧的请求体换成 `omitted` 占位来省内存，行里留着旧对象就等于没省。
- **虚拟列表**：事件行高固定为 24px，所以 `scrollTop / 24` 就是第一行可见的行号，前后各多画 12 行。用一个撑高度的 div 加绝对定位的行来实现，不需要库。停在底部时自动跟着新事件往下走，往上翻了就不动。

**设计**
- 活动页可以当目录用：点一步，对话滚到那一段并闪一下（Thread 里的 `data-anchor="item:<key>" / "tool:<id>"`，App 的 `jumpTo`）。窄屏上右栏盖着对话，所以先把右栏关掉。
- Inspector 从"事件 / 请求 / 响应 / 用量"改成"事件 / 调用 / 用量"：一次模型调用是一页，请求体、原始流、usage 和耗时放在一起。配对规则是：`request_sent` 开始一次调用，之后同 turn 的第一个 `response_raw` 和第一个 assistant `message_end` 归它。事件页选中 request/response 可以直接跳过去。
- 请求体是可折叠的 JSON 树，每层标出条数和序列化后的大小，一眼能看出上下文花在 system、tools 还是 messages 上。
- 事件可以搜索（类型、工具名、toolCallId、#序号），选中一行在下面看 JSON，并且可以复制。
- 改动页上面加了一行总览（几个文件、合计 +/−、每个文件一个按钮，点了展开并滚过去），还有全部展开 / 收起。
- 右栏宽度可以拖（320–760px，不超过窗口的 60%），双击恢复默认，方向键也能调，宽度存在 `gopi.panelWidth`。运行中，活动页签上有一个小圆点。

## 桌面端沿用 UI Hub 的 agent-workspace 配方（2026-12-10）

**问题**：用 GPUI 做桌面端原型时，界面怎么设计才不复杂？（用户提示可以参考 UI Hub MCP 里的 Agent 设计。）

- UI Hub MCP（`ui-hub-mcp`，Web UI 用的 beUI 组件也来自这里）的 `ui-hub://recipes` 里有两个 agent 配方：`agent-chat`（侧栏历史 / 对话 / 输入框）和 `agent-workspace`（侧栏 / 计划 + 活动 + 证据 + 产物 / 审批浮层）。桌面原型只取侧栏、活动（对话流里的工具卡片）、产物（diff）和审批，计划、引用这些槽位不做。
- 两条约束直接拿来用：**活动只追加**（工具卡片状态只往前走，失败原地标出，不改写历史）和**每个视图只有一个主操作**（"总是允许""拒绝"用次要样式）。
- 审批不用浮层，内嵌在工具卡片里（Web 端已是这样，`beui:tool-approval`），避免反模式 `modal-in-tab` 那类焦点和层级问题。
- 设计稿：[docs/desktop-prototype.md](../docs/desktop-prototype.md)。

## 桌面端输入栏底部：模型 / 审批模式 / 上下文（2026-12-10）

**问题**：用户给了一张截图（某个 agent 产品的输入栏：模型菜单、Turbo 审批开关、上下文圆环，点开是"Instructions and tools / Conversation / Free"），希望桌面端输入栏底部也有这三样，用量（Usage）不要。

- 原型已加（Artifact 链接见 [docs/desktop-prototype.md](../docs/desktop-prototype.md)）：模型菜单按服务商分组、没 key 的灰掉，思考强度放在同一个菜单里（原来标题栏的模型和思考按钮去掉了）；审批模式是"默认审批 / Turbo"两项；上下文圆环超过自动压缩阈值时变黄，弹层里画出阈值线并给"立即压缩"。
- 两个 RPC 缺口：运行时切换审批模式没有命令（Web 端是写 `settings.json` 的 `approvalMode`），以及 `SessionStats` 只有总数、没有"指令和工具"的部分。打算加 goPi 自己的 `set_approval_mode` 命令和 `systemPromptTokens` 字段，细节在设计文档第 7 节。

## 桌面端设置页：按"保存在哪里"分类（2026-12-10）

**问题**：桌面端的设置页怎么设计？（同时去掉了标题栏上的模型和思考强度，它们只留在输入栏。）

- 四个分类：模型服务商、对话、工作区、通用。前两类改的是 gopi 的 `settings.json`（和 Web UI、所有工作区共用），后两类是桌面端自己的 `desktop.json`。每个分类开头写明保存位置，避免用户以为"在这个工作区改的只影响这个工作区"。
- 服务商编辑沿用 Web 设置页的思路：卡片内展开表单，key 用密码框、留空保持不变，只显示末四位或 `$环境变量`；默认模型所在的服务商不能删。每个表单只有"保存"一个主按钮。
- 设置命令是 Web 端已有 HTTP 接口的 RPC 版本（`get_settings`、`put_provider` 等，见 [docs/desktop-prototype.md](../docs/desktop-prototype.md) 第 3、7 节）。改共享设置时用哪个工作区的进程都行，其他进程每次运行前重新读设置。

## 桌面端第一版：GPUI 落地时踩到的坑（2026-12-11）

**问题**：用户说"按照原型，用 GPUI 开始构建桌面端程序"。代码在 [desktop/](../desktop/)，现状见 [docs/desktop-prototype.md 第 0 节](../docs/desktop-prototype.md#0-现状2026-12-11)。

- **版本**：GPUI 组件库已经改名 `gpui-kit`（0.13）。它固定一份 Zed GPUI 快照 `gpui-pre` 0.3.16，应用只依赖它一个就行。这份快照用了 Rust 1.100 才稳定的 `str::trim_prefix`，1.99 编不过（E0658），所以要先 `rustup update`。
- **界面 = reduce(事件) 在 Rust 里照样成立**：`state.rs` 是 `reducer.ts` 的移植，读同一批 `protocol/testdata/*.jsonl`，两个前端对同一个事件流得出同样的条目。不同的是 Rust 版就地修改状态：GPUI 不靠引用比较判断重绘，改完调用 `cx.notify()` 就行。
- **合批**：读线程把记录推进通道。界面任务 `await` 到第一条后，用 `try_recv` 把已经到的记录全取出来，一起处理，最后只 `notify` 一次。流式输出时一秒几十个 delta，也不会每个都重绘。
- **借用规则改变了写法**：Rust 2024 里 `-> impl IntoElement` 会捕获 `&mut self` 和 `cx` 的借用，连续调用两个这样的渲染函数就报 E0499。渲染辅助函数改成返回 `AnyElement`。
- **回车发送**：`TextareaState::submit_on_enter(true)` 让 Enter 发出 `PressEnter`，Shift+Enter 换行；`secondary`（Ctrl）用来区分"追加"。
- **验证界面**：computer use 只能授权已安装的应用，刚编出来的 exe 不能授权。这次改用 PowerShell 的 `PrintWindow` 截窗口（要先 `SetProcessDPIAware`，否则在高 DPI 屏上只截到左上角）。不能点按钮，所以加了 `GOPI_DESKTOP_PROMPT`（启动后自动发一条消息）做冒烟测试，交互逻辑交给 `cargo test` 的端到端测试。
