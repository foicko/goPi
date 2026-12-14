# goPi

goPi 是用 Go 重写的 [Pi 编码 agent](https://github.com/badlogic/pi-mono)（`pi-mono`）。核心循环沿用 pi 的设计。交互界面是 `desktop/` 里的原生桌面端（Rust + GPUI），它通过 `gopi -rpc` 驱动 agent。

> Web UI、交互教程和学习资料已归档在标签 `archive/web-and-tutorials`。

## 核心能力

- **双协议**：手写 `net/http` + SSE 对接 Anthropic Messages 和 OpenAI Responses，不用厂商 SDK；多服务商、多模型，会话中途可切换协议。
- **Agent 循环**：并行 / 顺序工具执行、工具审批、运行中插话（steer）与追加（follow-up）、`context.Context` 全链路中断、自动重试。
- **工具**：默认 `read` / `write` / `edit` / `bash`（Windows 下 Git Bash 或 PowerShell，进程树清理），可选只读 `grep` / `find` / `ls`，图片缩放。
- **会话与上下文**：只追加的 JSONL v3 会话树、分支与 fork / clone、阈值自动压缩与溢出恢复、`AGENTS.md` / `CLAUDE.md`、skills、提示词模板、系统提示词预设。
- **RPC 模式**（`gopi -rpc`）：pi 的 `--mode rpc`，stdin / stdout 上的 JSONL 命令和事件，见 [docs/rpc.md](docs/rpc.md)。
- **桌面端**：每个工作区（文件夹）一个 `gopi -rpc` 子进程，见[输入、草稿与快捷键](docs/desktop-polish.md)和[桌面端设计](docs/desktop-prototype.md)。

## 快速开始

需要 Go 1.27；桌面端另需 Rust ≥ 1.100（MSVC 工具链）。

在 Windows 上用 PowerShell 运行 `./desktop/install.ps1`，将桌面端装入 Go 的 bin 目录并创建「goPi」桌面快捷方式。该目录加入 PATH 后，输入 `gopi` 打开桌面端。

在项目目录运行 `gopi .`，可将当前目录添加为工作区或切换到已有的同一目录。桌面端已经打开时会复用当前窗口。

```bash
gopi .                                     # 打开桌面端并切换到当前工作区
gopi -rpc -c                               # 用 RPC 继续当前目录最近的会话
gopi -rpc -demo                             # RPC 模式，假模型，不联网

cargo +stable-x86_64-pc-windows-msvc run --manifest-path desktop/Cargo.toml   # 桌面端
```

RPC 模式常用参数：`-tools read,bash,edit,write,grep,find,ls`；`-model` / `-api` / `-base-url` / `-effort` / `-max-tokens`（只对这次运行）；`-system-prompt` / `-append-system-prompt`；`-settings`（默认 `<UserConfigDir>/gopi/settings.json`）；`-yes`、`-no-session`、`-demo`。

## 一次对话如何运行

桌面端把输入交给工作区的 Go 子进程。`rpc` 接收命令、管理运行和审批，`cmd/gopi` 组装会话并读取配置。`coding.AgentSession` 负责持久化、重试和压缩，`agent` 负责反复请求模型、执行工具和发出事件。

使用 `-api openai-responses` 时，优先沿用相同接口地址的已保存配置。没有匹配配置时，用 `-model` 明确指定模型，并通过 `OPENAI_API_KEY` 提供凭据。

每轮请求开始时，模型、凭据、自动重试、自动压缩和提示词预设取自同一份设置。工具审批在每次调用时单独检查。技能、模板和项目说明在创建会话或执行 `reload_context` 时加载。

会话文件保存原始条目。Go 分别生成模型上下文和桌面历史页。桌面端按事件更新界面，摘要由 Go 根据条目类型标明。分页格式见[桌面端历史分页](docs/rpc.md#桌面端历史分页)。

## 目录

| 目录 | 说明 |
|---|---|
| `ai/` | 消息与内容块、`EventStream`、`TransformMessages`、重试、SSE 切分，`providers/anthropic`、`openai`、`faux` |
| `agent/` | 主循环、工具执行、事件、`Agent`（不依赖 `net/http`） |
| `tools/` | 工具实现、截断、图片处理、`env`、`shell`、`diff` |
| `coding/` | system prompt、资源加载、`compaction/`、`AgentSession` 和 RPC 所需的 `Runtime` |
| `session/` | JSONL v3 会话树 |
| `config/` | 多服务商设置 |
| `protocol/` | 事件契约、`Runner` 接口、审批门、`Check` 与 golden 事件流 |
| `rpc/` | 命令分发与运行控制、会话切换和分支、历史分页、设置命令 |
| `cmd/gopi` | 桌面启动器和 RPC 入口 |
| `desktop/` | GPUI 桌面端 |
| `system-prompts/` | 系统提示词预设 |
| `docs/` | [现状](docs/roadmap.md)、[事件契约](docs/event-contract.md)、[RPC](docs/rpc.md)、[桌面端设计](docs/desktop-prototype.md) |

## 测试

```bash
go build ./... && go vet ./... && go test ./...
cargo +stable-x86_64-pc-windows-msvc test --manifest-path desktop/Cargo.toml
```
