# goPi

goPi 是用 Go 重写的 [Pi 编码 agent](https://github.com/badlogic/pi-mono)（`pi-mono`），核心目的是**学习 agent 架构**。整体分层与行为对齐 pi，交互界面以**内置 Web UI + CLI 打印模式**取代 TUI。

## 核心能力

- **双协议与会话内切换**：手写 `net/http` + SSE 对接 **Anthropic Messages** 和 **OpenAI Responses**，不依赖厂商 SDK；支持多服务商、多模型配置与会话中途切换协议。
- **Agent 主循环与交互**：支持并行 / 顺序工具执行、工具调用前置审批、运行中插话（`steer`）与追加（`follow_up`）、全链路 `context.Context` 中断与自动重试。
- **内置工具**：默认启用 `read`、`write`、`edit`、`bash`（Windows 下自动适配 Git Bash / PowerShell 并支持进程树清理）；可选开启只读工具 `grep`、`find`、`ls`；支持图片缩放与模型图像输入能力判断。
- **会话与上下文管理**：只追加的 JSONL v3 会话树、分支回溯与分叉（fork / clone）、上下文阈值自动压缩与溢出恢复、全局与向上目录查找的 `AGENTS.md` / `CLAUDE.md`、技能（skills）与提示词模板。
- **会话与上下文管理补充**：回合之间也会按阈值自动压缩（pi 的 `prepareNextTurn`），压缩摘要请求尽量复用上一次请求的前缀以命中 prompt cache。
- **Web UI**：基于 React + TypeScript + Vite 8 + Tailwind 4 构建并由 `go:embed` 打进单二进制；通过 SSE 断线重连补发事件，长会话按页加载历史；右栏可浏览工作目录文件树和每次运行的执行步骤；会话可重命名、存档、克隆、导出 HTML、删除。
- **goPi 扩展**：`system-prompts/*.md` 系统提示词预设（设置页切换，下一条消息生效）、Turbo 审批模式（Web 下全部工具自动放行）。
- **RPC 模式（`gopi -rpc`）**：移植 pi 的 `--mode rpc`，宿主程序通过 stdin / stdout 上的 JSONL 命令和事件驱动 agent，不需要端口，见 [docs/rpc.md](docs/rpc.md)。
- **桌面端（第一版）**：`desktop/` 里的 Rust + GPUI 原生界面，每个工作区（文件夹）驱动一个 `gopi -rpc` 子进程；有工作区侧栏、流式对话、内嵌审批、模型 / 审批模式 / 上下文菜单。运行方法和现状见 [docs/desktop-prototype.md](docs/desktop-prototype.md#0-现状2026-12-11)。

## 快速开始

### 环境要求

- **Go**（`go.mod` 指定 `1.27.3`）
- **Node.js / npm**（用于构建 `web/` 前端；若仅跑离线 Go 核心测试，仓内占位文件已保证 `go build` 可通过）

### 构建与安装

```bash
# 1. 安装前端依赖并构建（产物输出到 web/dist，由 go:embed 嵌入二进制）
npm --prefix web install
npm --prefix web run build

# 2. 编译安装 gopi
go install ./cmd/gopi
```

### 运行方式

```bash
# 演示模式启动 Web UI（内置脚本化假模型，不需要 API key）
go run ./cmd/gopi -web -demo

# 正式启动 Web UI（监听 127.0.0.1:8787，打开终端打印的 /api/auth?token=... 链接）
go run ./cmd/gopi -web

# 命令行打印模式
go run ./cmd/gopi -p "列出这个目录里的 Go 文件"

# RPC 模式：作为子进程，从 stdin 读 JSONL 命令，往 stdout 写回应和事件（见 docs/rpc.md）
go run ./cmd/gopi -rpc -demo

# 接着当前目录最近一次会话继续，或输出 JSONL 线上事件流
go run ./cmd/gopi -c -p "继续刚才的修改"
go run ./cmd/gopi -json -yes -p "检查 go.mod" | go run ./cmd/eventcheck
```

常用参数：
- `-tools read,bash,edit,write,grep,find,ls`：开启只读搜索工具
- `-model` / `-api` / `-base-url` / `-effort` / `-max-tokens`：仅本次运行的临时模型覆盖
- `-system-prompt` / `-append-system-prompt`：覆盖或追加系统提示词
- `-settings`：指定配置文件路径（默认为 `<UserConfigDir>/gopi/settings.json`，Windows 下为 `%AppData%\gopi\settings.json`）

## 目录结构

| 目录 | 说明 |
|---|---|
| `ai/` | 统一 LLM 层：消息与内容块类型、`EventStream`、历史清洗 `TransformMessages`、重试、SSE 切分，以及 `providers/anthropic`、`providers/openai`、`providers/faux` |
| `agent/` | agent 循环（`runLoop`）、流式响应、串行/并行工具执行、事件定义与 `Agent` 状态机（不依赖 `net/http`） |
| `tools/` | 工具实现（`read` / `write` / `edit` / `bash` / `grep` / `find` / `ls`）、截断、图片处理、`tools/env`、`tools/shell`、`tools/diff` |
| `coding/` | `BuildSystemPrompt`、资源加载（`AGENTS.md` / `skills` / `prompts`）、`compaction/` 压缩与 `AgentSession` |
| `session/` | JSONL v3 会话树存储、跨进程文件锁、路径上下文还原与任务用时统计 |
| `config/` | 多服务商设置加载、校验、旧格式迁移与运行时解析 |
| `protocol/` | 线上事件契约、`Runner` 与扩展能力接口、审批门控、`Check` / `CheckStream` 校验器与 golden 事件流 |
| `server/` | 基于标准库 `net/http` 的会话运行时、SSE 扇出与重放、HTTP API、HTML 导出、本地安全校验与静态资源服务 |
| `system-prompts/` | 随仓库提供的系统提示词预设（`default` / `architect` / `code-review` / `concise-cn`） |
| `rpc/` | RPC 模式：stdin / stdout 上的 JSONL 命令、回应和事件（pi 的 `--mode rpc`），不依赖 HTTP |
| `cmd/` | `cmd/gopi`（CLI 打印模式、RPC 模式与 Web 服务入口）与 `cmd/eventcheck`（事件流契约检查工具） |
| `web/` | React + TypeScript 前端源码及 `go:embed` 嵌入声明 |
| `tutorial/` | **Agent Harness 交互式入门教程**（React + Vite，6 章原理详解 + 3 个交互模拟器） |
| `lessons/` | **goPi Go 源码带读 Lesson**（[gopi-tour.md](lessons/gopi-tour.md)，逐课精读真实 Go 源码） |
| `docs/` | 路线图、线上事件契约与早期阶段笔记 |
| `awesome-learning/` | 架构决策、Provider 踩坑、Windows Go 细节与 Web UI 设计知识沉淀 |
| `study/` | `pi-mono` 精选源码（含中文导读注释）与中文翻译文档 |

## 文档与学习资料

- [Agent Harness 交互式入门教程](tutorial/README.md)：面向初学者的 6 章 React 交互式原理教程（`npm --prefix tutorial run dev` 本地启动）
- [goPi 源码带读（Go 版 Lesson）](lessons/gopi-tour.md)：逐课精读 goPi 核心 Go 源码（聚焦 Harness 核心，规划 15 课，持续更新中）
- [项目路线图](docs/roadmap.md)：8 个开发阶段、功能齐备度、goPi 自己加的功能与桌面端计划
- [线上事件契约](docs/event-contract.md)：agent 与前端/CLI 通信的事件格式与 30 条顺序规则
- [RPC 模式](docs/rpc.md)：`gopi -rpc` 的命令、生命周期以及和 pi 的差别
- [知识沉淀索引](awesome-learning/README.md)：架构决策、Provider 踩坑、Windows Go 细节与 Web UI 设计
- [pi 源码导读指南](study/README.md)：`pi-mono` 对照阅读材料

## 测试

```bash
go build ./...
go vet ./...
go test ./...
npm --prefix web test
```
