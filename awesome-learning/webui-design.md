# Web UI 设计

完整的原型说明（借鉴了哪些组件、事件契约草案）见 [docs/webui-prototype.md](../docs/webui-prototype.md)。这里只记录背后的原则。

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

相关：[docs/learning-tasks.md](../docs/learning-tasks.md) 的阶段 3（T3.2、T3.4、T3.5）、`study/05-event-protocol/rpc-mode.ts` 的命令分派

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

相关：[docs/learning-tasks.md](../docs/learning-tasks.md) 阶段 3 开头的"和 pi 的对应"、`study/05-event-protocol/`

## 前端技术栈：原生 HTML + ES modules + CSS 变量，不要构建步骤

> 2026-11-13 · 来源：用户问"前端你打算使用什么技术栈"

- **沿用原型的做法**：原生 HTML、ES modules、CSS 自定义属性（设计 token），没有 npm、没有打包，`go:embed` 打进二进制。理由：单个可执行文件就能跑；改一个文件刷新就生效；"界面 = reduce(事件)" 用一个 `handle(event)` 函数就能表达，不需要框架的状态管理。
- **第三方库只放进仓库，不走 CDN**：Markdown 渲染（例如 `marked`）和代码高亮（例如 `highlight.js`），以固定版本的 ESM 文件放在 `web/static/vendor/`，附上许可证。原因：本地工具要能离线用，并且可以设置 CSP `script-src 'self'`。
- **原型里要补的两处**：①手写的 `markdown()` 把模型输出经 `innerHTML` 插入页面，必须保证先转义 HTML，否则模型输出（或被提示注入的文件内容）就能往页面里塞脚本，而这个页面能调用 bash；②每个 `text_delta` 都整段重新渲染 Markdown，长回复是 O(n²)，要用 `requestAnimationFrame` 合并，每帧最多渲染一次。
- **测试**：reducer 等纯函数用 Node 自带的 `node:test` 测（不引入依赖）；端到端靠浏览器手动检查。
- **什么时候换**：如果 `app.js` 涨到两三千行、组件之间开始互相读状态，可以换成 Preact + htm，它同样不需要构建步骤。不选 React + Vite，因为要引入 Node 工具链和构建产物，违背单文件分发。

相关：`web/prototype/app.js` 的 `markdown`、`handle`；[docs/harness-plan.md](../docs/harness-plan.md) 的 A7
- **更新（2026-11-13，来源：用户说"我想使用 React 技术栈"）**：正式前端改用 **React + TypeScript + Vite**，上面"不要构建步骤"的方案作废，原型保留作参照。做法和代价：
  - 构建产物 `web/dist/` 用 `go:embed` 打进二进制，所以仍然是单个可执行文件；但 `go build` 之前要先 `npm run build`。`dist/` 不进 git，只提交一个占位文件，让没有构建过的 `go build` 也能通过，运行时提示"先构建前端"。
  - 开发时跑 Vite 的开发服务器（热更新），把 `/api` 代理到 Go 服务；token 和 Origin 校验要把开发服务器的源也考虑进去。
  - "界面 = reduce(事件)"正好对应 `useReducer`：reducer 是纯函数，用 Vitest 单独测。每条消息用 `React.memo` 包起来，流式输出时只有正在更新的那条重新渲染；React 18 起状态更新会自动批处理，逐 delta 全量重渲染的问题基本消失。
  - Markdown 用 react-markdown（加 remark-gfm 和代码高亮插件），它生成 React 元素而不是 HTML 字符串，原型里 `innerHTML` 的 XSS 风险自然没有了。
  - 线上事件的 TypeScript 类型可以照着 pi 的 `AgentEvent`、`AssistantMessageEvent` 写，和 `docs/event-contract.md` 保持一致。
  - 依赖版本固定在 `package-lock.json` 里，不从 CDN 加载。

## 实现时的四个细节：token 换 cookie、settled 和 running 同锁、慢订阅者直接断开、只认事件

> 2026-11-14 · 来源：Claude 实现 `server/` 和 `web/` 时

- **token 怎么交给浏览器**：`EventSource` 不能自定义请求头，token 没法放进 `Authorization`。终端打印 `/api/auth?token=…`，服务器验证后设一个 HttpOnly、SameSite=Strict 的 cookie，再 303 跳转到 `/`，地址栏里就不留 token 了。`/api/` 下其余接口都要 cookie 或请求头里有 token（`server/security.go`）。
- **`agent_settled` 必须和 `running = false` 在同一把锁里**：先改 `running` 再发 settled，新一次运行的 `agent_start` 可能插到上一次的 settled 前面，违反契约规则 23。反过来先发 settled 再改，前端收到 settled 立刻发下一条 prompt 时又会被 409 拒绝（`server/session.go` 的 `Prompt`）。
- **慢订阅者直接断开**：每个 SSE 连接一个缓冲 1024 的 channel，`emit` 用非阻塞发送，满了就关掉这个 channel。浏览器会带着 `Last-Event-ID` 自动重连，从内存日志补齐。agent 永远不会因为某个卡住的标签页而变慢（测试：`TestSlowSubscriberIsDropped`）。
- **刷新页面 = 从第 1 个事件重放**：前端不向服务器要"当前状态"。会话列表之外的一切都由 `reduce(事件)` 算出来，reducer 忽略已经见过的 id，所以重连时收到重复的事件也没关系（`web/src/state/reducer.ts`，测试回放 `protocol/testdata` 的 golden 流）。

## 坑：滚动容器里的 `position: absolute` 元素撑出了整页滚动条

> 2026-11-14 · 来源：在浏览器面板里验证 Web UI 时

工具卡片里有给读屏器用的 `.sr-only` 文字（`position: absolute`，没写 top/left）。对话区 `.thread` 是滚动容器，但它自己不是定位元素，这些元素就相对外层的 `.main` 定位。它们的"原本位置"在很长的对话内容里面，于是跑到了 `.main` 的下方，把整个页面撑出了滚动条，点按钮时整页会往上跳。修法：给滚动容器加 `position: relative`（`web/src/app.css`）。排查办法：比较 `document.scrollingElement.scrollHeight` 和 `innerHeight`。

## 设置页面：key 只进不出，设置在每次运行开始时读

> 2026-11-14 · 来源：用户要求"给 Web 端添加设置页面，用来配置模型等"

代码：[config/config.go](../config/config.go)、[cmd/gopi/settings.go](../cmd/gopi/settings.go)、[server/server.go](../server/server.go) 的 `handlePutSettings`、[web/src/components/SettingsPage.tsx](../web/src/components/SettingsPage.tsx)。

- **存在哪里**：`os.UserConfigDir()/gopi/settings.json`（Windows 是 `%AppData%\gopi\settings.json`），在仓库外面，key 不会被误提交。pi 把设置和 key 分成 `~/.pi/agent/settings.json` 和 `auth.json` 两个文件；goPi 只有一个。写文件先写 `.tmp` 再改名，中途出错不会留下半个文件。
- **优先级**：命令行上明确写出的参数 > 设置文件 > 环境变量 > 默认值。为了分辨"用户写了 `-model`"和"用的是默认值"，模型相关的 flag 默认值都改成零值，零值就表示没写。保存时只把用户改过的字段写进文件，其余字段继续跟随环境变量。
- **key 只进不出**：`GET /api/settings` 返回的是 `config.Public`，只有 `hasApiKey`、首尾几位（`sk-…b679`）和来源（设置文件 / 环境变量）。key 一旦到了浏览器，页面上的任何脚本都能读到。输入框留空表示"不修改"，删除要单独发 `clearApiKey`。
- **设置怎样到达已有的会话**：设置是全局的，会话各有一个 agent。没有在保存时去改每个 agent，而是用 `settingsRunner` 包住 agent：每次 `Run` 开始前读一次当前设置，调用 `SetModel` / `SetThinkingLevel`。provider 则在每次请求时才取 key。效果是"改完从下一条消息起生效，正在运行的回复不受影响"，也不需要任何锁之外的同步：server 保证一个会话同一时刻只有一次运行。对应 pi 的 `AgentSession.setModel`（换模型改的也是 agent 的状态，下一次请求生效）。
- **换模型后的历史**：`modelFor` 用端点主机名当 `Provider`。`ai.TransformMessages` 按 Provider + 模型 ID 判断历史里的思考块是不是同一个模型产生的，换了模型就不再把旧模型带签名的思考块发出去，避免 400。
- **没有 key 也能启动 Web**：以前缺 `ANTHROPIC_API_KEY` 直接退出；现在 Web 模式照常启动，首页自动打开设置页，侧栏显示"缺 API key"。这时发消息，`Run` 立刻返回错误，server 把它放进 `agent_settled.errorMessage`，对话区显示"没能开始"，不用为这种情况新增事件类型。
- **坑：`<input type="number" step={1024}>`**：默认值 16384 不是 `min(256) + 1024 × n`，浏览器认为表单不合法，静默拦下了提交（没有网络请求，也没有看到提示气泡）。改成表单加 `noValidate`、去掉 `step`，校验统一交给服务器的 `Settings.Validate`，错误信息显示在保存按钮旁边。排查办法：`form.checkValidity()`。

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
