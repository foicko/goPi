# goPi 工作台原型（第二版）

在现有 Web UI（`web/src`）的基础上，用 UI Hub（`C:\Users\48174\Desktop\ui-hub-mcp`）的**真组件**重新搭的一个原型。
第一版原型（`web/prototype/`）只借鉴了 UI Hub 的设计，用原生 JS 重写；这一版直接用 `ui_hub_scaffold` 把 React 组件的源码拷进来。

设计说明、取舍和 UI Hub 的调用过程见 `docs/webui-prototype.md` 的"第二版"一节。

## 运行

先启动演示后端，再启动原型（两个 launch 配置：`gopi-web-hub`、`prototype-hub`）：

```bash
go run ./cmd/gopi -web -demo -addr 127.0.0.1:8790 -dev-origin http://127.0.0.1:5174
```

```bash
npm --prefix web/prototype-hub install
npm --prefix web/prototype-hub run dev
```

然后打开 gopi 打印的"开发模式（Vite）"网址：`http://127.0.0.1:5174/api/auth?token=…`。
后端地址可以用环境变量 `GOPI_URL` 改（默认 `http://127.0.0.1:8790`）。Vite 只监听 `127.0.0.1`：监听 `localhost` 时它只绑 IPv6 的 `[::1]`，浏览器面板连不上。

## 结构

```text
src/App.tsx              三栏骨架（配方 agent-workspace）+ 输入区
src/gopi/useGopi.ts      数据层：直接复用 web/src 的 api.ts、state/reducer.ts、state/events.ts
src/gopi/adapters.ts     goPi 概念 → 组件 props 的全部映射（工具状态、diff 解析、运行分段）
src/gopi/Thread.tsx      对话：思考、回答、工具调用、审批、提示
src/gopi/SidePanel.tsx   右栏：活动 / 改动 / 事件
src/layout.css           三栏布局，只用 beui 的 token
src/theme.css            唯一的换肤入口（主色沿用正式前端的蓝色）
src/components/beui/     UI Hub 拷进来的组件源码，没有改动
```

## 用到的组件

| 位置 | 组件 |
|---|---|
| 左栏：会话、本会话读过 / 改过的文件 | `beui:ai-sidebar` |
| 对话视口（跟随底部，往上翻就停止跟随） | `beui:message-scroller` |
| 正在思考 | `beui:reasoning-text` |
| 需要审批的工具调用 | `beui:tool-approval` |
| read / bash 的结果 | `beui:tool-result` |
| write / edit 的改动 | `beui:file-diff` |
| 输入区（发送 / 停止共用一个按钮，运行中切换插话 / 追加） | `beui:prompt-input` |
| 标题栏的运行状态和计时 | `beui:agent-progress` |
| 右栏"活动"：每次运行一段的执行轨迹 | `beui:agent-activity` |
| 右栏三页切换 | `beui:tabs` |
| 短暂确认（已允许、已回退……） | `beui:animated-toast-stack` |

## 已知限制

这个原型已经被正式前端 `web/` 采用（2026-11-14），之后只作参照，不再更新。下面的限制在 `web/` 里都已解决。

- 组件内部写死的英文没有翻译（Allow once / Always allow / Deny、Approval required、Completed、Run / Read）。`web/` 里直接把字符串换成了中文，清单见 `web/src/components/beui/LOCAL-PATCHES.md`。
- 没有设置页和 Inspector 的"请求 / 原始响应 / 用量"页（右栏"事件"页只有事件流）。
- 依赖和正式前端分开，各有各的 `node_modules`（两边现在都是 React 19 + Tailwind 4）。

## 许可

组件来自 beUI（MIT），许可原文在 `licenses/`。目录版本 `ea6cc369333393f7ac815b1cb9f8b815d743f253259f1b8b83ae5140e505832f`。
