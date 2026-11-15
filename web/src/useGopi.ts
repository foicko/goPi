// 数据层：界面 = reduce(事件)。这里只管"状态从哪来"，不管"怎么画"（画法在 App.tsx 和 components/）。
//
//   - 启动：GET /api/info 和会话列表，一个会话都没有就新建一个；
//   - 切换会话：清空 view，从第 1 个事件重新订阅 SSE，服务器补发全部历史，reduce 一遍就还原了对话；
//   - 事件先攒到下一帧再一起 reduce（流式输出时每秒几百个 message_update，逐个 setState 太慢）；
//   - Inspector 的事件日志存在 ref 里原地追加，request_sent / response_raw 只留最近 32 个、合计 4 MiB，
//     更早的换成 omitted 占位（服务器那边也有同样的上限，见 server/session.go）；
//   - 命令走 POST（api.ts），结果从事件流里看，不从响应里看。
//
// UI Hub 原型（web/prototype-hub/src/gopi/useGopi.ts）就是从这里拆出来的，两边保持一致。

import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { api, subscribe, NotFoundError, UnauthorizedError, type Command, type ImageAttachment, type ModelChoice, type ServerInfo, type SessionInfo, type Settings } from "./api";
import { initialView, reduce, type SessionView } from "./state/reducer";
import type { Decision, Envelope } from "./state/events";

type Action = { type: "reset" } | { type: "events"; events: Envelope[] };

function viewReducer(s: SessionView, a: Action): SessionView {
  return a.type === "reset" ? initialView : a.events.reduce(reduce, s);
}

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

  // Inspector 的事件日志：按 id 去重（重连补发的会重复），每帧最多通知一次重绘。
  const log = useRef<Envelope[]>([]);
  const diagnostics = useRef<{ index: number; chars: number }[]>([]);
  const diagnosticChars = useRef(0);
  const [logVersion, setLogVersion] = useState(0);
  const frame = useRef(0);
  const record = useCallback((env: Envelope) => {
    const l = log.current;
    if (env.event.type === "session_loaded" && env.id < (l.at(-1)?.id ?? 0)) {
      l.length = 0;
      diagnostics.current = [];
      diagnosticChars.current = 0;
    }
    if (l.length > 0 && env.id <= l[l.length - 1].id) return;
    l.push(env);
    if ((env.event.type === "request_sent" || env.event.type === "response_raw") && !env.event.omitted) {
      const chars = JSON.stringify(env.event).length;
      diagnostics.current.push({ index: l.length - 1, chars });
      diagnosticChars.current += chars;
      while (diagnostics.current.length > 32 || diagnosticChars.current > 4 * 1024 * 1024) {
        const { index, chars } = diagnostics.current.shift()!;
        diagnosticChars.current -= chars;
        const old = l[index];
        if (old.event.type === "request_sent") l[index] = { ...old, event: { ...old.event, body: null, omitted: true } };
        else if (old.event.type === "response_raw") l[index] = { ...old, event: { ...old.event, events: [], omitted: true } };
      }
    }
    if (!frame.current) {
      frame.current = requestAnimationFrame(() => {
        frame.current = 0;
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

  const refreshInfo = useCallback(() => api.info().then(setInfo).catch(fail), [fail]);

  // 设置（服务商和模型）：输入框的模型菜单要用。演示模式也有（只是用不上），取不到就当没有。
  const [settings, setSettings] = useState<Settings>();
  const refreshSettings = useCallback(() => api.settings().then(setSettings).catch(() => setSettings(undefined)), []);

  // 启动：服务器信息 + 设置 + 会话列表，一个都没有就新建。
  useEffect(() => {
    (async () => {
      try {
        refreshSettings();
        setInfo(await api.info());
        let list = await api.sessions();
        if (list.length === 0) list = [await api.createSession()];
        setSessions(list);
        setCurrent(list[0].id);
      } catch (e) {
        fail(e);
      }
    })();
  }, [fail, refreshSettings]);

  // 切换会话：清空 view，从第 1 个事件重新订阅。
  useEffect(() => {
    if (!current) return;
    dispatch({ type: "reset" });
    log.current = [];
    diagnostics.current = [];
    diagnosticChars.current = 0;
    setLogVersion((v) => v + 1);
    let refresh: number | undefined;
    let retry: number | undefined;
    let active = true;
    let viewFrame = 0;
    let pending: Envelope[] = [];
    const close = subscribe(
      current,
      (env) => {
        pending.push(env);
        if (!viewFrame) {
          viewFrame = requestAnimationFrame(() => {
            viewFrame = 0;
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
      // 连接被服务器拒绝（例如 404）：服务重启后，一个从没说过话、因此没有存盘的会话就不存在了。
      // 重新取列表，换到最近的会话；一个都没有就新建一个。
      async () => {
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
      cancelAnimationFrame(viewFrame);
      close();
    };
  }, [current, subscription, updateSession, fail, record]);

  // 别的会话在后台运行时，隔一会儿刷新它的状态（列表里的运行标记）。
  useEffect(() => {
    const running = sessions.filter((s) => s.running && s.id !== current).map((s) => s.id);
    if (!running.length) return;
    const timer = window.setTimeout(async () => {
      const results = await Promise.allSettled(running.map(api.session));
      for (const result of results) {
        if (result.status === "fulfilled") updateSession(result.value);
        else fail(result.reason);
      }
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [sessions, current, updateSession, fail]);

  const newSession = useCallback(async () => {
    try {
      const s = await api.createSession();
      setSessions((list) => [s, ...list]);
      setCurrent(s.id);
      return s.id;
    } catch (e) {
      fail(e);
      return undefined;
    }
  }, [fail]);

  /** 没在运行：普通 prompt；运行中：steer（插话）或 followUp（追加）。失败时抛出，调用方把文字和图片放回输入框。 */
  const send = useCallback(
    async (text: string, mode?: "steer" | "followUp", images?: ImageAttachment[]) => {
      if (!current) throw new Error("会话尚未就绪");
      setError(undefined);
      const imgs = images?.length ? images : undefined;
      try {
        if (mode === "steer") updateSession((await api.steer(current, text, imgs)).session);
        else if (mode === "followUp") updateSession((await api.followUp(current, text, imgs)).session);
        else updateSession(await api.prompt(current, text, imgs));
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
  /** 分支：服务器把会话退回到这条消息之前（发 session_loaded，界面随之重建）；返回那条消息的文字。 */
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
  /** 这个会话改用别的模型或思考强度（下一条消息起生效）。persist：同时存成新会话的默认值。 */
  const selectModel = useCallback(
    async (choice: Partial<ModelChoice>, persist = true) => {
      if (!current) return;
      try {
        updateSession(await api.selectModel(current, { ...choice, persist }));
        if (persist) {
          refreshInfo();
          refreshSettings();
        }
      } catch (e) {
        fail(e);
      }
    },
    [current, updateSession, fail, refreshInfo, refreshSettings],
  );

  /** 设置页面保存后：默认模型、服务商列表变了，当前会话的模型显示名也可能变了（例如改了服务商名字）。 */
  const settingsChanged = useCallback(() => {
    refreshInfo();
    refreshSettings();
    if (current) api.session(current).then(updateSession).catch(fail);
  }, [current, refreshInfo, refreshSettings, updateSession, fail]);

  // 斜杠命令（提示词模板和技能）：换会话时取一次，重新读取项目说明后再取。
  const [commands, setCommands] = useState<Command[]>([]);
  const refreshCommands = useCallback(() => {
    if (!current) return;
    api.commands(current).then(setCommands).catch(() => setCommands([]));
  }, [current]);
  useEffect(refreshCommands, [refreshCommands]);

  const reloadContext = useCallback(async () => {
    if (!current) return undefined;
    try {
      const files = (await api.reloadContext(current)).contextFiles;
      refreshCommands();
      return files;
    } catch (e) {
      fail(e);
      return undefined;
    }
  }, [current, fail, refreshCommands]);

  /** 清空排队的插话和追加，返回清掉的文字。 */
  const clearQueue = useCallback(async () => {
    if (!current) return [];
    try {
      const q = await api.clearQueue(current);
      return [...q.steering, ...q.followUp];
    } catch (e) {
      fail(e);
      return [];
    }
  }, [current, fail]);

  const abortRetry = useCallback(() => current && api.abortRetry(current).catch(fail), [current, fail]);

  /** 给会话起名字（空字符串清除）。id 不给时是当前会话。 */
  const rename = useCallback(
    async (name: string, id = current) => {
      if (!id) return;
      try {
        updateSession(await api.rename(id, name));
      } catch (e) {
        fail(e);
      }
    },
    [current, updateSession, fail],
  );

  /** 分出新会话并切过去：timestamp 是用户消息的（fork），不给时复制整个会话（clone）。返回 fork 时那条消息的文字。 */
  const fork = useCallback(
    async (timestamp?: number, id = current) => {
      if (!id) return undefined;
      try {
        const r = await api.fork(id, timestamp === undefined ? { clone: true } : { timestamp });
        setSessions((list) => [r.session, ...list.filter((x) => x.id !== r.session.id)]);
        setCurrent(r.session.id);
        return { id: r.session.id, text: r.text };
      } catch (e) {
        fail(e);
        return undefined;
      }
    },
    [current, fail],
  );

  const stats = useCallback(async () => (current ? api.stats(current).catch(() => undefined) : undefined), [current]);

  return {
    info,
    refreshInfo,
    settings,
    settingsChanged,
    selectModel,
    sessions,
    current,
    setCurrent,
    view,
    connected,
    error,
    clearError: useCallback(() => setError(undefined), []),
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
    commands,
    clearQueue,
    abortRetry,
    rename,
    fork,
    stats,
  };
}
