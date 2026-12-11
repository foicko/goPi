# goPi Agent Harness 交互式入门教程（PWA）

这是基于 goPi 构建的交互式学习网站（React 19 + TypeScript + Vite 8 + PWA），包含两条相互独立的学习路线：

1. **原理入门教程（6 章，`/`、`/ch01` ～ `/ch06`）**
   - 第 1 章：什么是 Agent Harness？（三大先天限制 + `gopi -web -demo` / Inspector 动手实验）
   - 第 2 章：核心引擎：Agent Loop（两层循环、3 个退出条件、工具执行链 + **Agent Loop 单步模拟器**）
   - 第 3 章：工具系统与安全边界（双通道 `Content`/`Details`、截断策略、按文件排队、`env.Env`、`ApprovalGate` 与进程树清理）
   - 第 4 章：Context Engineering（System Prompt 分段组装、`TransformMessages` 两遍清洗与自动压缩切点 + **压缩阈值模拟器**）
   - 第 5 章：长任务与人机协作（只追加 JSONL v3 会话树、429/529 自动重试、Steer / Follow-up 双队列 + **会话树模拟器**）
   - 第 6 章：事件驱动与前后端解耦（零 `net/http` 红线、`protocol.Runner`、SSE `<epoch>-<n>` 断线补发与 `UI = reduce(events)`）
2. **Go 源码带读（Lessons，`/lessons`、`/lessons/01` …）**
   - 同步自 [lessons/gopi-tour.md](../lessons/gopi-tour.md)，聚焦 Agent Harness 核心（15 课路线，目前第 1 课已上线）。

## PWA 离线安装能力

- 生产构建由 `vite.config.ts` 中的 `gopi-pwa-sw` 插件自动生成 `dist/sw.js`，精准预缓存全部静态资源、`manifest.webmanifest` 与 `icons/`。
- 导航请求采用 **Network-First + `/index.html` 离线兜底**，保证刷新 `/ch01`、`/lessons/01` 等子路由在离线状态下仍可打开。
- 支持桌面端/移动端浏览器通过 `beforeinstallprompt`（顶栏“＋ 安装离线应用”按钮）或“添加到主屏幕”安装为独立窗口应用。

## 本地开发与构建

```bash
npm --prefix tutorial install
npm --prefix tutorial run dev     # 本地预览
npm --prefix tutorial run build   # 类型检查并构建 PWA 产物到 tutorial/dist/
```
