export type PageId =
  | "index"
  | "ch01"
  | "ch02"
  | "ch03"
  | "ch04"
  | "ch05"
  | "ch06"
  | "lessons"
  | "lesson01";

export interface ChapterMeta {
  id: PageId;
  num: string;
  title: string;
  shortTitle: string;
  path: string;
}

export interface LessonPlanItem {
  num: number;
  title: string;
  scope: string;
  status: "ready" | "todo";
  pageId?: PageId;
  date?: string;
}

export const CHAPTERS: ChapterMeta[] = [
  { id: "index", num: "总览", title: "教程首页与学习路径", shortTitle: "总览", path: "/" },
  { id: "ch01", num: "01", title: "什么是 Agent Harness？", shortTitle: "什么是 Agent Harness？", path: "/ch01" },
  { id: "ch02", num: "02", title: "核心引擎：Agent Loop", shortTitle: "核心引擎：Agent Loop", path: "/ch02" },
  { id: "ch03", num: "03", title: "工具系统与安全边界", shortTitle: "工具系统与安全边界", path: "/ch03" },
  { id: "ch04", num: "04", title: "Context Engineering", shortTitle: "Context Engineering", path: "/ch04" },
  { id: "ch05", num: "05", title: "长任务与人机协作", shortTitle: "长任务与人机协作", path: "/ch05" },
  { id: "ch06", num: "06", title: "事件驱动与前后端解耦", shortTitle: "事件驱动与前后端解耦", path: "/ch06" },
];

export const LESSON_PAGES: ChapterMeta[] = [
  { id: "lessons", num: "目录", title: "Go 源码带读（15 课路线）", shortTitle: "源码带读总览", path: "/lessons" },
  { id: "lesson01", num: "L01", title: "全景：Harness 核心结构与调用链", shortTitle: "第 1 课：核心结构与调用链", path: "/lessons/01" },
];

export const ALL_PAGES: ChapterMeta[] = [...CHAPTERS, ...LESSON_PAGES];

export const LESSON_PLAN: LessonPlanItem[] = [
  {
    num: 1,
    title: "全景：Harness 核心结构、一条消息的调用链与分层设计动机",
    scope: "protocol.Runner · coding.AgentSession · agent.Agent · ai.Registry",
    status: "ready",
    pageId: "lesson01",
    date: "2026-11-24 重写",
  },
  {
    num: 2,
    title: "ai 的类型：密封接口、按 type / role 分派的 JSON",
    scope: "ai/content.go · ai/message.go · ai/model.go",
    status: "todo",
  },
  {
    num: 3,
    title: "EventStream、SSE 解析与严格工具参数解析",
    scope: "ai/stream.go · ai/sse/sse.go · ai/arguments.go",
    status: "todo",
  },
  {
    num: 4,
    title: "Anthropic provider：请求体、Prompt Caching 断点与流式翻译",
    scope: "ai/providers/anthropic/",
    status: "todo",
  },
  {
    num: 5,
    title: "agent 的类型、事件与 protocol 核心契约 / ApprovalGate",
    scope: "agent/types.go · agent/events.go · protocol/",
    status: "todo",
  },
  {
    num: 6,
    title: "runLoop 和 streamAssistantResponse：两层循环、三个退出条件、length 截断保护",
    scope: "agent/loop.go",
    status: "todo",
  },
  {
    num: 7,
    title: "工具执行链：prepare / execute / finalize，校验、审批钩子、中断补全与并行",
    scope: "agent/tool_execution.go",
    status: "todo",
  },
  {
    num: 8,
    title: "Agent 状态机与排队：Steer / FollowUp 队列、Continue 分支与 AgentSession 同步",
    scope: "agent/agent.go · coding/agent_session_queue.go",
    status: "todo",
  },
  {
    num: 9,
    title: "核心文件工具与安全边界：truncate、read（含图片缩放）、write、按文件互斥排队",
    scope: "tools/truncate.go · read.go · write.go · image.go · mutation_queue.go",
    status: "todo",
  },
  {
    num: 10,
    title: "edit 与只读搜索工具：精确/宽松匹配、CRLF/BOM、Myers Diff 与 grep / find / ls",
    scope: "tools/edit.go · tools/diff/ · tools/grep.go · find.go · ls.go",
    status: "todo",
  },
  {
    num: 11,
    title: "bash 和执行环境抽象：tools/env（Local / Memory）与 tools/shell",
    scope: "tools/bash.go · tools/env/ · tools/shell/",
    status: "todo",
  },
  {
    num: 12,
    title: "System Prompt 组装、Skills、提示词模板与输入展开",
    scope: "coding/system_prompt.go · skills.go · prompt_templates.go · agent_session_input.go",
    status: "todo",
  },
  {
    num: 13,
    title: "会话树与长任务韧性：只追加 JSONL v3 树、恢复上下文与 429/529 自动重试",
    scope: "session/ · coding/agent_session.go · ai/retry.go",
    status: "todo",
  },
  {
    num: 14,
    title: "上下文管理与跨协议迁移：AGENTS.md、压缩、分支与 TransformMessages",
    scope: "coding/resource_loader.go · coding/compaction/ · ai/overflow.go · ai/transform.go",
    status: "todo",
  },
  {
    num: 15,
    title: "OpenAI Responses provider：item 化历史、call_id|item_id 与中途切换协议",
    scope: "ai/providers/openai/ · ai/transform.go",
    status: "todo",
  },
];

export const PATH_TO_PAGE: Record<string, PageId> = {
  "/": "index",
  "/index.html": "index",
  "/ch01": "ch01",
  "/ch02": "ch02",
  "/ch03": "ch03",
  "/ch04": "ch04",
  "/ch05": "ch05",
  "/ch06": "ch06",
  "/lessons": "lessons",
  "/lessons/01": "lesson01",
};

export function getPagePath(id: PageId): string {
  return ALL_PAGES.find((p) => p.id === id)?.path ?? "/";
}
