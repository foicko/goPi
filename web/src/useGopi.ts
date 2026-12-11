// 数据层：界面 = reduce(事件)。这里只管"状态从哪来"，不管"怎么画"（画法在 App.tsx 和 components/）。
//
//   - 启动：GET /api/info 和会话列表，一个会话都没有就新建一个；
//   - 切换会话：清空 view，订阅 SSE 获取历史尾页和实时事件，旧消息按需加载；
//   - 事件先攒到下一帧再一起 reduce（流式输出时每秒几百个 message_update，逐个 setState 太慢）；
//   - Inspector 的事件日志存在 ref 里原地追加，request_sent / response_raw 只留最近 32 个、合计 4 MiB，
//     更早的换成 omitted 占位（服务器那边也有同样的上限，见 server/session.go）；
//   - 命令走 POST（api.ts），结果从事件流里看，不从响应里看。

import { useCallback, useEffect, useLayoutEffect, useReducer, useRef, useState } from "react";
import { api, subscribe, NotFoundError, UnauthorizedError, type ApprovalMode, type Command, type ImageAttachment, type ModelChoice, type ServerInfo, type SessionInfo, type SessionStats, type Settings } from "./api";
import { initialView, prependHistory, reduce, type SessionView } from "./state/reducer";
import type { Decision, Envelope, HistoryPage } from "./state/events";

type Action = { type: "reset" } | { type: "events"; events: Envelope[] } | { type: "older"; before: string; page: HistoryPage };

function viewReducer(s: SessionView, a: Action): SessionView {
  switch (a.type) {
    case "reset": return initialView;
    case "events": return a.events.reduce(reduce, s);
    case "older": return prependHistory(s, a.before, a.page);
  }
}

export type Gopi = ReturnType<typeof useGopi>;

type SessionSelection = { sessions: SessionInfo[]; current?: string; needsSession?: boolean };

function removeSession(state: SessionSelection, id: string): SessionSelection {
  const sessions = state.sessions.filter((session) => session.id !== id);
  if (state.current !== id) return { ...state, sessions };
  return { sessions, current: (sessions.find((s) => !s.archived) ?? sessions[0])?.id, needsSession: sessions.length === 0 };
}

export function useGopi() {
  const [info, setInfo] = useState<ServerInfo>({});
  const [selection, setSelection] = useState<SessionSelection>({ sessions: [] });
  const { sessions, current, needsSession } = selection;
  const setCurrent = useCallback((id: string) => {
    setSelection((state) => ({ ...state, current: id, needsSession: false }));
  }, []);
  const deletions = useRef(new Set<string>());
  const [deleting, setDeleting] = useState<ReadonlySet<string>>(() => new Set());
  const creatingReplacement = useRef(false);
  const [view, dispatch] = useReducer(viewReducer, initialView);
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState<string>();
  const [unauthorized, setUnauthorized] = useState(false);
  const [subscription, reconnect] = useReducer((n: number) => n + 1, 0);
  const olderRequest = useRef<AbortController | null>(null);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const resetOlder = useCallback(() => {
    olderRequest.current?.abort();
    olderRequest.current = null;
    setLoadingOlder(false);
  }, []);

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
    setSelection((state) => ({
      ...state,
      sessions: state.sessions
        .map((entry) => (entry.id === session.id && entry.lastEventId <= session.lastEventId ? session : entry))
        .sort((a, b) => b.updatedAt - a.updatedAt || b.createdAt - a.createdAt),
    }));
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
        const firstActive = list.find((s) => !s.archived) ?? list[0];
        setSelection({ sessions: list, current: firstActive.id });
      } catch (e) {
        fail(e);
      }
    })();
  }, [fail, refreshSettings]);

  // 切换会话：清空 view，订阅该会话的历史尾页和实时事件。
  useLayoutEffect(() => {
    dispatch({ type: "reset" });
    setConnected(false);
    resetOlder();
    log.current = [];
    diagnostics.current = [];
    diagnosticChars.current = 0;
    setLogVersion((v) => v + 1);
    if (!current) return;
    let refresh: number | undefined;
    let retry: number | undefined;
    let active = true;
    let viewFrame = 0;
    let pending: Envelope[] = [];
    const close = subscribe(
      current,
      (env) => {
        if (env.event.type === "session_loaded") resetOlder();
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
        if (!active || deletions.current.has(current)) return;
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
          if (!active || deletions.current.has(current)) return;
          if (list.length === 0) list = [await api.createSession()];
          if (!active || deletions.current.has(current)) return;
          const stillExists = list.some((s) => s.id === current);
          setSelection((state) => state.current === current ? {
            sessions: list, current: stillExists ? current : list[0].id,
          } : state);
          if (stillExists) retry = window.setTimeout(reconnect, 1000);
        } catch (e) {
          if (!active) return;
          fail(e);
          if (e instanceof TypeError) retry = window.setTimeout(reconnect, 1000);
        }
      },
    );
    return () => {
      active = false;
      olderRequest.current?.abort();
      window.clearTimeout(refresh);
      window.clearTimeout(retry);
      cancelAnimationFrame(viewFrame);
      close();
    };
  }, [current, subscription, updateSession, fail, record, resetOlder]);

  const loadOlder = useCallback(async (beforePrepend: () => void) => {
    const before = view.before;
    if (!current || !before || olderRequest.current) return;
    const request = new AbortController();
    olderRequest.current = request;
    setLoadingOlder(true);
    try {
      const page = await api.history(current, before, request.signal);
      if (!request.signal.aborted) {
        beforePrepend();
        dispatch({ type: "older", before, page });
      }
    } catch (e) {
      if (!request.signal.aborted) fail(e);
    } finally {
      if (olderRequest.current === request) {
        olderRequest.current = null;
        setLoadingOlder(false);
      }
    }
  }, [current, view.before, fail]);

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
      setSelection((state) => ({ sessions: [s, ...state.sessions], current: s.id }));
      return s.id;
    } catch (e) {
      fail(e);
      return undefined;
    }
  }, [fail]);

  useEffect(() => {
    if (!needsSession || creatingReplacement.current) return;
    creatingReplacement.current = true;
    api.createSession().then((created) => {
      setSelection((state) => ({
        sessions: [created, ...state.sessions],
        current: state.current ?? created.id,
      }));
    }).catch((e) => {
      setSelection((state) => ({ ...state, needsSession: false }));
      fail(e);
    }).finally(() => {
      creatingReplacement.current = false;
    });
  }, [needsSession, fail]);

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
        setSelection((state) => ({
          sessions: [r.session, ...state.sessions.filter((x) => x.id !== r.session.id)],
          current: r.session.id,
        }));
        return { id: r.session.id, text: r.text };
      } catch (e) {
        fail(e);
        return undefined;
      }
    },
    [current, fail],
  );

  const stats = useCallback(async () => (current ? api.stats(current).catch(() => undefined) : undefined), [current]);

  // 当前会话的实时统计（上下文窗口占用与累计缓存命中率）：随会话切换、消息结束、压缩与模型切换自动刷新。
  const [sessionStats, setSessionStats] = useState<SessionStats>();
  const statsEpoch = useRef(0);
  const refreshSessionStats = useCallback(() => {
    if (!current) {
      setSessionStats(undefined);
      return;
    }
    const id = current;
    const seq = ++statsEpoch.current;
    api
      .stats(id)
      .then((st) => {
        if (statsEpoch.current === seq) setSessionStats(st);
      })
      .catch(() => {
        if (statsEpoch.current === seq) setSessionStats(undefined);
      });
  }, [current]);

  const currentModelKey = sessions.find((s) => s.id === current)?.model;
  const statsSignal = log.current.reduce(
    (n, e) => (e.event.type === "message_end" || e.event.type === "compaction_end" || e.event.type === "session_loaded" || e.event.type === "agent_settled" ? n + 1 : n),
    0,
  );
  useEffect(() => {
    refreshSessionStats();
  }, [refreshSessionStats, statsSignal, currentModelKey?.provider, currentModelKey?.model, settings?.defaultProvider, settings?.defaultModel]);

  /** 存档或取消存档会话。 */
  const archiveSession = useCallback(
    async (archived: boolean, id = current) => {
      if (!id) return false;
      try {
        const updated = await api.archiveSession(id, archived);
        updateSession(updated);
        return true;
      } catch (e) {
        fail(e);
        return false;
      }
    },
    [current, updateSession, fail],
  );

  /** 删除会话：若删的是当前会话，切到下一条未存档会话，没有则新建一个。 */
  const deleteSession = useCallback(
    async (id = current) => {
      if (!id || deletions.current.has(id)) return false;
      deletions.current.add(id);
      setDeleting(new Set(deletions.current));
      try {
        await api.deleteSession(id);
        setSelection((state) => removeSession(state, id));
        return true;
      } catch (e) {
        if (e instanceof UnauthorizedError) fail(e);
        throw e;
      } finally {
        deletions.current.delete(id);
        setDeleting(new Set(deletions.current));
      }
    },
    [current, fail],
  );

  /** 切换审批模式（default / turbo）并持久化到 settings.json。 */
  const setApprovalMode = useCallback(
    async (mode: ApprovalMode) => {
      try {
        const next = await api.saveDefaults({ approvalMode: mode });
        setSettings(next);
        setInfo((prev) => ({ ...prev, approvalMode: next.approvalMode }));
        return true;
      } catch (e) {
        fail(e);
        return false;
      }
    },
    [fail],
  );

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
    loadOlder,
    loadingOlder,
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
    archiveSession,
    deleting,
    deleteSession,
    setApprovalMode,
    fork,
    stats,
    sessionStats,
  };
}
