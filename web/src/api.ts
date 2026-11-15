// 和 Go 服务通信：命令走 fetch（POST），事件走 EventSource（SSE）。
// 认证靠 cookie：打开 gopi 打印的 /api/auth?token=… 网址时服务器设置的，之后同源请求自动带上。

import type { Decision, Envelope } from "./state/events";

export type SessionInfo = { id: string; title: string; createdAt: number; updatedAt: number; running: boolean; lastEventId: number };
export type ServerInfo = { model?: string; cwd?: string; thinkingLevel?: string; demo?: boolean; hasApiKey?: boolean; contextFiles?: string[] };

export type ThinkingLevel = "off" | "low" | "medium" | "high" | "xhigh";

/** GET /api/settings 的响应：服务器永远不回传 key 本身，只有 hasApiKey 和首尾几位（apiKeyHint）。 */
export type Settings = {
  overrides?: string[];
  model: string;
  api: string;
  baseUrl: string;
  thinkingLevel: ThinkingLevel;
  reasoning: boolean;
  maxTokens: number;
  contextWindow: number;
  hasApiKey: boolean;
  apiKeyHint?: string;
  apiKeySource?: "env" | "file" | "flag";
  path: string;
};

/** PUT /api/settings 的请求体：没写的字段不改；apiKey 为空字符串也不改，clearApiKey 才删除。 */
export type SettingsUpdate = {
  model?: string;
  api?: string;
  baseUrl?: string;
  apiKey?: string;
  clearApiKey?: boolean;
  thinkingLevel?: ThinkingLevel;
  reasoning?: boolean;
  maxTokens?: number;
  contextWindow?: number;
};

export class UnauthorizedError extends Error {}
export class NotFoundError extends Error {}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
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
  saveSettings: (u: SettingsUpdate) => call<Settings>("PUT", "/api/settings", u),
  sessions: () => call<SessionInfo[]>("GET", "/api/sessions"),
  session: (id: string) => call<SessionInfo>("GET", `/api/sessions/${id}`),
  createSession: () => call<SessionInfo>("POST", "/api/sessions"),
  prompt: (id: string, text: string) => call<SessionInfo>("POST", `/api/sessions/${id}/prompt`, { text }),
  abort: (id: string) => call<void>("POST", `/api/sessions/${id}/abort`),
  approve: (id: string, toolCallId: string, decision: Decision) =>
    call<void>("POST", `/api/sessions/${id}/approve`, { toolCallId, decision }),
  compact: (id: string, instructions = "") => call<SessionInfo>("POST", `/api/sessions/${id}/compact`, { instructions }),
  /** 运行中插话（这一轮的工具做完后送给模型）；没在运行时等于 prompt（queued 为 false）。 */
  steer: (id: string, text: string) => call<{ queued: boolean; session: SessionInfo }>("POST", `/api/sessions/${id}/steer`, { text }),
  /** 运行中追加（agent 全部做完后再处理）；没在运行时等于 prompt。 */
  followUp: (id: string, text: string) => call<{ queued: boolean; session: SessionInfo }>("POST", `/api/sessions/${id}/follow_up`, { text }),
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
  const es = new EventSource(`/api/sessions/${id}/events`);
  es.onopen = () => onStatus(true);
  es.onerror = () => {
    onStatus(false);
    if (es.readyState === EventSource.CLOSED) onClosed?.();
  };
  es.onmessage = (e) => onEnvelope(JSON.parse(e.data) as Envelope);
  return () => es.close();
}
