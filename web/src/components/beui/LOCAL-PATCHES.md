# goPi 对 beUI 源码的本地修改

这个目录是从 UI Hub 复制来的 beUI 组件（MIT，见 `LICENSE.txt`）。原则仍然是**不改组件**：换肤只在 `src/theme.css`，goPi 概念到组件 props 的映射只在 `src/components/adapters.ts`。

唯一的例外（2026-11-14）：组件里写死的英文界面文字换成了中文。这些字没有 props 可以传，界面上中英混排又很显眼。只换了字符串，没有动结构、样式和逻辑。以后从 UI Hub 重新同步组件时，用这份清单把翻译补回来。

| 文件 | 换掉的文字 |
|---|---|
| `agents/tool-approval.tsx` | 状态徽标（Approval required、Approving、Approved、Denied、Running、Completed、Failed），默认标题，View details，Allow once，Always allow，Deny |
| `agents/tool-result.tsx` | 状态（Running、Completed、Failed、Cancelled），Copied / Copy result，Run again |
| `agents/agent-activity/index.tsx` | 进行中的默认标签（Thinking… 等），完成后的默认摘要（Thought for、Ran N tools、Completed N steps 等） |
| `agents/agent-activity/activity-row.tsx` | 工具行的动作名：原来把 `action` 首字母大写显示（Run、Read），现在查 `ACTION_LABELS` 显示中文；+N more |
| `agents/file-diff.tsx` | 应用中 / 已应用的读屏标签，File changes，Copied / Copy diff |
| `agents/prompt-input.tsx` | 输入框默认读屏名，Add to prompt，Choose model，Stop generating / Send prompt |
| `agents/message-scroller.tsx` | Message，Message navigation |
| `agents/loading-states/reasoning-text.tsx` | 加载动画的读屏标签 Reasoning |
| `agents/loading-states/agent-progress.tsx` | `…, in progress` 读屏标签 |
| `agents/ai-sidebar.tsx` | Rename …，Actions for … 读屏标签 |
| `motion/animated-toast-stack.tsx` | Dismiss toast |
| `motion/tabs.tsx` | Scroll tabs left / right |
| `motion/select.tsx` | 没有值时的占位 Select |

没翻译的：`ai-sidebar.tsx` 里拖动排序的读屏播报和默认行菜单（goPi 的会话不能拖动，行菜单用 `renderMenu` 换成了自己的），以及 goPi 没用到的组件。
