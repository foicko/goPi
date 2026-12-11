// goPi 的 Web 界面，骨架来自 UI Hub 配方 agent-workspace：
//
//   ┌ 左栏 nav ──────────┬ 中栏 main ───────────────────────────┬ 右栏 work ─────────────┐
//   │ 工作区、新会话       │ 标题 + beui:agent-progress            │ beui:tabs               │
//   │ beui:ai-sidebar     │ beui:message-scroller（对话 Thread）   │  文件  工作目录文件树     │
//   │  会话（含已存档）    │ 排队的插话 / 追加                      │  活动  agent-activity    │
//   │ 设置、连接状态       │ beui:prompt-input（审批模式切换）      │                         │
//   └─────────────────────┴───────────────────────────────────────┴─────────────────────────┘
//   beui:animated-toast-stack：只用于短暂的确认（已允许、已回退……）；需要处理的错误显示在输入框上方，不用 toast。
//
// 状态从哪来见 useGopi.ts（界面 = reduce(事件)）；goPi 概念到组件 props 的映射见 components/adapters.ts。
// 组件源码（components/beui）不改，换肤只在 theme.css。
//
// 快捷键用 Alt（Ctrl+N 之类被浏览器占用）：Alt+N 新会话，Alt+B 开关右栏，Alt+S 开关左栏；运行中 Esc 中断。

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { ArrowLeft, Brain, CornerDownLeft, FileText, FlaskConical, FolderTree, ImagePlus, Menu, MessageSquare, PanelLeft, PanelRight, Pencil, Plus, Settings, Shield, Sparkles, Zap } from "lucide-react";
import { AISidebar, type SidebarResource } from "./components/beui/components/agents/ai-sidebar";
import { MessageScroller } from "./components/beui/components/agents/message-scroller";
import { PromptInput, type PromptAction, type PromptModel } from "./components/beui/components/agents/prompt-input";
import { AgentProgress } from "./components/beui/components/agents/loading-states/agent-progress";
import { AnimatedToastStack, useAnimatedToastStack } from "./components/beui/components/motion/animated-toast-stack";
import { cn } from "./components/beui/lib/utils";
import { useGopi } from "./useGopi";
import { Thread } from "./components/Thread";
import { SidePanel, type PanelTab } from "./components/SidePanel";
import { SettingsPage, type SettingsTab, useModelOptions } from "./components/SettingsPage";
import { api, type ImageAttachment, type SessionInfo, type SessionStats, type ThinkingLevel } from "./api";
import { AttachmentStrip, SlashMenu, matchCommands, readImages, slashQuery } from "./components/Composer";
import { SessionMenu } from "./components/SessionMenu";
import { CwdContext } from "./components/FileLabel";
import { progressLabel } from "./components/adapters";
import type { ToolView } from "./state/reducer";
import type { Decision } from "./state/events";

const DECISION_TEXT: Record<Decision, string> = { once: "已允许一次", always: "本会话总是允许", deny: "已拒绝" };
const OPEN_SETTINGS = "__settings";
const THINKING_CYCLE: ThinkingLevel[] = ["off", "low", "medium", "high", "xhigh"];
/** 输入框里思考强度的中文档位（设置页的下拉框也是这几个词）。 */
const THINKING_TEXT: Record<string, string> = { off: "关闭", low: "低", medium: "中", high: "高", xhigh: "很高" };

/** 右栏开没开、在哪一页，记在 localStorage（只是这个浏览器的偏好；隐私模式下读写会失败，就用默认值）。 */
function loadPref<T extends string>(key: string, fallback: T): T {
  try {
    return (localStorage.getItem(key) as T | null) ?? fallback;
  } catch {
    return fallback;
  }
}
function savePref(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // 存不下就算了：下次打开页面用默认值
  }
}

const PANEL_W = 400;
const clampPanelW = (w: number) => (Number.isFinite(w) ? Math.round(Math.min(Math.max(w, 320), Math.min(760, window.innerWidth * 0.6))) : PANEL_W);

export function App() {
  const g = useGopi();
  const { view } = g;
  const { toasts, showToast, dismissToast } = useAnimatedToastStack({ defaultDuration: 2600, limit: 3 });

  // 主区显示对话还是设置页。设置页不影响会话：切回来时对话还在（事件订阅一直开着）。还没有 API key 时先打开设置页。
  const [page, setPage] = useState<"chat" | "settings">("chat");
  const [settingsTab, setSettingsTab] = useState<SettingsTab>("models");
  const openSettings = useCallback((tab: SettingsTab = "models") => {
    setSettingsTab(tab);
    setPage("settings");
  }, []);
  useEffect(() => {
    if (g.info.hasApiKey === false) openSettings("models");
  }, [g.info.hasApiKey, openSettings]);

  // 右栏：宽屏默认打开，记住上次开没开。窄屏（≤1100px）上它盖在对话上，所以每次打开页面都先关着，
  // 不然在宽屏上开过一次，到手机上刷新就是一整屏的右栏（2026-11-15 设计检查）。
  const [panel, setPanelState] = useState(() => window.matchMedia("(min-width: 1101px)").matches && loadPref("gopi.panel", "open") === "open");
  const setPanel = useCallback((open: boolean | ((o: boolean) => boolean)) => {
    setPanelState((prev) => {
      const next = typeof open === "function" ? open(prev) : open;
      savePref("gopi.panel", next ? "open" : "closed");
      return next;
    });
  }, []);
  const [panelTab, setPanelTabState] = useState<PanelTab>(() => {
    const saved = loadPref<string>("gopi.panelTab", "files");
    return saved === "activity" ? "activity" : "files";
  });
  const setPanelTab = useCallback((t: PanelTab) => {
    setPanelTabState(t);
    savePref("gopi.panelTab", t);
  }, []);

  // 右栏宽度（2026-11-16）：拖右栏左边缘改，记在 localStorage；写到 .ws 的 --panel-w 上，layout.css 用它排网格。
  const [panelW, setPanelW] = useState(() => clampPanelW(Number(loadPref("gopi.panelWidth", String(PANEL_W)))));
  const resizePanel = useCallback((w: number) => {
    const next = clampPanelW(w);
    setPanelW(next);
    savePref("gopi.panelWidth", String(next));
  }, []);
  const startResize = useCallback(
    (e: ReactPointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      const handle = e.currentTarget;
      handle.setPointerCapture(e.pointerId);
      handle.dataset.dragging = "";
      document.body.classList.add("ws-resizing");
      const move = (ev: PointerEvent) => resizePanel(window.innerWidth - ev.clientX);
      const up = () => {
        delete handle.dataset.dragging;
        document.body.classList.remove("ws-resizing");
        handle.removeEventListener("pointermove", move);
        handle.removeEventListener("pointerup", up);
        handle.removeEventListener("pointercancel", up);
      };
      handle.addEventListener("pointermove", move);
      handle.addEventListener("pointerup", up);
      handle.addEventListener("pointercancel", up);
    },
    [resizePanel],
  );

  // 右栏活动页点了一步：对话滚到它（Thread 里的 data-anchor），闪一下。窄屏上右栏盖着对话，先关掉。
  const jumpTo = useCallback(
    (anchor: string) => {
      const el = document.querySelector<HTMLElement>(`.ws-stage [data-anchor="${CSS.escape(anchor)}"]`);
      if (!el) return;
      if (!window.matchMedia("(min-width: 1101px)").matches) setPanel(false);
      el.scrollIntoView({ block: "center", behavior: "smooth" });
      el.classList.remove("ws-flash");
      void el.offsetWidth; // 重新触发动画
      el.classList.add("ws-flash");
      window.setTimeout(() => el.classList.remove("ws-flash"), 1500);
    },
    [setPanel],
  );

  // 手机宽度（≤720px）上左栏是从左边滑出的抽屉，平时收起；桌面端支持折叠隐藏，记住上次状态。
  const [nav, setNav] = useState(false);
  const [sideOpen, setSideOpenState] = useState(() => loadPref<string>("gopi.side", "open") !== "closed");
  const setSideOpen = useCallback((open: boolean | ((o: boolean) => boolean)) => {
    setSideOpenState((prev) => {
      const next = typeof open === "function" ? open(prev) : open;
      savePref("gopi.side", next ? "open" : "closed");
      return next;
    });
  }, []);

  // 每个会话一份草稿：切走再切回来，没发出去的字还在。
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const draft = g.current ? drafts[g.current] ?? "" : "";
  const setDraft = useCallback(
    (text: string) => {
      if (g.current) setDrafts((all) => ({ ...all, [g.current!]: text }));
    },
    [g.current],
  );
  // 每个会话一份附带的图片（和草稿一样，切走再切回来还在）。
  const [attachmentsBySession, setAttachmentsBySession] = useState<Record<string, ImageAttachment[]>>({});
  const attachments = g.current ? attachmentsBySession[g.current] ?? [] : [];
  const setAttachments = useCallback(
    (update: (list: ImageAttachment[]) => ImageAttachment[]) => {
      if (g.current) setAttachmentsBySession((all) => ({ ...all, [g.current!]: update(all[g.current!] ?? []) }));
    },
    [g.current],
  );
  const fileInput = useRef<HTMLInputElement>(null);
  const addFiles = async (files: Iterable<File>) => {
    const { images, skipped } = await readImages(files);
    if (images.length) setAttachments((list) => [...list, ...images].slice(0, 20));
    if (skipped.length) showToast({ title: "图片太大，没有添加", description: skipped.join("、"), status: "neutral" });
  };

  // 斜杠命令菜单：输入框里只有 "/xxx" 时弹出；Esc 收起，直到文字再变。
  const [slashActive, setSlashActive] = useState(0);
  const [slashDismissed, setSlashDismissed] = useState<string>();
  const query = slashQuery(draft);
  const slashOpen = query !== undefined && slashDismissed !== draft;
  const slashItems = slashOpen ? matchCommands(g.commands, query) : [];
  useEffect(() => setSlashActive(0), [query]);
  const pickCommand = (name: string) => {
    setDraft(`/${name} `);
    setSlashDismissed(undefined);
  };

  // 标题栏里改会话名字。
  const [renaming, setRenaming] = useState(false);

  // 运行中发出的消息是插话（这一轮的工具做完就交给模型）还是追加（全部做完再处理）。
  const [mode, setMode] = useState<"steer" | "followUp">("steer");

  // 进入或切换会话时，对话要直接停在最底部（2026-11-15 用户反馈）。MessageScroller 在内容长高时平滑滚到底，
  // 换会话时内容从空一下变成整段历史，于是会从第一条消息一路滑下去；从磁盘打开的会话要等一会儿才有内容，
  // 按时间猜不准。所以：换会话后关掉平滑滚动，等这个会话的历史第一次画出来，在浏览器绘制之前（layout effect）
  // 直接把滚动位置放到底，再过 500ms（图片、代码高亮让内容再长高一点）恢复平滑，之后的新输出照样平滑跟随。
  // MessageScroller 也按会话重新挂载，"是否跟随底部"的状态不会从上一个会话带过来。
  const scrollerRef = useRef<HTMLElement>(null);
  const jumpPending = useRef(true);
  const historyAnchor = useRef<{ element: Element; top: number } | null>(null);
  const [instantScroll, setInstantScroll] = useState(true);
  useLayoutEffect(() => {
    historyAnchor.current = null;
    jumpPending.current = true;
    setInstantScroll(true);
  }, [g.current, view.historyRevision]);
  useLayoutEffect(() => {
    const anchor = historyAnchor.current;
    const viewport = scrollerRef.current;
    if (anchor && viewport?.contains(anchor.element)) {
      viewport.scrollTop += anchor.element.getBoundingClientRect().top - anchor.top;
    }
    historyAnchor.current = null;
  }, [view.before]);
  useLayoutEffect(() => {
    const v = scrollerRef.current;
    if (!jumpPending.current || !v || view.items.length === 0) return;
    v.scrollTop = v.scrollHeight;
    jumpPending.current = false;
    // 不在 effect 的清理里取消：items 在 500ms 内再变一次时，清理会把计时器取消，平滑滚动就再也不恢复了。
    window.setTimeout(() => setInstantScroll(false), 500);
  }, [g.current, view.items]);

  const loadOlder = () => void g.loadOlder(() => {
    const element = scrollerRef.current?.querySelector("[data-thread]")?.firstElementChild;
    if (element) historyAnchor.current = { element, top: element.getBoundingClientRect().top };
  });

  // 悬浮输入栏（2026-11-16 用户要求）：输入栏的高度会变（多行、图片、排队的插话、错误提示），
  // 用 ResizeObserver 量出来写成 ws-stage 上的 --compose-h，对话底部按它留白。
  const stageRef = useRef<HTMLDivElement>(null);
  const composeRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const stage = stageRef.current;
    const box = composeRef.current;
    if (!stage || !box) return;
    const ro = new ResizeObserver(() => stage.style.setProperty("--compose-h", `${box.offsetHeight}px`));
    ro.observe(box);
    return () => ro.disconnect();
  }, [page]);

  // 运行中每秒刷新一次：进度条的计时、重试倒计时、活动面板的时长。

  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!view.running) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [view.running]);

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (!e.altKey || e.ctrlKey || e.metaKey) return;
      const k = e.key.toLowerCase();
      if (k === "n") {
        e.preventDefault();
        g.newSession().then((id) => id && setPage("chat"));
      } else if (k === "b") {
        e.preventDefault();
        setPanel((p) => !p);
      } else if (k === "s") {
        e.preventDefault();
        setSideOpen((o) => !o);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [g.newSession, setPanel, setSideOpen]);

  // 左栏：活跃会话 +（如有）已存档会话。树由宿主拥有（选中和展开状态放在这里，不放在组件里）。
  const modelOptions = useModelOptions(g.settings);
  const sessionById = useMemo(() => new Map(g.sessions.map((s) => [s.id, s])), [g.sessions]);
  const sidebarItems = useMemo<SidebarResource[]>(() => {
    const toNode = (s: SessionInfo) => ({
      id: `s:${s.id}`,
      label: `${s.running ? "● " : ""}${s.title || "新会话"} · ${g.deleting.has(s.id) ? "删除中" : when(s.updatedAt || s.createdAt)}`,
      kind: "file" as const,
    });
    const active = g.sessions.filter((s) => !s.archived).map(toNode);
    const archived = g.sessions.filter((s) => s.archived).map(toNode);
    const groups: SidebarResource[] = [{ id: "sessions", label: "会话", kind: "folder", children: active }];
    if (archived.length > 0) {
      groups.push({ id: "archived", label: `已存档（${archived.length}）`, kind: "folder", children: archived });
    }
    return groups;
  }, [g.sessions, g.deleting]);

  const sending = useRef(false);
  const send = async (text: string, followUp = false) => {
    const t = text.trim();
    const images = attachments;
    if ((!t && !images.length) || sending.current) return;
    sending.current = true;
    const kind = view.running ? (followUp ? "followUp" : mode) : undefined;
    setDraft("");
    setAttachments(() => []);
    try {
      await g.send(t, kind, images);
      if (kind) showToast({ title: kind === "steer" ? "已插话" : "已追加", description: kind === "steer" ? "这一轮的工具做完后交给模型" : "agent 全部做完后再处理", status: "info" });
    } catch {
      // 没送出去：文字和图片都放回去（错误显示在输入框上方）
      setDraft(t);
      setAttachments(() => images);
    } finally {
      sending.current = false;
    }
  };

  const decide = useCallback(
    (tool: ToolView, d: Decision) => {
      g.decide(tool.id, d);
      showToast({ title: DECISION_TEXT[d], description: tool.name, status: d === "deny" ? "neutral" : "success" });
    },
    [g.decide, showToast],
  );

  const branch = async (timestamp: number) => {
    const text = await g.branch(timestamp);
    if (text === undefined) return;
    setDraft(text);
    showToast({ title: "已回到这条消息之前", description: "原来的内容仍保存在会话文件里", status: "success" });
  };

  /** 从一条用户消息分出新会话（fork）：切到新会话，那条消息的文字放进它的输入框。 */
  const fork = async (timestamp: number) => {
    const r = await g.fork(timestamp);
    if (!r) return;
    setDrafts((all) => ({ ...all, [r.id]: r.text }));
    setPage("chat");
    showToast({ title: "已分叉为新会话", description: "原会话不变，可以在左栏切回去", status: "success" });
  };
  /** 克隆整个会话（pi 的 /clone）。界面上叫"克隆"，不叫"复制"：菜单里还有"复制会话 ID"（拷到剪贴板），同一个词两种意思会看错。 */
  const clone = async (id?: string) => {
    if (await g.fork(undefined, id)) {
      setPage("chat");
      showToast({ title: "已克隆会话", description: "新会话带着完整的对话，原会话不变", status: "success" });
    }
  };
  /** 导出成 HTML：让浏览器下载（cookie 会带上）。 */
  const exportHTML = (id = g.current) => {
    if (!id) return;
    const a = document.createElement("a");
    a.href = api.exportURL(id);
    a.download = `gopi-session-${id}.html`;
    a.click();
  };
  const showStats = async () => {
    const st = await g.stats();
    if (!st) return;
    const pct = st.contextWindow ? `${Math.round((st.contextTokens / st.contextWindow) * 100)}%` : "未知";
    showToast({
      title: "会话统计",
      description: `用户 ${st.userMessages} 条 · 助手 ${st.assistantMessages} 条 · 工具调用 ${st.toolCalls} 次 · 共用 ${fmtTokens(st.tokens.totalTokens)} token · 上下文约 ${fmtTokens(st.contextTokens)}（${pct}）· 自动压缩${st.autoCompaction ? "开" : "关"} · 自动重试${st.autoRetry ? "开" : "关"}`,
      status: "info",
      duration: 8000,
    });
  };

  // 输入框的 + 菜单只放和"这次对话的上下文"有关的操作；会话本身的操作（重命名、克隆、导出）在标题栏和左栏的会话菜单里，
  // 新会话和设置在左栏。以前两处各放一份，菜单又长又重复（2026-11-15 设计检查）。说明都压成一行。
  const canCompact = view.items.some((i) => i.kind === "assistant");
  const hasMessages = view.items.length > 0;
  const actions: PromptAction[] = [
    { value: "compact", label: "压缩上下文", description: "较早的对话换成摘要", disabled: !canCompact },
    { value: "reload", label: "重新读取项目资源", description: "AGENTS.md、技能、模板改过后用" },
    { value: "stats", label: "会话统计", description: "token 用量和上下文大小" },
  ];
  const onAction = async (action: string) => {
    if (action === "compact") g.compact();
    else if (action === "stats") showStats();
    else if (action === "reload") {
      const loaded = await g.reloadContext();
      if (loaded) showToast({ title: loaded.length ? `已重载 ${loaded.length} 份项目说明` : "当前会话没有项目说明", description: "技能、提示词模板和 SYSTEM.md / APPEND_SYSTEM.md 也已重新读取", status: "success" });
    }
  };

  // 模型选择器：所有服务商下的模型，选中的只改这个会话（同时存成新会话的默认值，pi 的 setModel + persist）。
  // 服务商没有 key 的模型不能选；最后一项打开设置页。演示模式用的是固定的假模型，只显示它。
  const session = g.sessions.find((s) => s.id === g.current);
  const sessionModel = session?.model;
  const selected = modelOptions.find((m) => sessionModel && m.provider === sessionModel.provider && m.model === sessionModel.model);
  const models: PromptModel[] =
    g.info.demo || !modelOptions.length
      ? g.info.model
        ? [{ value: g.info.model, label: g.info.model }, { value: OPEN_SETTINGS, label: "管理模型…" }]
        : [{ value: OPEN_SETTINGS, label: "添加模型…" }]
      : [
          ...modelOptions.map((m) => ({
            value: m.value,
            disabled: !m.usable,
            label: (
              <span className="flex min-w-0 items-baseline gap-1.5" title={m.usable ? undefined : `${m.providerName} 还没有 API key`}>
                <span className="truncate">{m.label}</span>
                <span className="ws-model-provider flex-none text-xs text-muted-foreground">{m.usable ? m.providerName : "缺 key"}</span>
              </span>
            ),
          })),
          { value: OPEN_SETTINGS, label: "管理模型…" },
        ];
  const modelValue = g.info.demo ? g.info.model : selected?.value;
  // 思考强度：这个会话的。点一下换到下一档（pi 的 Shift+Tab 循环）；模型不支持思考时不显示。
  const thinking = g.info.demo ? g.info.thinkingLevel : sessionModel?.thinkingLevel;
  const canThink = !g.info.demo && (selected?.reasoning ?? false);
  const cycleThinking = () => {
    const i = THINKING_CYCLE.indexOf((thinking ?? "off") as ThinkingLevel);
    g.selectModel({ thinkingLevel: THINKING_CYCLE[(i + 1) % THINKING_CYCLE.length] });
  };

  const approvalMode = g.settings?.approvalMode ?? g.info.approvalMode ?? "default";
  const toggleApprovalMode = async () => {
    const next = approvalMode === "turbo" ? "default" : "turbo";
    if (await g.setApprovalMode(next)) {
      showToast({
        title: next === "turbo" ? "已切换为 Turbo 模式" : "已切换为默认审批模式",
        description: next === "turbo" ? "所有命令与文件修改将自动放行，无需审批" : "白名单外的命令和修改操作需要手动批准",
        status: next === "turbo" ? "info" : "success",
      });
    }
  };
  const archiveOne = async (id: string, archived: boolean) => {
    if (await g.archiveSession(archived, id)) {
      showToast({ title: archived ? "已存档会话" : "已取消存档", status: "success" });
    }
  };
  const deleteOne = async (id: string) => {
    try {
      if (await g.deleteSession(id)) {
        showToast({ title: "已删除会话", status: "neutral" });
      }
    } catch (e) {
      showToast({ title: "删除会话失败", description: e instanceof Error ? e.message : String(e), status: "error" });
    }
  };

  // 键盘：运行中 Alt+Enter 追加、Esc 中断；输入法组字时都不算。
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing) return;
    // 菜单里没有可选的命令时只显示一行说明：Esc 收起它，其余按键照常（Enter 照样发送）。
    if (slashOpen && !slashItems.length && e.key === "Escape") {
      e.preventDefault();
      setSlashDismissed(draft);
      return;
    }
    if (slashItems.length) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        const n = slashItems.length;
        setSlashActive((i) => (i + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
        return;
      }
      if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey && !e.altKey)) {
        e.preventDefault();
        pickCommand(slashItems[Math.min(slashActive, slashItems.length - 1)].name);
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        setSlashDismissed(draft);
        return;
      }
    }
    // 只有图片、没有文字：PromptInput 自己不会提交（它要求有文字），这里替它发。
    if (e.key === "Enter" && !e.shiftKey && !e.altKey && !draft.trim() && attachments.length) {
      e.preventDefault();
      send(draft);
      return;
    }
    if (!view.running) return;
    if (e.key === "Enter" && e.altKey) {
      e.preventDefault();
      send(draft, true);
    } else if (e.key === "Escape") {
      e.preventDefault();
      g.abort();
    }
  };

  if (g.unauthorized) {
    return (
      <div className="flex min-h-screen items-center justify-center p-6">
        <div className="max-w-md rounded-2xl border border-border p-6 text-sm leading-relaxed">
          <h1 className="mb-2 text-base font-semibold">需要启动 token</h1>
          <p className="text-muted-foreground">
            请打开 gopi 启动时在终端里打印的网址（形如 <code className="font-mono">http://127.0.0.1:8787/api/auth?token=…</code>）。
          </p>
        </div>
      </div>
    );
  }

  const current = g.sessions.find((s) => s.id === g.current);
  const placeholder = view.compacting
    ? "正在压缩上下文…（现在发的消息会在压缩结束后发出）"
    : view.running
      ? mode === "steer"
        ? "插话：这一轮的工具做完后交给模型"
        : "追加：agent 全部做完后再处理"
      : "让 goPi 做点什么…";

  return (
    <CwdContext.Provider value={g.info.cwd}>
    <div className={cn("ws", panel && page === "chat" && "ws-with-panel", !sideOpen && "ws-side-collapsed", nav && "ws-nav-open")} style={{ "--panel-w": `${panelW}px` } as CSSProperties}>
      {/* 手机宽度上左栏是抽屉：点外面的遮罩收起（更宽时 layout.css 把遮罩隐藏）。 */}
      {nav && <div className="ws-nav-backdrop" aria-hidden onClick={() => setNav(false)} />}
      <aside className="ws-side" aria-label="会话列表">
        <div className="flex items-center justify-between gap-2 px-3 pb-2 pt-3">
          <div className="flex min-w-0 items-center gap-2">
            <span className="inline-flex size-7 flex-none items-center justify-center rounded-lg bg-primary text-sm font-semibold text-primary-foreground" aria-hidden>
              π
            </span>
            <div className="min-w-0">
              <p className="flex items-center gap-1.5 text-sm font-semibold">
                {baseName(g.info.cwd)}
                {g.info.demo && <span className="rounded bg-muted px-1 text-[11px] font-normal text-muted-foreground">演示</span>}
              </p>
              <p className="truncate font-mono text-xs text-muted-foreground" title={g.info.cwd}>
                {g.info.cwd ?? "…"}
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={() =>
              g.newSession().then((id) => {
                if (!id) return;
                setPage("chat");
                setNav(false);
              })
            }
            aria-label="新会话（Alt+N）"
            title="新会话（Alt+N）"
            className="ws-icon-btn flex-none"
          >
            <Plus className="size-4" aria-hidden />
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-1.5" data-hub-component="beui:ai-sidebar">
          <AISidebar
            items={sidebarItems}
            activeId={page === "chat" && g.current ? `s:${g.current}` : null}
            defaultExpandedIds={["sessions"]}
            onActiveChange={(id) => {
              if (!id.startsWith("s:")) return;
              g.setCurrent(id.slice(2));
              setPage("chat");
              setNav(false);
            }}
            renderIcon={(item) => (item.id.startsWith("s:") ? <MessageSquare className="size-4" /> : undefined)}
            // 组件默认的行菜单是"重命名 / 移动"，goPi 的会话不支持这两件事，换成 goPi 自己的操作。
            renderMenu={(item, { close }) => (
              <SidebarMenu
                item={item}
                session={item.id.startsWith("s:") ? sessionById.get(item.id.slice(2)) : undefined}
                deleting={item.id.startsWith("s:") && g.deleting.has(item.id.slice(2))}
                close={close}
                onNew={() => g.newSession().then((id) => id && setPage("chat"))}
                onCopied={() => showToast({ title: "已复制会话 ID", status: "success" })}
                onRename={(id) => {
                  g.setCurrent(id);
                  setPage("chat");
                  setRenaming(true);
                }}
                onClone={(id) => clone(id)}
                onExport={(id) => exportHTML(id)}
                onArchive={(id, archived) => void archiveOne(id, archived)}
                onDelete={(id) => void deleteOne(id)}
              />
            )}
            ariaLabel="会话列表"
          />
        </div>
        <div className="flex flex-col gap-1 border-t border-border p-2">
          <button
            type="button"
            aria-current={page === "settings" ? "page" : undefined}
            onClick={() => {
              if (page === "settings") setPage("chat");
              else openSettings("models");
              setNav(false);
            }}
            className={cn("ws-icon-btn w-full justify-start px-2", page === "settings" && "bg-muted text-foreground")}
          >
            <Settings className="size-4" aria-hidden />
            设置
            {g.info.hasApiKey === false && <span className="ml-auto rounded bg-warning/15 px-1.5 text-xs text-warning">缺 API key</span>}
          </button>
          <p className="flex items-center gap-2 px-2 text-xs text-muted-foreground">
            <span className={cn("size-1.5 rounded-full", g.connected ? "bg-success" : "bg-warning")} aria-hidden />
            {g.connected ? "SSE 已连接" : "连接中…"}
            <span className="ml-auto font-mono">{location.host}</span>
          </p>
        </div>
      </aside>

      <main className="ws-main">
        <header className="ws-head">
          <button type="button" onClick={() => setNav(true)} aria-label="会话列表" title="会话列表" className="ws-icon-btn ws-nav-btn flex-none">
            <Menu className="size-4" aria-hidden />
          </button>
          <button
            type="button"
            onClick={() => setSideOpen((o) => !o)}
            aria-pressed={sideOpen}
            aria-label={sideOpen ? "隐藏左侧栏（Alt+S）" : "显示左侧栏（Alt+S）"}
            title={sideOpen ? "隐藏左侧栏（Alt+S）" : "显示左侧栏（Alt+S）"}
            className="ws-icon-btn hidden flex-none md:inline-flex"
          >
            <PanelLeft className="size-4" aria-hidden />
          </button>
          <div className="min-w-0 flex-1">
            {page === "chat" && renaming && current ? (
              <RenameInput
                initial={current.title}
                onDone={(name) => {
                  setRenaming(false);
                  if (name !== undefined && name !== current.title) g.rename(name);
                }}
              />
            ) : (
              <h1 className="group flex min-w-0 items-center gap-1 text-sm font-semibold">
                <span className="truncate">{page === "settings" ? "设置" : current?.title || "新会话"}</span>
                {page === "chat" && current && (
                  <button type="button" onClick={() => setRenaming(true)} aria-label="重命名会话" title="重命名会话" className="ws-icon-btn size-6 flex-none p-0 opacity-0 group-hover:opacity-100 focus-visible:opacity-100">
                    <Pencil className="size-3" aria-hidden />
                  </button>
                )}
              </h1>
            )}
            {/* 以前这里还有一行"模型 · 思考强度"，和输入框里的模型按钮、思考按钮重复，去掉了（2026-11-15 设计检查）。 */}
          </div>
          {page === "settings" ? (
            // 设置页：右上角就能回到对话（以前只有页面最底部一个按钮）；右栏的按钮在这里没有意义，不显示。
            <button type="button" onClick={() => setPage("chat")} className="ws-icon-btn flex-none px-2.5">
              <ArrowLeft className="size-4" aria-hidden />
              返回对话
            </button>
          ) : (
            <div className="flex flex-none items-center gap-1">
              {view.running && (
                <div data-hub-component="beui:agent-progress" role="status" aria-live="polite" className="mr-1">
                  <AgentProgress label={progressLabel(view, now)} running elapsedSeconds={view.startedAt ? Math.max(0, (now - view.startedAt) / 1000) : 0} className="text-sm" />
                </div>
              )}
              <button
                type="button"
                onClick={() => openSettings("prompts")}
                aria-label="切换系统提示词"
                title={`当前系统提示词：${g.info.systemPrompt || "default"}（点击切换）`}
                className="ws-prompt-pill hidden items-center gap-1.5 rounded-full border border-border bg-muted/60 px-2.5 py-1 text-xs text-muted-foreground transition-colors hover:border-(--color-border-strong) hover:bg-muted hover:text-foreground sm:inline-flex"
              >
                <Sparkles className="size-3 text-primary" aria-hidden />
                <span className="max-w-[120px] truncate font-mono">{g.info.systemPrompt || "default"}</span>
              </button>
              {current && (
                <SessionMenu
                  items={[
                    { value: "rename", label: "重命名" },
                    { value: "archive", label: current.archived ? "取消存档" : "存档会话" },
                    { value: "clone", label: "克隆会话", disabled: !hasMessages || view.running },
                    { value: "export", label: "导出为 HTML", disabled: !hasMessages },
                    { value: "delete", label: g.deleting.has(current.id) ? "删除中" : "删除会话", disabled: view.running || g.deleting.has(current.id) },
                  ]}
                  onPick={(v) => {
                    if (v === "rename") setRenaming(true);
                    else if (v === "archive") void archiveOne(current.id, !current.archived);
                    else if (v === "clone") clone();
                    else if (v === "export") exportHTML();
                    else if (v === "delete" && window.confirm("确定要永久删除这个会话吗？")) void deleteOne(current.id);
                  }}
                />
              )}
              <button
                type="button"
                onClick={() => setPanel((p) => !p)}
                aria-pressed={panel}
                aria-label="右栏（Alt+B）"
                title="右栏：当前目录文件与活动（Alt+B）"
                className="ws-icon-btn"
              >
                <PanelRight className="size-4" aria-hidden />
              </button>
            </div>
          )}
        </header>

        {page === "settings" ? (
          <SettingsPage
            demo={g.info.demo}
            initialTab={settingsTab}
            onSaved={g.settingsChanged}
            onNotify={(text, kind) => showToast({ title: text, status: kind === "error" ? "error" : "success" })}
            onClose={() => setPage("chat")}
          />
        ) : (
          <div className="ws-stage" ref={stageRef}>
            <MessageScroller
              key={g.current}
              viewportRef={scrollerRef}
              smooth={!instantScroll}
              busy={view.running}
              label="对话"
              className="min-h-0 flex-1"
              // relative：让对话里绝对定位的元素（比如 file-diff 里给读屏用的 sr-only 文字）以滚动区域为参照、被它裁掉。
              // 不加的话它们以 body 为参照，停在长对话的末尾，把整个页面撑高，浏览器出现页面级滚动条，整页会偏移。
              viewportClassName="relative px-6 pt-6"
              // 输入栏浮在对话上面（ws-stage 里绝对定位），对话底部留出它的高度（--compose-h，下面量出来），
              // 最后一条消息才不会被盖住。留白加在内容上而不是视口上：内容变高，MessageScroller 的跟随才会照常滚到底。
              contentClassName="ws-thread-content min-h-full"
              data-hub-component="beui:message-scroller"
            >
              {view.before && (
                <div className="mx-auto mb-5 flex justify-center">
                  <button
                    type="button"
                    className="rounded-lg border border-border px-3 py-1.5 text-sm text-muted-foreground hover:bg-muted disabled:opacity-50"
                    disabled={g.loadingOlder}
                    onClick={loadOlder}
                  >
                    {g.loadingOlder ? "加载中…" : "加载更早消息"}
                  </button>
                </div>
              )}
              {/* 有历史的会话在首个历史页送达前先空着，避免欢迎页闪一下。 */}
              {view.lastEventId === 0 && (current?.title || (current?.lastEventId ?? 0) > 0) ? null : view.items.length === 0 && !view.running ? (
                <Welcome
                  cwd={g.info.cwd}
                  onPick={(text) => {
                    setDraft(text);
                    // 填进去之后把光标放到输入框里，直接按 Enter 就能发（PromptInput 不转发 ref，只好按位置找）。
                    requestAnimationFrame(() => document.querySelector<HTMLTextAreaElement>(".ws-compose textarea")?.focus());
                  }}
                />
              ) : (
                <Thread view={view} onDecide={decide} onBranch={branch} onFork={fork} onRestore={setDraft} onAbortRetry={() => g.abortRetry()}
                  onShowActivity={() => {
                    setPanelTab("activity");
                    setPanel(true);
                  }}
                />
              )}
            </MessageScroller>

            <div
              ref={composeRef}
              className="ws-compose"
              data-hub-component="beui:prompt-input"
              onDragOver={(e) => {
                if (e.dataTransfer.types.includes("Files")) e.preventDefault();
              }}
              onDrop={(e) => {
                if (!e.dataTransfer.files.length) return;
                e.preventDefault();
                addFiles(e.dataTransfer.files);
              }}
            >
              {(view.queue.steering.length > 0 || view.queue.followUp.length > 0) && (
                <ul className="mb-2 flex flex-wrap items-center gap-1.5" aria-label="等待送出的消息">
                  {view.queue.steering.map((t, i) => (
                    <li key={`s${i}`} className="ws-chip" title={t}>
                      <b>插话</b> {t}
                    </li>
                  ))}
                  {view.queue.followUp.map((t, i) => (
                    <li key={`f${i}`} className="ws-chip" title={t}>
                      <b>追加</b> {t}
                    </li>
                  ))}
                  <li>
                    <button
                      type="button"
                      title="撤回所有还没送出的插话和追加，文字放回输入框"
                      onClick={async () => {
                        const texts = await g.clearQueue();
                        if (texts.length) setDraft([draft, ...texts].filter((x) => x.trim()).join("\n"));
                      }}
                      className="text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
                    >
                      撤回
                    </button>
                  </li>
                </ul>
              )}
              <AttachmentStrip images={attachments} onRemove={(i) => setAttachments((list) => list.filter((_, j) => j !== i))} />
              <SlashMenu open={slashOpen} query={query ?? ""} total={g.commands.length} items={slashItems} active={slashActive} onPick={(c) => pickCommand(c.name)} onHover={setSlashActive} />
              <input
                ref={fileInput}
                type="file"
                accept="image/*"
                multiple
                hidden
                onChange={(e) => {
                  if (e.target.files) addFiles(e.target.files);
                  e.target.value = "";
                }}
              />
              {g.error && (
                <p role="alert" className="mb-2 flex items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-1.5 text-sm text-destructive">
                  <span className="min-w-0 break-words">{g.error}</span>
                  <button type="button" onClick={g.clearError} className="flex-none text-xs underline">
                    知道了
                  </button>
                </p>
              )}
              <PromptInput
                key={g.current}
                aria-label="消息"
                value={draft}
                onValueChange={setDraft}
                models={models}
                model={modelValue}
                onModelChange={(m) => {
                  if (m === OPEN_SETTINGS) return setPage("settings");
                  const opt = modelOptions.find((x) => x.value === m);
                  if (opt) g.selectModel({ provider: opt.provider, model: opt.model });
                }}
                actions={actions}
                onAction={onAction}
                onSubmit={(text) => send(text)}
                onPaste={(e) => {
                  const files = [...e.clipboardData.files].filter((f) => f.type.startsWith("image/"));
                  if (!files.length) return;
                  e.preventDefault();
                  addFiles(files);
                }}
                loading={view.running && !draft.trim() && !attachments.length}
                onStop={() => g.abort()}
                onKeyDown={onKeyDown}
                minRows={1}
                maxRows={10}
                placeholder={placeholder}
                // 工具行（2026-11-15 打磨）：左边是"往消息里加东西"（+ 菜单、图片），竖线后面是"这次用什么跑"
                // （思考强度、模型；运行中换成插话 / 追加）。按钮都画成有底色的小胶囊，一眼看得出能点；
                // 思考强度写中文档位并带图标，不再是"思考 high"这种中英混排。
                leadingAction={
                  <div className="ws-tools">
                    <button
                      type="button"
                      onClick={() => fileInput.current?.click()}
                      aria-label="附带图片"
                      title="附带图片（也可以直接粘贴或拖进来）"
                      className="ws-icon-btn size-8 rounded-full p-0"
                    >
                      <ImagePlus className="size-4" aria-hidden />
                    </button>
                    <span className="ws-tools-sep" aria-hidden />
                  {view.running ? (
                    <div role="group" aria-label="运行中发送的方式" className="flex flex-none whitespace-nowrap rounded-full bg-muted p-0.5 text-xs">
                      {(["steer", "followUp"] as const).map((m) => (
                        <button
                          key={m}
                          type="button"
                          aria-pressed={mode === m}
                          onClick={() => setMode(m)}
                          title={m === "steer" ? "这一轮的工具做完后交给模型（Enter）" : "agent 全部做完后再处理（Alt+Enter）"}
                          className={cn("rounded-full px-2.5 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring", mode === m ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground")}
                        >
                          {m === "steer" ? "插话" : "追加"}
                        </button>
                      ))}
                    </div>
                  ) : canThink && thinking ? (
                    <button type="button" onClick={cycleThinking} title={`思考强度：${THINKING_TEXT[thinking] ?? thinking}（${thinking}）。点一下换到下一档`} className="ws-pill">
                      <Brain className="size-3.5" aria-hidden />
                      思考 · {THINKING_TEXT[thinking] ?? thinking}
                    </button>
                  ) : g.info.demo && thinking ? (
                    <span className="ws-pill" data-static title="演示模式的思考强度是固定的">
                      <Brain className="size-3.5" aria-hidden />
                      思考 · {THINKING_TEXT[thinking] ?? thinking}
                    </span>
                  ) : null}
                    <button
                      type="button"
                      onClick={() => void toggleApprovalMode()}
                      aria-pressed={approvalMode === "turbo"}
                      aria-label={approvalMode === "turbo" ? "当前为 Turbo 模式，点击切回默认审批" : "当前为默认审批模式，点击切换 Turbo 模式"}
                      title={
                        approvalMode === "turbo"
                          ? "Turbo 模式：所有命令与工具自动允许，无需审批（点击切回默认）"
                          : "默认审批：白名单外命令运行前需要手动批准（点击切换 Turbo 模式）"
                      }
                      className={cn("ws-pill", approvalMode === "turbo" && "ws-pill-turbo")}
                    >
                      {approvalMode === "turbo" ? <Zap className="size-3.5" aria-hidden /> : <Shield className="size-3.5" aria-hidden />}
                      {approvalMode === "turbo" ? "Turbo" : "默认审批"}
                    </button>
                  </div>
                }
              />
              {/* 底部状态行：左侧快捷键提示，右侧实时上下文窗口与缓存命中率。 */}
              <div className="ws-compose-foot">
                <p className="ws-hint">
                  {view.running ? (
                    <>
                      <kbd>Enter</kbd> {mode === "steer" ? "插话" : "追加"}
                      <span aria-hidden>·</span>
                      <kbd>Alt+Enter</kbd> 追加
                      <span aria-hidden>·</span>
                      <kbd>Esc</kbd> 中断
                    </>
                  ) : (
                    <>
                      <kbd>Enter</kbd> 发送
                      <span aria-hidden>·</span>
                      <kbd>Shift+Enter</kbd> 换行
                      <span aria-hidden>·</span>
                      <kbd>/</kbd> 技能和模板
                    </>
                  )}
                </p>
                <ContextUsageStatus stats={g.sessionStats} />
              </div>
            </div>
          </div>
        )}
      </main>

      {/* 窄屏上右栏盖在对话上：点外面的遮罩关掉它（宽屏时 layout.css 把遮罩隐藏）。 */}
      {panel && page === "chat" && <div className="ws-backdrop" aria-hidden onClick={() => setPanel(false)} />}
      {panel && page === "chat" && (
        <aside className="ws-panel" aria-label="文件和活动" data-hub-component="beui:tabs">
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="调整右栏宽度"
            aria-valuenow={panelW}
            aria-valuemin={320}
            aria-valuemax={760}
            tabIndex={0}
            title="拖动调整右栏宽度，双击恢复默认"
            className="ws-panel-resize"
            onPointerDown={startResize}
            onDoubleClick={() => resizePanel(PANEL_W)}
            onKeyDown={(e) => {
              if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
                e.preventDefault();
                resizePanel(panelW + (e.key === "ArrowLeft" ? 24 : -24));
              }
            }}
          />
          <SidePanel
            view={view}
            cwd={g.info.cwd}
            now={now}
            tab={panelTab}
            onTab={setPanelTab}
            onClose={() => setPanel(false)}
            onJump={jumpTo}
            onPickFile={(filePath) => {
              const prefix = draft && !draft.endsWith(" ") && !draft.endsWith("\n") ? `${draft} ` : draft;
              setDraft(`${prefix}@${filePath} `);
              requestAnimationFrame(() => document.querySelector<HTMLTextAreaElement>(".ws-compose textarea")?.focus());
            }}
          />
        </aside>
      )}

      {/* 放在右上角、标题栏下面：放右下角时会盖住输入框的发送 / 停止按钮（窗口窄时更明显） */}
      <AnimatedToastStack toasts={toasts} onDismiss={dismissToast} position="top-right" placement="fixed" className="top-14" />
    </div>
    </CwdContext.Provider>
  );
}

/** 输入栏右下角的实时上下文窗口与缓存命中率状态条。 */
function ContextUsageStatus({ stats }: { stats?: SessionStats }) {
  if (!stats) return null;
  const ctx = stats.contextTokens;
  const win = stats.contextWindow;
  const pct = win > 0 ? Math.min(999, Math.round((ctx / win) * 100)) : 0;
  const threshold = win > 0 && stats.reserveTokens > 0 ? Math.max(0, win - stats.reserveTokens) : 0;
  const warn = win > 0 && ((threshold > 0 && ctx >= threshold * 0.85) || pct >= 80);
  const danger = win > 0 && ((threshold > 0 && ctx >= threshold) || pct >= 95);

  const u = stats.tokens;
  const prompt = u.input + u.cacheRead + u.cacheWrite;
  const hitRate = prompt > 0 ? ((u.cacheRead / prompt) * 100).toFixed(1) : undefined;

  const tip = [
    win > 0 ? `上下文：${ctx.toLocaleString("en-US")} / ${win.toLocaleString("en-US")} token（${pct}%）` : `上下文：${ctx.toLocaleString("en-US")} token`,
    threshold > 0 ? `自动压缩阈值：${threshold.toLocaleString("en-US")}（预留 ${stats.reserveTokens.toLocaleString("en-US")}）` : "",
    prompt > 0
      ? `缓存命中：${hitRate}%（读缓存 ${u.cacheRead.toLocaleString("en-US")} / 总输入 ${prompt.toLocaleString("en-US")}，写缓存 ${u.cacheWrite.toLocaleString("en-US")}，输出 ${u.output.toLocaleString("en-US")}）`
      : "缓存命中：暂无请求数据",
  ]
    .filter(Boolean)
    .join("\n");

  return (
    <div className="ws-ctx-meter" title={tip} aria-label="上下文窗口与缓存命中率">
      <span className={cn(danger ? "text-destructive" : warn ? "text-warning" : undefined)}>
        上下文 {fmtTokens(ctx)}
        {win > 0 ? ` / ${fmtTokens(win)} (${pct}%)` : ""}
      </span>
      <span className="ws-ctx-sep" aria-hidden>
        ·
      </span>
      <span>缓存 {hitRate !== undefined ? `${hitRate}%` : "—"}</span>
    </div>
  );
}

/** 左栏的行菜单（AISidebar 的 renderMenu）。 */
function SidebarMenu({
  item,
  session,
  deleting,
  close,
  onNew,
  onCopied,
  onRename,
  onClone,
  onExport,
  onArchive,
  onDelete,
}: {
  item: SidebarResource;
  session?: SessionInfo;
  deleting: boolean;
  close: () => void;
  onNew: () => void;
  onCopied: () => void;
  onRename: (id: string) => void;
  onClone: (id: string) => void;
  onExport: (id: string) => void;
  onArchive: (id: string, archived: boolean) => void;
  onDelete: (id: string) => void;
}) {
  const [confirmDelete, setConfirmDelete] = useState(false);
  const run = (f: () => void) => () => {
    close();
    f();
  };
  const cls = "flex w-full items-center rounded-lg px-2.5 py-1.5 text-left text-sm outline-none hover:bg-muted focus-visible:bg-muted disabled:pointer-events-none disabled:opacity-45";
  if (item.id.startsWith("s:")) {
    const id = item.id.slice(2);
    const archived = !!session?.archived;
    const running = !!session?.running;
    return (
      <>
        <button type="button" className={cls} onClick={run(() => onRename(id))}>
          重命名
        </button>
        <button type="button" className={cls} onClick={run(() => onArchive(id, !archived))}>
          {archived ? "取消存档" : "存档"}
        </button>
        <button type="button" className={cls} onClick={run(() => onClone(id))}>
          克隆会话
        </button>
        <button type="button" className={cls} onClick={run(() => onExport(id))}>
          导出为 HTML
        </button>
        <button type="button" className={cls} onClick={run(() => navigator.clipboard?.writeText(id).then(onCopied))}>
          复制会话 ID
        </button>
        <button
          type="button"
          disabled={running || deleting}
          className={cn(cls, confirmDelete ? "bg-destructive text-white hover:bg-destructive/90" : "text-destructive hover:bg-destructive/10")}
          onClick={() => {
            if (!confirmDelete) {
              setConfirmDelete(true);
              return;
            }
            close();
            onDelete(id);
          }}
        >
          {deleting ? "删除中" : confirmDelete ? "确认删除" : "删除会话"}
        </button>
      </>
    );
  }
  return (
    <button type="button" className={cls} onClick={run(onNew)}>
      新会话
    </button>
  );
}

// 欢迎页的示例：点一下填进输入框（不直接发出去，可以先改）。
const EXAMPLES: { icon: ReactNode; text: string }[] = [
  { icon: <FolderTree className="size-4" aria-hidden />, text: "看看这个项目的结构，用几句话介绍它" },
  { icon: <FlaskConical className="size-4" aria-hidden />, text: "运行测试；有失败的话，找出原因" },
  { icon: <FileText className="size-4" aria-hidden />, text: "检查 README 里有没有和代码对不上的地方" },
];

function Welcome({ cwd, onPick }: { cwd?: string; onPick: (text: string) => void }) {
  return (
    <div className="mx-auto flex min-h-full max-w-[560px] flex-col justify-center gap-6 py-10">
      <div className="flex flex-col gap-3">
        <span className="inline-flex size-10 items-center justify-center rounded-xl bg-primary text-lg font-semibold text-primary-foreground" aria-hidden>
          π
        </span>
        <h2 className="text-2xl font-semibold tracking-tight">让 goPi 做点什么</h2>
        <p className="text-sm leading-relaxed text-muted-foreground">
          它可以读文件、改代码、运行命令。会改动东西的工具（write、edit、bash）运行前会在对话里问你；右栏可以浏览当前目录文件并查看每次运行的执行步骤。
        </p>
      </div>
      <ul className="flex flex-col gap-2" aria-label="试试这些">
        {EXAMPLES.map((e) => (
          <li key={e.text}>
            <button
              type="button"
              onClick={() => onPick(e.text)}
              className="group flex w-full items-center gap-3 rounded-xl border border-border px-3.5 py-2.5 text-left text-sm text-foreground/85 outline-none transition-colors hover:border-(--color-border-strong) hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring"
            >
              <span className="text-muted-foreground group-hover:text-foreground">{e.icon}</span>
              <span className="min-w-0 flex-1">{e.text}</span>
              <CornerDownLeft className="size-3.5 text-muted-foreground/0 transition-colors group-hover:text-muted-foreground" aria-hidden />
            </button>
          </li>
        ))}
      </ul>
      {/* 模型不再列在这里：输入框里的模型按钮就在下面，同一件事不说三遍。 */}
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs text-muted-foreground">
        <dt>工作目录</dt>
        <dd className="truncate font-mono text-foreground/80" title={cwd}>
          {cwd || "…"}
        </dd>
      </dl>
    </div>
  );
}

/** 标题栏里的改名输入框：Enter 或失去焦点时保存，Esc 放弃。空名字清除名字。只回报一次（Enter 之后输入框消失还会触发一次 blur）。 */
function RenameInput({ initial, onDone }: { initial: string; onDone: (name?: string) => void }) {
  const [value, setValue] = useState(initial);
  const done = useRef(false);
  const finish = (name?: string) => {
    if (done.current) return;
    done.current = true;
    onDone(name);
  };
  return (
    <input
      autoFocus
      aria-label="会话名字"
      value={value}
      maxLength={120}
      onChange={(e) => setValue(e.target.value)}
      onFocus={(e) => e.target.select()}
      onBlur={() => finish(value.trim())}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing) return;
        if (e.key === "Enter") finish(value.trim());
        else if (e.key === "Escape") finish(undefined);
      }}
      className="h-7 w-full max-w-sm rounded-md border border-border bg-background px-2 text-sm font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring"
    />
  );
}

/** token 数的简写：12345 → 12.3k。 */
function fmtTokens(n: number) {
  return n >= 1000 ? `${(n / 1000).toFixed(n >= 100000 ? 0 : 1)}k` : String(n);
}

/** 会话列表里的时间：今天的只显示时刻，更早的显示日期。 */
function when(ms: number) {
  const d = new Date(ms);
  const today = new Date();
  return d.toDateString() === today.toDateString()
    ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : `${d.toLocaleDateString([], { month: "numeric", day: "numeric" })} ${d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`;
}

function baseName(p?: string) {
  if (!p) return "goPi";
  const parts = p.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] ?? p;
}
