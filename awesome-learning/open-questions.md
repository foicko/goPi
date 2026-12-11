# 还没解决的问题

解决后，把答案移到对应的主题文件里，并在这里标注 ✅ 和指向答案的链接。

## 待解决：模型单价与费用统计从哪来

> 2026-11-13 · 来源：决定不移植 pi 的内置模型目录，只配置 Anthropic Messages / OpenAI Responses 端点时（2026-11-15 更新进展）

- [ ] **模型单价（费用统计）**：goPi 不内置模型目录，`contextWindow`、`maxTokens` 和图像输入能力 `input` 已经落地到设置页和 `/models` 自动发现（[context-management.md](context-management.md)、[go-design.md](go-design.md#补齐-pi-的外围功能时的几个决定)），但各模型的单价仍无可靠来源（DeepSeek `/models` 与 OpenAI `/models` 均不返回价格）。因此 Inspector 用量页暂不计算费用（`ai.Usage.Cost` 保持为 0）。

## 待解决：桌面端怎么做

> 2026-12-10 · 来源：用户说"后面我想做成桌面端"，整理文档时记下的待决问题。现状和候选方案见 [docs/roadmap.md 的"下一步：桌面端"](../docs/roadmap.md#下一步桌面端)。

- [ ] **壳用什么**：Wails、只用 WebView2 绑定自己写，还是 Tauri / Electron 带 gopi sidecar？倾向全 Go（和"手写、少依赖"的学习目标一致），但要先验证 SSE 能不能走框架自带的资源服务器，否则仍然监听本地回环随机端口。
  - 2026-12-10 补充（用户问"要秒启动、内存低，用什么方案"）：内存的大头是 WebView2 自己的几个进程（浏览器、渲染、GPU），只要界面是 WebView，Wails、go-webview2、Tauri 的内存下限都差不多；Tauri 还得把 gopi 作为单独的进程跑，没有优势；Electron 自带一份 Chromium，内存最高、启动最慢，排除。比 WebView 更省内存只能用原生 GUI（如 Go 的 Gio）重写界面，代价是 React 界面（Markdown、代码高亮、diff）全部重做。当前推荐：Go 直接驱动 WebView2（go-webview2 或手写薄绑定），配合常驻托盘（隐藏时让 WebView 挂起、降低内存目标级别，再次打开几乎瞬时）、按需加载的前端代码、预压缩的内嵌资源、`GOMEMLIMIT`。具体数字要做原型实测后再定。
  - 2026-12-10 补充（用户问"GPUI 怎么样，后端用什么语言"）：GPUI 是 Zed 编辑器的 Rust GPU 渲染界面框架（Windows 上走 DirectX），启动快、内存远低于 WebView，但 API 还没到 1.0、文档少，界面只能用 Rust 写；Markdown、代码高亮、diff、文件树、设置表单都要重做（可借助社区的 gpui-component），而且 Web 界面和桌面界面会变成两套。后端建议**继续用 goPi 的 Go**，不要用 Rust 重写：`protocol` 的事件契约与语言无关，Rust 界面只需实现一个和 `web/src/state/reducer.ts` 等价的 reducer，并用 `protocol/testdata/*.jsonl` 金样流测试；桌面端里 Go 以子进程方式运行，用 stdio 收发 JSONL（`-json` 模式已有雏形，还要补命令输入的通道），不需要端口和 token，生命周期跟着窗口走。
  - 2026-12-10 进展：RPC 模式已移植（`gopi -rpc`，见 [docs/rpc.md](../docs/rpc.md) 和 [agent-architecture.md](agent-architecture.md#rpc-模式把-agent-当成一个用-stdinstdout-控制的子进程)），桌面端的传输层有了；壳和界面还没定。
  - 2026-12-11 进展：第一版 GPUI 桌面端写好了（[desktop/](../desktop/)，现状见 [desktop-prototype.md 第 0 节](../docs/desktop-prototype.md#0-现状2026-12-11)）。还剩：设置页（等 RPC 的设置命令）、中文输入法实测、真实模型下的完整流程、长会话性能（M4）。
  - 2026-12-10 决定：用 GPUI（Rust）做原型，一个窗口驱动一个 `gopi -rpc` 子进程，界面结构参考 UI Hub 的 `agent-workspace` 配方，只做会话列表 / 对话流 / 内嵌审批 / 输入框，设置等仍用 Web UI。设计稿：[docs/desktop-prototype.md](../docs/desktop-prototype.md)。仍待验证：GPUI（crates.io 0.3.0）在 Windows + MSVC 下能否编译、中文输入法是否可用。
  - 2026-12-10 补充：改成多工作区（一个文件夹一个 `gopi -rpc` 进程，见 [agent-architecture.md](agent-architecture.md#多个文件夹作为工作区一个文件夹一个-agent-进程2026-12-10)）。待定：同一个工作区要不要支持多个会话同时运行（多开进程即可，后端不用改）；要不要像 Codex 那样给会话建 git worktree。
- [ ] **工作区模型**：一个进程一个 cwd（现状，最简单，换文件夹 = 重启服务），还是服务端按会话持有 cwd、侧栏按工作区分组？后者要改 `fileStore`、`ListFiles`、`LoadResources` 和系统提示词预设的作用域。
- [ ] **Inspector 要不要回来**：右栏改成"文件 / 活动"后 `Inspector.tsx` 没有挂载。桌面端可以把它做成单独的调试窗口或菜单项。
- [ ] **和 CLI 共存**：桌面端和命令行 `gopi` 共用设置与会话目录（跨进程文件锁已经有），是否需要单实例、是否要提供"在桌面端打开当前目录"的命令。

## 已解决

- [x] ✅ **00-overview 自测题**（插话与追加区别、`convertToLlm` 每次转换的原因、断线后的 AssistantMessage、`details` 字段作用）：见 [阶段 0 笔记 T0.1](../docs/notes/00-overview.md#t01-自测题) 与 [agent-architecture.md](agent-architecture.md)。
- [x] ✅ **Go 基础设计决定**（联合类型用 sealed interface + 按 `type`/`role` 分发的 `UnmarshalJSON`；流用 channel + `iter.Seq`）：见 [go-design.md](go-design.md)。
- [x] ✅ **断线重连与增量事件的完整状态恢复**：同一次启动内由内存事件日志按 `Last-Event-ID` 补发；服务重启后由 `session_loaded` 下发恢复后的消息快照。见 [sessions-and-retry.md](sessions-and-retry.md)。
- [x] ✅ **健壮性修复中与 pi 对齐及保留项的取舍**：保留文件锁与部分修复，回退 50 轮硬上限、5 分钟整段 HTTP 超时、bash 默认 120s 超时等会造成退化的改动。见 [go-design.md](go-design.md#一批健壮性修复哪些照-pi-做哪些是-gopi-多做的)。
- [x] ✅ **beUI 组件中写死的英文文案汉化**：直接替换字符串并记录在 `web/src/components/beui/LOCAL-PATCHES.md`。见 [webui-design.md](webui-design.md#打磨原生控件滚动条和中英混排)。
- [x] ✅ **`agent` 依赖隔离 `net/http`**：在 `ai` 中声明最小 `Header` 接口并手写 HTTP 日期解析，`agent/deps_test.go` 的 `TestNoHTTPDependency` 守护该约束。见 [第 1 课 1.1 节](../lessons/gopi-tour/lesson1-overview.md) 与 [go-design.md](go-design.md#ai-不依赖-nethttp接口写在使用方)。
