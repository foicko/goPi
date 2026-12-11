// 和 Go 服务通信：命令走 fetch（POST），事件走 EventSource（SSE）。
// 认证靠 cookie：打开 gopi 打印的 /api/auth?token=… 网址时服务器设置的，之后同源请求自动带上。

import type { Decision, Envelope, HistoryPage } from "./state/events";

/** 一个会话用的模型（服务器的 protocol.ModelChoice）。label 是显示用的 "DeepSeek · deepseek-flash"。 */
export type ModelChoice = { provider: string; model: string; thinkingLevel?: ThinkingLevel; label?: string };

export type ApprovalMode = "default" | "turbo";

export type SessionInfo = { id: string; title: string; archived?: boolean; createdAt: number; updatedAt: number; running: boolean; lastEventId: number; model?: ModelChoice };
/** model / thinkingLevel 是新会话的默认模型；hasApiKey 表示默认模型能用（有模型，它的服务商有 key）。 */
export type ServerInfo = { model?: string; cwd?: string; thinkingLevel?: string; demo?: boolean; hasApiKey?: boolean; contextFiles?: string[]; systemPrompt?: string; approvalMode?: ApprovalMode };

export type ThinkingLevel = "off" | "low" | "medium" | "high" | "xhigh";

/** 服务商下面的一个模型（config.Model）。GET 时上下文窗口和最大输出已经填好默认值。 */
/** input 是模型接受的输入（pi 的 input）：没写时和 pi 一样只有 "text"，能看图的模型要加 "image"。 */
export type ModelConfig = { id: string; name?: string; reasoning?: boolean; input?: ("text" | "image")[]; contextWindow?: number; maxTokens?: number };

/** 一个模型服务商（config.PublicProvider）：服务器永远不回传 key 本身，只有 hasApiKey、首尾几位和环境变量名。 */
export type ProviderInfo = {
  id: string;
  name: string;
  api: string;
  baseUrl: string;
  models: ModelConfig[];
  hasApiKey: boolean;
  apiKeyHint?: string;
  apiKeyEnv?: string;
  keyError?: string;
  transient?: boolean;
};

/** GET /api/settings 的响应。 */
export type Settings = {
  path: string;
  overrides?: string[];
  defaultProvider: string;
  defaultModel: string;
  defaultThinkingLevel: ThinkingLevel;
  providers: ProviderInfo[];
  /** 自动压缩、自动重试的开关（pi settings.json 的 compaction.enabled / retry.enabled）。 */
  autoCompaction: boolean;
  autoRetry: boolean;
  /** 选中的 system-prompts/<id>.md 系统提示词预设 ID；空表示自动（优先 default.md）。 */
  systemPrompt: string;
  /** 工具审批模式："default"（白名单外需手动批准）或 "turbo"（全部自动放行）。 */
  approvalMode: ApprovalMode;
};

/** PUT /api/settings 的请求体：没写的字段不改。 */
export type DefaultsUpdate = {
  defaultProvider?: string;
  defaultModel?: string;
  defaultThinkingLevel?: ThinkingLevel;
  autoCompaction?: boolean;
  autoRetry?: boolean;
  systemPrompt?: string;
  approvalMode?: ApprovalMode;
};

/** GET /api/system-prompts 返回的单个系统提示词 MD 文件。 */
export type SystemPromptPreset = {
  id: string;
  name: string;
  description: string;
  mode: "preamble" | "replace" | "append";
  content: string;
  filePath: string;
  source: "project" | "global";
};

/** GET /api/system-prompts 的响应。 */
export type SystemPromptsResponse = {
  active: string;
  overridden?: boolean;
  dirs: string[];
  presets: SystemPromptPreset[];
};

/** 消息里附带的一张图片（ai.ImageContent）：base64，不带 data: 前缀。服务器负责缩放。 */
export type ImageAttachment = { type: "image"; data: string; mimeType: string };

/** 一个斜杠命令（protocol.Command）：提示词模板 /名字，或者技能 /skill:名字。 */
export type Command = { name: string; description: string; source: "prompt" | "skill"; argumentHint?: string; path: string };

/** 会话统计（protocol.SessionStats，pi 的 get_session_stats）。 */
export type SessionStats = {
  sessionFile?: string;
  sessionId: string;
  userMessages: number;
  assistantMessages: number;
  toolCalls: number;
  toolResults: number;
  totalMessages: number;
  tokens: { input: number; output: number; cacheRead: number; cacheWrite: number; totalTokens: number };
  contextTokens: number;
  contextWindow: number;
  /** 上下文超过 contextWindow - reserveTokens 时自动压缩（goPi 增加的字段）。 */
  reserveTokens: number;
  autoCompaction: boolean;
  autoRetry: boolean;
};

/** GET /api/files 返回的工作目录条目。 */
export type WorkspaceFileEntry = {
  name: string;
  path: string;
  isDir: boolean;
  size?: number;
};

/** GET /api/files 的响应。 */
export type WorkspaceFilesResponse = {
  path: string;
  entries: WorkspaceFileEntry[];
};

/** PUT /api/settings/providers/{id} 的请求体：apiKey 为空表示不改（新建时表示没有 key），clearApiKey 才删除。 */
export type ProviderUpdate = { name: string; api: string; baseUrl: string; apiKey?: string; clearApiKey?: boolean; models: ModelConfig[] };

export class UnauthorizedError extends Error {}
export class NotFoundError extends Error {}

async function call<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
    signal,
  });
  if (res.status === 401) throw new UnauthorizedError("unauthorized");
  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`;
    try {
      msg = (await res.json()).error ?? msg;
    } catch {
      /* 不是 JSON */
    }
    throw res.status === 404 ? new NotFoundError(msg) : new Error(msg);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

export const api = {
  info: () => call<ServerInfo>("GET", "/api/info"),
  settings: () => call<Settings>("GET", "/api/settings"),
  systemPrompts: () => call<SystemPromptsResponse>("GET", "/api/system-prompts"),
  files: (path = "") => call<WorkspaceFilesResponse>("GET", path ? `/api/files?path=${encodeURIComponent(path)}` : "/api/files"),
  saveDefaults: (u: DefaultsUpdate) => call<Settings>("PUT", "/api/settings", u),
  putProvider: (id: string, u: ProviderUpdate) => call<Settings>("PUT", `/api/settings/providers/${encodeURIComponent(id)}`, u),
  deleteProvider: (id: string) => call<Settings>("DELETE", `/api/settings/providers/${encodeURIComponent(id)}`),
  /** 服务器去服务商的接口上查模型列表；apiKey 没填时用 providerId 已经保存的 key。 */
  discoverModels: (req: { providerId?: string; api: string; baseUrl: string; apiKey?: string }) =>
    call<{ models: ModelConfig[] }>("POST", "/api/settings/discover-models", req),
  /** 这个会话改用别的模型或思考强度；persist 时同时存成新会话的默认值。 */
  selectModel: (id: string, choice: Partial<ModelChoice> & { persist?: boolean }) => call<SessionInfo>("POST", `/api/sessions/${id}/model`, choice),
  sessions: () => call<SessionInfo[]>("GET", "/api/sessions"),
  session: (id: string) => call<SessionInfo>("GET", `/api/sessions/${id}`),
  history: (id: string, before: string, signal: AbortSignal) =>
    call<HistoryPage>("GET", `/api/sessions/${id}/history?before=${encodeURIComponent(before)}`, undefined, signal),
  createSession: () => call<SessionInfo>("POST", "/api/sessions"),
  prompt: (id: string, text: string, images?: ImageAttachment[]) => call<SessionInfo>("POST", `/api/sessions/${id}/prompt`, { text, images }),
  abort: (id: string) => call<void>("POST", `/api/sessions/${id}/abort`),
  approve: (id: string, toolCallId: string, decision: Decision) =>
    call<void>("POST", `/api/sessions/${id}/approve`, { toolCallId, decision }),
  compact: (id: string, instructions = "") => call<SessionInfo>("POST", `/api/sessions/${id}/compact`, { instructions }),
  /** 运行中插话（这一轮的工具做完后送给模型）；没在运行时等于 prompt（queued 为 false）。 */
  steer: (id: string, text: string, images?: ImageAttachment[]) => call<{ queued: boolean; session: SessionInfo }>("POST", `/api/sessions/${id}/steer`, { text, images }),
  /** 运行中追加（agent 全部做完后再处理）；没在运行时等于 prompt。 */
  followUp: (id: string, text: string, images?: ImageAttachment[]) => call<{ queued: boolean; session: SessionInfo }>("POST", `/api/sessions/${id}/follow_up`, { text, images }),
  /** 清空插话和追加的队列；返回清掉的文字（放回输入框）。 */
  clearQueue: (id: string) => call<{ steering: string[]; followUp: string[] }>("POST", `/api/sessions/${id}/clear_queue`),
  /** 取消正在等待的自动重试：这次运行以那条错误结束。 */
  abortRetry: (id: string) => call<{ cancelled: boolean }>("POST", `/api/sessions/${id}/abort_retry`),
  /** 给会话起名字（空字符串清除）。 */
  rename: (id: string, name: string) => call<SessionInfo>("POST", `/api/sessions/${id}/name`, { name }),
  /** 存档或取消存档会话。 */
  archiveSession: (id: string, archived: boolean) => call<SessionInfo>("POST", `/api/sessions/${id}/archive`, { archived }),
  /** 删除会话（运行中返回 409）。 */
  deleteSession: (id: string) => call<void>("DELETE", `/api/sessions/${id}`),
  /** 从某条用户消息分出新会话（clone 时复制整个会话）；text 是那条消息的文字。 */
  fork: (id: string, req: { timestamp?: number; clone?: boolean }) => call<{ session: SessionInfo; text: string }>("POST", `/api/sessions/${id}/fork`, req),
  stats: (id: string) => call<SessionStats>("GET", `/api/sessions/${id}/stats`),
  commands: (id: string) => call<Command[]>("GET", `/api/sessions/${id}/commands`),
  /** 导出的 HTML 的地址（浏览器直接下载，cookie 会带上）。 */
  exportURL: (id: string) => `/api/sessions/${id}/export`,
  /** 从某条用户消息重新开始；返回那条消息的文字（放回输入框）。 */
  branch: (id: string, timestamp: number) => call<{ text: string }>("POST", `/api/sessions/${id}/branch`, { timestamp }),
  reloadContext: (id: string) => call<{ contextFiles: string[] }>("POST", `/api/sessions/${id}/reload_context`),
};

/**
 * 订阅一个会话的事件。EventSource 断线后会自动重连，并在 Last-Event-ID 里带上最后收到的 id，
 * 服务器从那之后补发；reducer 会忽略重复的 id，所以这里不用操心去重。
 *
 * 服务器返回错误状态（例如会话不存在的 404）时，EventSource 不会再重连（readyState 变成 CLOSED），
 * 这时调用 onClosed，让页面自己决定怎么办。
 */
export function subscribe(
  id: string,
  onEnvelope: (env: Envelope) => void,
  onStatus: (connected: boolean) => void,
  onClosed?: () => void,
): () => void {
  const es = new EventSource(`/api/sessions/${id}/events?view=window`);
  es.onopen = () => onStatus(true);
  es.onerror = () => {
    onStatus(false);
    if (es.readyState === EventSource.CLOSED) onClosed?.();
  };
  es.onmessage = (e) => onEnvelope(JSON.parse(e.data) as Envelope);
  return () => es.close();
}
