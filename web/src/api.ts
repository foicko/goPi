// 和 Go 服务通信：命令走 fetch（POST），事件走 EventSource（SSE）。
// 认证靠 cookie：打开 gopi 打印的 /api/auth?token=… 网址时服务器设置的，之后同源请求自动带上。

import type { Decision, Envelope } from "./state/events";

export type SessionInfo = { id: string; title: string; createdAt: number; running: boolean; lastEventId: number };
export type ServerInfo = { model?: string; cwd?: string; thinkingLevel?: string; demo?: boolean };

export class UnauthorizedError extends Error {}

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
    throw new Error(msg);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

export const api = {
  info: () => call<ServerInfo>("GET", "/api/info"),
  sessions: () => call<SessionInfo[]>("GET", "/api/sessions"),
  createSession: () => call<SessionInfo>("POST", "/api/sessions"),
  prompt: (id: string, text: string) => call<SessionInfo>("POST", `/api/sessions/${id}/prompt`, { text }),
  abort: (id: string) => call<void>("POST", `/api/sessions/${id}/abort`),
  approve: (id: string, toolCallId: string, decision: Decision) =>
    call<void>("POST", `/api/sessions/${id}/approve`, { toolCallId, decision }),
};

/**
 * 订阅一个会话的事件。EventSource 断线后会自动重连，并在 Last-Event-ID 里带上最后收到的 id，
 * 服务器从那之后补发；reducer 会忽略重复的 id，所以这里不用操心去重。
 */
export function subscribe(
  id: string,
  onEnvelope: (env: Envelope) => void,
  onStatus: (connected: boolean) => void,
): () => void {
  const es = new EventSource(`/api/sessions/${id}/events`);
  es.onopen = () => onStatus(true);
  es.onerror = () => onStatus(false);
  es.onmessage = (e) => onEnvelope(JSON.parse(e.data) as Envelope);
  return () => es.close();
}
