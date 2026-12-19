<div align="center">
  <img src="docs/images/hero.png" alt="goPi" width="840" />

  <h1>goPi</h1>
  <p><strong>轻快、透明、可控的原生桌面编码 Agent</strong></p>

  <p>
    <a href="https://github.com/foicko/goPi/releases"><img src="https://img.shields.io/github/v/release/foicko/goPi?label=Release&color=2563eb" alt="Release" /></a>
    <img src="https://img.shields.io/badge/Platform-Windows%20x64-111827" alt="Windows x64" />
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-16a34a" alt="MIT License" /></a>
  </p>

  <p>
    <a href="#下载与安装">下载安装</a> ·
    <a href="#核心功能">核心功能</a> ·
    <a href="#常用快捷键">常用快捷键</a> ·
    <a href="docs/goPi-promo.mp4">90 秒宣传视频</a>
  </p>
</div>

---

**goPi** 是一款面向日常开发的原生桌面编码助手（基于 [Pi](https://github.com/badlogic/pi-mono) 的核心循环设计，采用 Go 引擎 + Rust / GPUI 原生界面）。把本地项目文件夹加为工作区，就能让模型读代码、改文件、跑命令、做验证；每一步操作都透明可见，关键改动和命令执行由你把关。

## 核心功能

### 思考与操作全程透明

从定位问题到修改验证，模型的思考过程、并行读取文件与工具调用结果都实时呈现，支持按需折叠或展开，避免黑盒操作。

<img src="docs/images/workflow-chat.png" alt="思考与工具调用实时可见" width="840" />

### 先看 Diff 再落盘，三档审批可控

写文件与改代码前提供红绿行内 Diff 预览，执行终端命令前展示完整命令。内置 **执行前询问**、**自动编辑**、**全部允许** 三档模式，并支持键盘快捷键 `Y`（允许一次）/ `A`（本会话允许）/ `N`（拒绝）秒级确认。

<img src="docs/images/approval-diff.png" alt="行内 Diff 审批卡片" width="840" />

### 关键决策主动问你，长命令后台运行

遇到方案分歧时，模型会弹出选项卡片向你确认（按 `1`–`4` 快速选择或自由补充）。耗时超过 30 秒的命令会自动转入后台运行，不阻塞后续交流。

<img src="docs/images/ask-user.png" alt="主动提问决策卡片" width="840" />

### 浅色与深色双主题

内置「浅色 · 量化线场」与「深色 · macOS 毛玻璃」两套视觉风格，支持跟随系统自动切换，并提供紧凑、实时、完整三种思考显示模式。

<table>
  <tr>
    <td width="50%"><img src="docs/images/theme-light.png" alt="浅色主题：量化线场" /></td>
    <td width="50%"><img src="docs/images/theme-dark.png" alt="深色主题：macOS 毛玻璃" /></td>
  </tr>
  <tr>
    <td align="center">浅色 · 量化线场</td>
    <td align="center">深色 · macOS 毛玻璃</td>
  </tr>
</table>

### 更多贴心特性

- **多工作区并行**：每个项目文件夹独立运行，多项目同时推进互不干扰。
- **多模型自由切换**：原生支持 Anthropic 与 OpenAI 协议，可自由配置服务商，同一会话中途也能随时切换模型。
- **可分支的本地会话**：对话完整保存在本地，支持从任意历史消息「编辑并分支」、全局搜索、置顶、归档与导出 Markdown。
- **自动压缩与用量透明**：长对话自动压缩上下文，底部直观展示上下文占用与缓存命中率。
- **读懂项目约定**：自动加载项目内的 `AGENTS.md` / `CLAUDE.md`、Skills 与提示词模板；支持 `@` 模糊引用文件、粘贴截图与长文本折叠。

## 下载与安装

前往 [GitHub Releases](https://github.com/foicko/goPi/releases) 下载最新 Windows x64 版本：

| 版本 | 文件 | 适用场景 |
|---|---|---|
| **安装版（推荐）** | `goPi-Setup-*-x64.exe` | 向导式安装，数据存于 `%APPDATA%\gopi`，卸载保留历史，支持检查更新 |
| **便携版** | `goPi-Portable-*-x64.zip` | 解压即用，配置与历史全部保存在程序旁的 `data/` 目录，方便 U 盘或跨机迁移 |

### 快速上手

1. 启动 **goPi**，打开 **设置 → 模型服务商**，填写你的 API 地址与密钥。
2. 在左侧栏点击 **添加工作区** 选择本地项目目录（也可在任意目录的终端中运行 `gopi .` 直接唤起）。
3. 输入需求开始协作，按需审批文件修改或命令执行即可。

## 常用快捷键

| 快捷键 | 功能 |
|---|---|
| `@` | 模糊搜索并引用工作区内的文件 |
| `/` | 唤出内置命令（`/new`、`/model`、`/compact` 等）与工作区技能 |
| `Y` / `A` / `N` | 审批卡片快捷键：允许一次 / 本会话允许 / 拒绝 |
| `Shift+Tab` | 切换「执行前询问」与「自动编辑」审批模式 |
| `Enter` / `Ctrl+Enter` | 运行中插话 / 排到当前任务完成后追加 |
| `Esc` | 依次关闭菜单与浮层，或立即中断正在运行的任务 |
| `Ctrl+K` / `Ctrl+N` / `Ctrl+B` | 搜索会话 / 新建会话 / 展开或收起侧栏 |

## 从源码构建

<details>
<summary>面向开发者：查看本地编译、打包与进阶文档</summary>

环境要求：Go 1.27+、Rust 1.100+（Windows MSVC 工具链）。

```powershell
# 构建 Release 桌面端并安装到 Go bin 目录，同时创建桌面快捷方式
./desktop/install.ps1

# 离线演示模式（使用内置演示模型，不联网）
gopi -rpc -demo
```

更多说明：

- [桌面端使用与设计说明](docs/desktop.md)
- [Windows 打包、签名与更新说明](packaging/README.md)
- [RPC 协议文档](docs/rpc.md)

</details>

## Contributors

- [foicko](https://github.com/foicko)
- Gemini Neon
- GPT Astra

## License

基于 [MIT License](LICENSE) 开源。
