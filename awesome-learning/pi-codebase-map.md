# pi-mono 代码地图

## goPi 只移植三块：ai、agent 和 coding-agent 的核心

> 2026-11-12 · 来源：用户问"mcp、durable、codemode、chord、env、schema、telemetry、evals 这些都需要实现吗"

依赖关系：agent 只依赖 `ai` 和 `schema`；coding-agent 在此基础上再依赖 `mcp`、`codemode`、`tui`。

| 包 | 它是什么 | goPi 的处理 |
|---|---|---|
| schema | 自己写的 JSON Schema 校验器 | 用 Go 的库替代（`santhosh-tekuri/jsonschema`） |
| mcp | 独立的 MCP 客户端（stdio 和 Streamable HTTP） | 后期可选，可以手写，也可以用官方的 go-sdk |
| codemode | 让模型写 JS，在 QuickJS 沙箱里调用工具 | 后期可选（Go 里可以用 goja） |
| durable | 实验性的持久化运行时，进程崩溃后能恢复 | 不做，只借鉴思路 |
| env | 通过 SSH 在远程机器上执行工具 | 不做远程部分，但**借鉴执行环境接口的思路** |
| chord | 跨进程的通用对象运行时 | 不做，和 agent 无关 |
| telemetry | 遥测接口 | 不做，用 Inspector 加 `log/slog` 代替 |
| evals | 在 Docker 里跑的行为评测 | 暂时不做；参考 `faux.ts` 写确定性的单元测试 |
| tui | 终端界面 | 不做，goPi 用 Web UI |

延伸思考：pi 早期刻意不内置 MCP，现在却依赖 `pi-mcp` 了。等你做完核心，可以回头想想为什么。

## pi 的仓库搬家了，项目越来越大

> 2026-11-12 · 来源：下载 pi 源码时

- npm 包的作用域现在是 `@earendil-works/*`，文档链接指向 `earendil-works/pi`，但 `badlogic/pi-mono` 仍然能克隆。
- 原来的 `pi-web-ui` 包没有了，和 Web 相关的代码在 `packages/chord/src/web`。对 goPi 更有参考价值的是 `coding-agent/src/modes/rpc/`，也就是给非 TUI 前端用的事件协议。
- 本地参考：`reference/pi-mono/`（完整源码，被 git 忽略），`study/`（学习用的摘录）。

## 值得精读的文件和大小

> 2026-11-12 · 来源：整理 study/ 目录时

| 文件 | 行数 | 说明 |
|---|---|---|
| `agent/src/agent-loop.ts` | 959 | 最该精读的一个文件 |
| `ai/src/types.ts` | 925 | 只看消息、内容、事件、Usage、Tool 这几部分 |
| `ai/src/api/anthropic-messages.ts` | 1967 | 大部分是 OAuth、Copilot、诊断这些边角情况，先找主流程 |
| `coding-agent/src/core/session-manager.ts` | 2036 | 先读 `session-format.md` |
| `coding-agent/src/core/agent-session.ts` | 4579 | 把所有部分组装起来的地方，goPi 暂时不需要读 |

完整的阅读顺序见 [study/README.md](../study/README.md)。

## study/ 里的中文注释怎么用

> 2026-11-13 · 来源：用户要求"为 study 中的代码添加适合学习的中文注释"

- 每个 `.ts` 文件开头有一段 `/** 【学习导读】 */`：这个文件对应 goPi 的哪一层、按什么顺序读、哪些可以跳过、在 Go 里怎么实现。**先读导读，再读代码。**
- 关键位置有 `// 【注】`：设计意图、坑，以及和 goPi 的对应关系。全仓库可以用 `grep -rn "【注】" study` 浏览。
- 代码本身没有任何改动（用 TypeScript scanner 比对过去掉注释后的 token 序列）。英文注释都是 pi 原文。
- 加注释后行号和原仓库不一致，所以笔记里引用代码时**写函数名，不写行号**。

相关：[study/README.md](../study/README.md)
