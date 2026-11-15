// 数据层：和正式前端（web/src/App.tsx）完全一样的"界面 = reduce(事件)"。
//
// 这里不重新实现任何协议：api.ts（fetch + EventSource）、reducer.ts（纯函数）、events.ts（类型）
// 都直接从 web/src 引入。原型只换"怎么画"，不换"状态从哪来"——所以它能连真实的 gopi 后端，
// 也能用 protocol/testdata 的 golden 事件流测试同一个 reducer。
//
// 和正式前端相比省掉的：设置页、未授权页的细节、Inspector 的诊断事件裁剪（原型只留最近 2000 个事件）。

import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { api, subscribe, NotFoundError, UnauthorizedError, type ServerInfo, type SessionInfo } from "../../../src/api";
import { initialView, reduce, type SessionView } from "../../../src/state/reducer";
import type { Decision, Envelope } from "../../../src/state/events";

type Action = { type: "reset" } | { type: "events"; events: Envelope[] };

function viewReducer(s: SessionView, a: Action): SessionView {
  return a.type === "reset" ? initialView : a.events.reduce(reduce, s);
}

const LOG_LIMIT = 2000;

export type Gopi = ReturnType<typeof useGopi>;

export function useGopi() {
  const [info, setInfo] = useState<ServerInfo>({});
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [current, setCurrent] = useState<string>();
  const [view, dispatch] = useReducer(viewReducer, initialView);
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState<string>();
  const [unauthorized, setUnauthorized] = useState(false);
  const [subscription, reconnect] = useReducer((n: number) => n + 1, 0);

  // 事件日志（右栏"事件"页用）：存在 ref 里原地追加，每帧最多通知一次重绘。
  const log = useRef<Envelope[]>([]);
  const [logVersion, setLogVersion] = useState(0);
  const logFrame = useRef(0);
  const record = useCallback((env: Envelope) => {
    const l = log.current;
    if (env.event.type === "session_loaded" && env.id < (l.at(-1)?.id ?? 0)) l.length = 0;
    if (l.length > 0 && env.id <= l[l.length - 1].id) return;
    l.push(env);
    if (l.length > LOG_LIMIT) l.splice(0, l.length - LOG_LIMIT);
    if (!logFrame.current) {
      logFrame.current = requestAnimationFrame(() => {
        logFrame.current = 0;
        setLogVersion((v) => v + 1);
      });
    }
  }, []);

  const fail = useCallback((e: unknown) => {
    if (e instanceof UnauthorizedError) setUnauthorized(true);
    else setError(e instanceof Error ? e.message : String(e));
  }, []);

  const updateSession = useCallback((session: SessionInfo) => {
    setSessions((list) =>
      list
        .map((entry) => (entry.id === session.id && entry.lastEventId <= session.lastEventId ? session : entry))
        .sort((a, b) => b.updatedAt - a.updatedAt || b.createdAt - a.createdAt),
    );
  }, []);

  // 启动：服务器信息 + 会话列表，一个都没有就新建。
  useEffect(() => {
    (async () => {
      try {
        setInfo(await api.info());
        let list = await api.sessions();
        if (list.length === 0) list = [await api.createSession()];
        setSessions(list);
        setCurrent(list[0].id);
      } catch (e) {
        fail(e);
      }
    })();
  }, [fail]);

  // 切换会话：清空 view，从第 1 个事件重新订阅；服务器补发全部历史，reduce 一遍就还原了。
  useEffect(() => {
    if (!current) return;
    dispatch({ type: "reset" });
    log.current = [];
    setLogVersion((v) => v + 1);
    let refresh: number | undefined;
    let retry: number | undefined;
    let active = true;
    let frame = 0;
    let pending: Envelope[] = [];
    const close = subscribe(
      current,
      (env) => {
        pending.push(env);
        if (!frame) {
          frame = requestAnimationFrame(() => {
            frame = 0;
            dispatch({ type: "events", events: pending });
            pending = [];
          });
        }
        record(env);
        if (env.event.type === "agent_settled" || env.event.type === "session_loaded") {
          window.clearTimeout(refresh);
          refresh = window.setTimeout(() => api.session(current).then(updateSession).catch(fail), 150);
        }
      },
      setConnected,
      async () => {
        // 被服务器拒绝（服务重启后没存盘的会话就没了）：换到最近的会话，或者稍后重连。
        try {
          try {
            const session = await api.session(current);
            if (active) {
              updateSession(session);
              retry = window.setTimeout(reconnect, 1000);
            }
            return;
          } catch (e) {
            if (!(e instanceof NotFoundError)) throw e;
          }
          let list = await api.sessions();
          if (!active) return;
          if (list.length === 0) list = [await api.createSession()];
          if (!active) return;
          setSessions(list);
          if (list.some((s) => s.id === current)) retry = window.setTimeout(reconnect, 1000);
          else setCurrent(list[0].id);
        } catch (e) {
          if (!active) return;
          fail(e);
          if (e instanceof TypeError) retry = window.setTimeout(reconnect, 1000);
        }
      },
    );
    return () => {
      active = false;
      window.clearTimeout(refresh);
      window.clearTimeout(retry);
      cancelAnimationFrame(frame);
      close();
    };
  }, [current, subscription, updateSession, fail, record]);

  const newSession = useCallback(async () => {
    try {
      const s = await api.createSession();
      setSessions((list) => [s, ...list]);
      setCurrent(s.id);
    } catch (e) {
      fail(e);
    }
  }, [fail]);

  /** 没在运行：普通 prompt；运行中：steer（插话）或 followUp（追加）。 */
  const send = useCallback(
    async (text: string, mode?: "steer" | "followUp") => {
      if (!current) throw new Error("会话尚未就绪");
      setError(undefined);
      try {
        if (mode === "steer") updateSession((await api.steer(current, text)).session);
        else if (mode === "followUp") updateSession((await api.followUp(current, text)).session);
        else updateSession(await api.prompt(current, text));
      } catch (e) {
        fail(e);
        throw e;
      }
    },
    [current, updateSession, fail],
  );

  const abort = useCallback(() => current && api.abort(current).catch(fail), [current, fail]);
  const compact = useCallback(() => current && api.compact(current).then(updateSession).catch(fail), [current, updateSession, fail]);
  const decide = useCallback((toolCallId: string, d: Decision) => current && api.approve(current, toolCallId, d).catch(fail), [current, fail]);
  const branch = useCallback(
    async (timestamp: number) => {
      if (!current) return undefined;
      try {
        return (await api.branch(current, timestamp)).text;
      } catch (e) {
        fail(e);
        return undefined;
      }
    },
    [current, fail],
  );
  const reloadContext = useCallback(async () => {
    if (!current) return undefined;
    try {
      return (await api.reloadContext(current)).contextFiles;
    } catch (e) {
      fail(e);
      return undefined;
    }
  }, [current, fail]);

  return {
    info,
    sessions,
    current,
    setCurrent,
    view,
    connected,
    error,
    clearError: () => setError(undefined),
    unauthorized,
    log: log.current,
    logVersion,
    newSession,
    send,
    abort,
    compact,
    decide,
    branch,
    reloadContext,
  };
}
