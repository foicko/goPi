# goPi

goPi 是用 Go 重写的 [Pi 编码 agent](https://github.com/badlogic/pi-mono)（`pi-mono`），核心循环沿用 pi 的设计。界面是 `desktop/` 里的原生桌面端（Rust + GPUI），每个工作区文件夹对应一个 `gopi -rpc` 子进程。宣传视频：[docs/goPi-promo.mp4](docs/goPi-promo.mp4)。

## 能做什么

- **模型**：手写 `net/http` + SSE 对接 Anthropic Messages 和 OpenAI Responses，不用厂商 SDK；多服务商、多模型，会话中途可以换协议。
- **Agent 循环**：并行 / 顺序执行工具、运行中插话与追加、全链路中断、自动重试。
- **工具**：`read` / `write` / `edit` / `bash`（Windows 下用 Git Bash，没有就用 PowerShell）、`ask_user`，可选只读的 `grep` / `find` / `ls`。长命令会转到后台，由 `process` 工具等待或停止。
- **审批**：三档：执行前询问、自动编辑（工作区内的修改直接执行）、全部允许。
- **会话与上下文**：只追加的 JSONL 会话树，支持分支、fork / clone；自动压缩；加载 `AGENTS.md` / `CLAUDE.md`、skills、提示词模板和系统提示词预设；自动生成会话标题。

## 安装与运行

Windows 用户可以运行安装包，或解压便携包后启动 `gopi-desktop.exe`。便携版的数据独立保存在程序旁的 `data` 目录，迁移时请关闭程序并复制整个文件夹。构建、签名和升级流程见 [Windows 发布说明](packaging/README.md)。

需要 Go 1.27；桌面端另需 Rust ≥ 1.100（MSVC 工具链）。

```powershell
./desktop/install.ps1     # 构建 Release 桌面端，装进 Go 的 bin 目录，并创建「goPi」桌面快捷方式
gopi .                    # 打开桌面端并把当前目录设为工作区（窗口已开时复用）
gopi -rpc -demo           # RPC 模式 + 假模型，不联网
```

RPC 模式的命令、事件和参数见 [docs/rpc.md](docs/rpc.md)。

## 目录

| 目录 | 内容 |
|---|---|
| `ai/` | 消息与事件类型、`TransformMessages`、重试、SSE；`providers/` 下是 anthropic、openai 和 faux 假模型 |
| `agent/` | 主循环、工具执行、事件、`Agent` |
| `tools/` | 工具实现、截断、图片处理；`env`、`shell`、`diff` |
| `coding/` | system prompt、资源加载、`compaction/`、`AgentSession` |
| `session/` | JSONL v3 会话树 |
| `config/` | `settings.json` |
| `protocol/` | 事件契约、`Runner`、审批门、`Check` 和 golden 事件流 |
| `rpc/` | RPC 命令、运行控制、会话切换、历史分页、设置命令 |
| `cmd/gopi/` | 桌面启动器和 RPC 入口 |
| `desktop/` | GPUI 桌面端 |
| `system-prompts/` | 系统提示词预设 |
| `internal/filelock/` | 跨进程文件锁 |

## 文档

- [现状与取舍](docs/roadmap.md)：goPi 加了什么、故意不做什么
- [桌面端](docs/desktop.md)：使用方法、结构和已知限制
- [RPC 模式](docs/rpc.md)：命令、生命周期、历史分页
- [事件契约](docs/event-contract.md)：事件格式和顺序规则

## 测试

```bash
go build ./... && go vet ./... && go test ./...
cargo +stable-x86_64-pc-windows-msvc test --release --manifest-path desktop/Cargo.toml
```

Web UI、交互教程和学习资料已在 2026-12-11 移出主线，保存在标签 `archive/web-and-tutorials`。

## Contributors

- [foicko](https://github.com/foicko)
- Gemini Neon
- GPT Astra
