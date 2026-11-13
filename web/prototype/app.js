// goPi Web UI 原型：界面 = 对事件流的归约（reduce）。
// 每个 SSE 事件进来 → handle(event) → 只追加或就地更新 DOM，绝不改写已经发生过的记录
// （借鉴 ui-hub 反例 activity-must-be-append-only）。
import {
  MockAgent, DEMO_PROMPT, MODELS, THINKING_LEVELS, THINKING_OFF, normalizeThinking, COMPACTION, RECENT_WORKSPACES, SESSIONS_BY_WORKSPACE,
  listDirectory, workspaceInfo, parentPath,
} from "./mock-agent.js";

const $ = (id) => document.getElementById(id);
const app = $("app"), thread = $("thread"), inner = $("threadInner"), jump = $("jump");
const promptEl = $("prompt"), sendBtn = $("send"), hint = $("hint"), queueEl = $("queue");
const progress = $("progress"), progressVerb = $("progressVerb"), progressTurn = $("progressTurn"), progressElapsed = $("progressElapsed");

const TOOL_VERB = { read: "读取文件", write: "写入文件", edit: "编辑文件", bash: "运行命令" };
const TOOL_RISK = { edit: "会修改工作区中的文件", write: "会在工作区中创建或覆盖文件", bash: "会在工作区目录中执行 shell 命令" };

// ---------- 偏好（只是每个浏览者自己的便利设置，读写失败也不影响使用） ----------
const prefs = (() => {
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem("gopi.prefs") ?? "{}"); } catch {}
  return {
    modelId: saved.modelId ?? MODELS[0].id,
    thinkingLevel: normalizeThinking(saved.thinkingLevel), // 旧版本存过 minimal / max 等档位，统一回落到“中”
    theme: saved.theme ?? "auto",
    save() { try { localStorage.setItem("gopi.prefs", JSON.stringify({ modelId: this.modelId, thinkingLevel: this.thinkingLevel, theme: this.theme })); } catch {} },
  };
})();

// ---------- 工具函数 ----------
function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k === "class") node.className = v;
    else if (k === "text") node.textContent = v;
    else if (k === "html") node.innerHTML = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children) if (c != null && c !== false) node.append(c);
  return node;
}
// 图标：引用 index.html 里的 <symbol>
function icon(name, cls = "") {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("class", `ic ${cls}`.trim());
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
  use.setAttribute("href", `#i-${name}`);
  svg.append(use);
  return svg;
}
const TOOL_ICON = { read: "eye", edit: "pencil", write: "file-plus", bash: "terminal" };
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
const inline = (s) => esc(s).replace(/`([^`]+)`/g, "<code>$1</code>").replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
// 极简 Markdown：标题、段落、无序列表、行内代码。真实实现可以换成 marked。
function markdown(src) {
  return src.split(/\n{2,}/).map((block) => {
    const lines = block.split("\n");
    if (/^#{1,3} /.test(lines[0]) && lines.length === 1) return `<h3>${inline(lines[0].replace(/^#+ /, ""))}</h3>`;
    if (/^#{1,3} /.test(lines[0])) return `<h3>${inline(lines[0].replace(/^#+ /, ""))}</h3>` + markdown(lines.slice(1).join("\n"));
    if (lines.every((l) => /^\s*[-*] /.test(l))) return `<ul>${lines.map((l) => `<li>${inline(l.replace(/^\s*[-*] /, ""))}</li>`).join("")}</ul>`;
    return `<p>${lines.map(inline).join("<br>")}</p>`;
  }).join("");
}
const fmtTime = (s) => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
const fmtMs = (ms) => (ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`);
const fmtTok = (n) => n.toLocaleString("en-US");
const fmtK = (n) => (n >= 1000 ? `${(n / 1000).toFixed(n >= 100_000 ? 0 : 1)}k` : String(n));
const modelById = (id) => MODELS.find((m) => m.id === id) ?? MODELS[0];
const levelById = (id) => (id === "off" ? THINKING_OFF : THINKING_LEVELS.find((l) => l.id === id) ?? THINKING_LEVELS[1]);
const summarizeArgs = (name, args = {}) => (name === "bash" ? args.command ?? "" : args.path ?? Object.values(args)[0] ?? "");
let toastTimer = 0;
function toast(text) {
  const t = $("toast"); t.textContent = text; t.hidden = false;
  clearTimeout(toastTimer); toastTimer = setTimeout(() => { t.hidden = true; }, 2600);
}

// ---------- 跟随模式（借鉴 beui:message-scroller：距底部 56px 内视为跟随） ----------
const FOLLOW_THRESHOLD = 56;
let following = true;
thread.addEventListener("scroll", () => {
  following = thread.scrollHeight - thread.scrollTop - thread.clientHeight <= FOLLOW_THRESHOLD;
  jump.hidden = following;
}, { passive: true });
function afterRender() {
  if (following) thread.scrollTop = thread.scrollHeight;
  else jump.hidden = false;
}
jump.addEventListener("click", () => { following = true; thread.scrollTop = thread.scrollHeight; jump.hidden = true; });

// ---------- 会话级状态 ----------
const S = {
  cwd: null, workspace: null, sessionId: null, resumed: false,
  running: false, compacting: false, startedAt: 0, timer: 0, turn: 0,
  modelId: prefs.modelId, thinking: prefs.thinkingLevel,
  context: null, hasConversation: false, touched: new Map(),
};
let group = null, current = null;
const toolCards = new Map();
const pendingQueue = [];

// ---------- 进度指示（只绑定真实生命周期：agent_start/end、compaction_start/end） ----------
function setProgress(verb, { waiting = false } = {}) { progressVerb.textContent = verb; progress.classList.toggle("waiting", waiting); }
function startTimer(verb) {
  S.startedAt = performance.now(); progress.hidden = false; setProgress(verb);
  progressElapsed.textContent = "0:00"; progressTurn.textContent = "";
  clearInterval(S.timer);
  S.timer = setInterval(() => { progressElapsed.textContent = fmtTime((performance.now() - S.startedAt) / 1000); }, 250);
}
function stopTimer() { clearInterval(S.timer); progress.hidden = true; }

// ---------- 起始页与时间线分隔 ----------
function renderWelcome(ev) {
  const ws = S.workspace;
  const model = modelById(S.modelId);
  if (ev.resumed) {
    inner.append(el("div", { class: "history-card" },
      icon("history"),
      el("span", {}, "已恢复会话 · ", el("strong", { text: `更早的 ${ev.earlierMessages} 条消息` }), ` · 约 ${fmtK(ev.earlierTokens)} tokens`),
      el("span", { class: "spacer" }),
      el("span", { class: "muted-s", text: "原型中不展开" })));
  }
  const suggestions = [
    { icon: "play", k: "演示场景", text: DEMO_PROMPT, primary: true },
    { icon: "book", k: "阅读", text: "解释一下这个仓库的目录结构" },
    { icon: "search", k: "查找", text: "列出所有标记了 TODO(学习) 的包" },
  ];
  const facts = [
    ["folder", "目录", ws.cwd],
    ["branch", "分支", ws.branch ?? "不是 git 仓库"],
    ["file-text", "上下文文件", ws.contextFiles.map((f) => f.path.split("\\").slice(-2).join("\\")).join("、") || "无"],
    ["cpu", "模型", `${model.label} · 思考 ${levelById(effectiveThinking()).label}`],
  ];
  inner.append(el("section", { class: "welcome", id: "welcome", "aria-label": "开始" },
    el("h2", { text: ev.resumed ? "继续这个会话" : `在 ${ws.name} 中开始` }),
    el("p", { text: ev.resumed
      ? "更早的消息仍然在上下文里，可以直接接着聊，也可以运行下面的演示场景。"
      : "goPi 会以这个目录作为工作区：工具在这里读写文件、执行命令，并把上下文文件加进 system prompt。" }),
    ev.resumed ? null : el("dl", { class: "ws-card" }, ...facts.flatMap(([ic, k, v]) => [el("dt", {}, icon(ic), k), el("dd", { text: v })])),
    el("div", { class: "suggestions" }, ...suggestions.map((s) =>
      el("button", { class: `suggestion ${s.primary ? "primary-s" : ""}`, type: "button", onclick: () => { promptEl.value = s.text; submit(); } },
        el("span", { class: "s-ic" }, icon(s.icon)),
        el("span", { class: "s-txt" }, el("span", { class: "k", text: s.k }), el("span", { text: s.text })),
        icon("arrow-up", "s-go"))))));
}
function divider(content) {
  if (!S.hasConversation) return;
  inner.append(el("div", { class: "divider", role: "note" }, ...content));
  group = null;
}

// ---------- 对话渲染 ----------
function addUser(message) {
  $("welcome")?.remove();
  S.hasConversation = true;
  const text = typeof message.content === "string" ? message.content : message.content.map((c) => c.text ?? "").join("");
  const qi = pendingQueue.findIndex((q) => q.text === text);
  let tag = null;
  if (qi >= 0) { tag = pendingQueue[qi].kind === "steer" ? "插话" : "追加"; pendingQueue.splice(qi, 1); renderQueue(); }
  inner.append(el("div", { class: "msg-user" }, tag ? el("span", { class: "tag", text: tag }) : null, text));
  group = null;
}
function ensureGroup(modelId = S.modelId) {
  if (group) return group;
  group = el("article", { class: "turn", "aria-label": "goPi 的回复" },
    el("div", { class: "turn-head" }, el("span", { class: "avatar", "aria-hidden": "true" }, "π"), el("span", { text: "goPi" }), el("span", { text: `· ${modelById(modelId).label}` })));
  inner.append(group);
  return group;
}
function startAssistant(message) { ensureGroup(message.model); current = { message, blocks: new Map() }; }

function onAssistantEvent(ev) {
  if (!current) return;
  const g = ensureGroup();
  const i = ev.contentIndex;
  switch (ev.type) {
    case "thinking_start": {
      const summary = el("summary", {}, icon("chevron-right", "tw"), el("span", { class: "shimmer", text: "思考中…" }));
      const body = el("div", { class: "body" });
      const node = el("details", { class: "thinking", open: true }, summary, body);
      g.append(node);
      current.blocks.set(i, { node, body, summary, text: "", t0: performance.now() });
      setProgress("思考中");
      break;
    }
    case "thinking_delta": { const b = current.blocks.get(i); b.text += ev.delta; b.body.textContent = b.text; break; }
    case "thinking_end": {
      const b = current.blocks.get(i);
      b.summary.replaceChildren(icon("chevron-right", "tw"), `思考了 ${Math.max(1, Math.round((performance.now() - b.t0) / 1000))} 秒`, el("span", { class: "lvl", text: `档位 ${levelById(current.message.thinkingLevel).label}` }));
      b.node.open = false; // 推理是次要信息：结束后收起，答案保持稳定
      break;
    }
    case "text_start": {
      const node = el("div", { class: "text-block caret" });
      g.append(node);
      current.blocks.set(i, { node, text: "" });
      setProgress("回复中");
      break;
    }
    case "text_delta": { const b = current.blocks.get(i); b.text += ev.delta; b.node.innerHTML = markdown(b.text); break; }
    case "text_end": { const b = current.blocks.get(i); b.node.classList.remove("caret"); b.node.innerHTML = markdown(ev.content); break; }
    case "toolcall_start": {
      const card = createToolCard(ev.id, ev.name);
      g.append(card.node);
      current.blocks.set(i, { card, raw: "" });
      setProgress(`准备调用 ${ev.name}`);
      break;
    }
    case "toolcall_delta": { const b = current.blocks.get(i); b.raw += ev.delta; b.card.args.textContent = b.raw; break; }
    case "toolcall_end": {
      const b = current.blocks.get(i);
      const { id, name, arguments: args } = ev.toolCall;
      b.card.args.textContent = JSON.stringify(args, null, 2);
      b.card.target.textContent = summarizeArgs(name, args);
      b.card.target.title = summarizeArgs(name, args);
      b.card.args_ = args;
      setToolStatus(id, "queued");
      break;
    }
  }
}

function endAssistant(message) {
  for (const b of current?.blocks.values() ?? []) b.node?.classList.remove("caret");
  if (message.stopReason === "aborted" || message.stopReason === "error") {
    ensureGroup().append(el("div", { class: `stop-note ${message.stopReason}` },
      el("strong", { text: message.stopReason === "aborted" ? "已中断" : "出错" }), el("span", { text: message.errorMessage ?? "" })));
  }
  if (message.stopReason === "stop") {
    const text = message.content.filter((c) => c.type === "text").map((c) => c.text).join("\n\n");
    const copy = el("button", { class: "icon-btn", type: "button", "aria-label": "复制回复" }, icon("copy"), "复制");
    copy.addEventListener("click", async () => { try { await navigator.clipboard.writeText(text); toast("已复制回复"); } catch { toast("浏览器不允许复制"); } });
    const secs = S.startedAt ? Math.round((performance.now() - S.startedAt) / 1000) : 0;
    ensureGroup().append(el("div", { class: "turn-foot" }, copy,
      el("span", { class: "sep", text: "·" }), el("span", { text: modelById(message.model).label }),
      el("span", { class: "sep", text: "·" }), el("span", { text: `思考 ${levelById(message.thinkingLevel).label}` }),
      el("span", { class: "sep", text: "·" }), el("span", { text: `用时 ${secs}s` })));
  }
  addUsage(message);
  current = null;
}

// ---------- 工具卡片（借鉴 beui:tool-result：运行时展开，成功后收起，失败保持展开） ----------
const iconSvg = icon;
function createToolCard(id, name) {
  const icon = el("span", { class: "status-icon running", "aria-hidden": "true" });
  const target = el("span", { class: "tool-target" });
  const meta = el("span", { class: "tool-meta" });
  const appr = el("span", { class: "appr-chip", hidden: true });
  const status = el("span", { class: "sr-only", text: "准备中" });
  const head = el("button", { class: "tool-head", type: "button", "aria-expanded": "true" }, icon,
    el("span", { class: "tool-name" }, iconSvg(TOOL_ICON[name] ?? "terminal"), name), target, appr, meta, status, iconSvg("chevron-right", "chev"));
  const args = el("pre", { class: "args" });
  const output = el("div", { class: "tool-output" });
  const body = el("div", { class: "tool-body" }, args, output);
  const node = el("section", { class: "tool", "data-open": "true", "data-status": "running", "aria-label": `工具 ${name}` }, head, body);
  head.addEventListener("click", () => setOpen(card, node.dataset.open !== "true"));
  const card = { id, name, node, head, icon, target, meta, appr, status, args, output };
  toolCards.set(id, card);
  return card;
}
function setOpen(card, open) { card.node.dataset.open = String(open); card.head.setAttribute("aria-expanded", String(open)); }
function setToolStatus(id, s) {
  const card = toolCards.get(id); if (!card) return;
  const map = { queued: ["running", "排队中"], waiting: ["waiting", "等待审批"], running: ["running", "运行中"], success: ["success", "完成"], error: ["error", "失败"], cancelled: ["cancelled", "已取消"] };
  const [cls, label] = map[s];
  card.icon.className = `status-icon ${cls}`;
  const glyph = { success: "check", error: "x", waiting: "alert" }[cls];
  card.icon.replaceChildren(...(glyph ? [iconSvg(glyph)] : cls === "cancelled" ? [el("i")] : []));
  card.status.textContent = label;
  card.node.dataset.status = cls;
}
function renderToolOutput(card, result) {
  const d = result.details ?? {};
  const text = (result.content ?? []).map((c) => c.text ?? "").join("");
  card.output.replaceChildren();
  if (d.kind === "diff") {
    const view = el("div", { class: "codeview diff" });
    for (const h of d.hunks) {
      view.append(el("div", { class: "hunk", text: h.header }));
      for (const [sign, line] of h.lines) view.append(el("div", { class: `ln ${sign === "+" ? "add" : sign === "-" ? "del" : ""}` }, el("span", { text: sign === " " ? "" : sign }), el("span", { text: line })));
    }
    card.output.append(view);
    card.meta.innerHTML = `<span class="add">+${d.additions}</span> <span class="del">−${d.deletions}</span>`;
  } else if (d.kind === "read") {
    const view = el("div", { class: "codeview" });
    d.lines.forEach((line, n) => view.append(el("div", { class: "ln" }, el("span", { text: String(n + 1) }), el("span", { text: line }))));
    card.output.append(view);
    card.meta.textContent = `${d.lines.length} 行`;
  } else {
    const term = el("pre", { class: "term" });
    term.textContent = text.replace(/\n?\(exit code \d+\)$/, "");
    if (d.exitCode !== undefined) term.append(el("span", { class: `exit ${d.exitCode ? "bad" : ""}`, text: `\nexit ${d.exitCode}` }));
    card.output.append(term);
    card.meta.textContent = d.denied ? "已拒绝" : d.aborted ? "已中断" : d.exitCode !== undefined ? `exit ${d.exitCode}` : "";
  }
}

// ---------- 审批（借鉴 beui:tool-approval），挂在工具卡片内部，不嵌套第二张卡片 ----------
const approvals = new Map();
function showApproval(ev) {
  const card = toolCards.get(ev.toolCallId);
  setToolStatus(ev.toolCallId, "waiting");
  setOpen(card, true);
  setProgress("等待你的审批", { waiting: true });
  const badge = el("span", { class: "badge", text: "待审批" });
  const decide = (decision) => agent.approve(ev.toolCallId, decision);
  const once = el("button", { class: "btn primary", type: "button", onclick: () => decide("once") }, "允许一次", el("kbd", { text: "Enter" }));
  const always = el("button", { class: "btn", type: "button", onclick: () => decide("always") }, `本会话总是允许 ${ev.toolName}`);
  const deny = el("button", { class: "btn ghost", type: "button", onclick: () => decide("deny") }, "拒绝", el("kbd", { text: "Esc" }));
  const node = el("div", { class: "approval", role: "group", "aria-label": `是否允许运行 ${ev.toolName}`, "data-state": "pending" },
    el("div", { class: "approval-title" }, el("span", { text: `允许运行 ${ev.toolName}？` }), badge, el("span", { class: "approval-why", text: TOOL_RISK[ev.toolName] ?? "" })),
    el("div", { class: "approval-actions" }, once, always, deny));
  node.addEventListener("keydown", (e) => { if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); decide("deny"); } });
  card.node.append(node);
  approvals.set(ev.toolCallId, { node, badge, title: node.querySelector(".approval-title span") });
  once.focus({ preventScroll: true });
}
// 决定之后，审批面板收起，结果折进卡片标题行的一个小标记里（时间线保持紧凑，记录仍在事件流中）
function resolveApproval(ev) {
  const a = approvals.get(ev.toolCallId); if (!a) return;
  const card = toolCards.get(ev.toolCallId);
  const hadFocus = a.node.contains(document.activeElement);
  a.node.remove();
  approvals.delete(ev.toolCallId);
  if (card && (ev.decision === "once" || ev.decision === "always")) {
    card.appr.hidden = false;
    card.appr.replaceChildren(iconSvg("shield"), ev.decision === "always" ? "总是允许" : "已允许");
    card.appr.title = ev.decision === "always" ? `审批：本会话总是允许 ${card.name}` : "审批：已允许一次";
  }
  if (hadFocus) promptEl.focus({ preventScroll: true });
  if (S.running) setProgress("继续执行");
}

// ---------- 事件分发：这里就是“界面 = reduce(事件)” ----------
function handle({ id, at, event }) {
  logEvent(id, at, event);
  switch (event.type) {
    case "session_loaded": onSessionLoaded(event); break;
    case "agent_start": S.running = true; S.turn = 0; startTimer("思考中"); updateComposer(); break;
    case "turn_start": S.turn += 1; progressTurn.textContent = `第 ${S.turn} 轮`; break;
    case "message_start":
      if (event.message.role === "user") addUser(event.message);
      else if (event.message.role === "assistant") startAssistant(event.message);
      break; // toolResult 消息由工具卡片表达，这里不重复渲染
    case "message_update": onAssistantEvent(event.assistantMessageEvent); break;
    case "message_end": if (event.message.role === "assistant") endAssistant(event.message); break;
    case "tool_approval_request": showApproval(event); break;
    case "tool_approval_resolved": resolveApproval(event); break;
    case "tool_execution_start": setToolStatus(event.toolCallId, "running"); setProgress(TOOL_VERB[event.toolName] ?? `运行 ${event.toolName}`); break;
    case "tool_execution_update": {
      const card = toolCards.get(event.toolCallId);
      let term = card.output.querySelector(".term");
      if (!term) { term = el("pre", { class: "term" }); card.output.replaceChildren(term); }
      term.textContent = event.partialResult.content.map((c) => c.text).join("");
      break;
    }
    case "tool_execution_end": {
      const card = toolCards.get(event.toolCallId);
      if (!card) break;
      const d = event.result.details ?? {};
      setToolStatus(event.toolCallId, d.denied || d.aborted ? "cancelled" : event.isError ? "error" : "success");
      renderToolOutput(card, event.result);
      if (event.durationMs != null) card.meta.append(el("span", { text: ` · ${fmtMs(event.durationMs)}` }));
      if (!event.isError) { setOpen(card, false); touchFile(event.toolName, card.args_); }
      break;
    }
    case "model_change":
      S.modelId = event.modelId; renderModelButton();
      divider([el("span", {}, "切换模型 ", el("b", { text: modelById(event.modelId).label }))]);
      renderThinkingButton();
      break;
    case "thinking_level_change":
      divider([el("span", {}, "思考强度 ", levelById(event.previous).label, " → ", el("b", { text: levelById(event.thinkingLevel).label }), event.clamped ? "（模型不支持推理）" : "")]);
      renderThinkingButton(event.thinkingLevel);
      break;
    case "compaction_start": S.compacting = true; startTimer(event.reason === "threshold" ? "自动压缩上下文" : "压缩上下文"); updateComposer(); break;
    case "compaction_end": {
      S.compacting = false; stopTimer(); updateComposer();
      S.hasConversation = true; $("welcome")?.remove();
      inner.append(el("details", { class: "compaction" },
        el("summary", {}, icon("layers"), el("strong", { text: "已压缩上下文" }),
          el("span", { class: "muted-s", text: `${fmtK(event.tokensBefore)} → 约 ${fmtK(event.estimatedAfter)} tokens · ${event.reason === "threshold" ? "自动" : "手动"}` }),
          el("span", { class: "spacer" }), el("span", { class: "muted-s", text: "摘要" }), icon("chevron-right", "tw")),
        el("div", { class: "body", html: markdown(event.summary) })));
      group = null;
      break;
    }
    case "context_usage": S.context = event; renderContextMeter(); break;
    case "request_sent": addRequest(event); break;
    case "agent_end": {
      S.running = false; stopTimer(); updateComposer();
      if (pendingQueue.length) { // 中断时，仍在排队的消息退回输入框（pi 的行为）
        promptEl.value = [promptEl.value, ...pendingQueue.map((q) => q.text)].filter(Boolean).join("\n");
        pendingQueue.length = 0; renderQueue(); autosize();
      }
      break;
    }
  }
  if (popover.kind === "context" && /^(context_usage|agent_|compaction_)/.test(event.type)) popover.refresh();
  afterRender();
}

// ---------- 输入区（借鉴 beui:prompt-input：发送/停止同位切换） ----------
const keys = (...parts) => parts.flatMap(([k, t], i) => [i ? el("span", { class: "dot-sep", text: "·" }) : null, el("kbd", { text: k }), ` ${t}`]).filter(Boolean);
function updateComposer() {
  const hasText = promptEl.value.trim().length > 0;
  const mode = S.running && !hasText ? "stop" : "send";
  if (sendBtn.dataset.mode !== mode || !sendBtn.firstChild) { sendBtn.dataset.mode = mode; sendBtn.replaceChildren(icon(mode === "stop" ? "stop" : "arrow-up")); }
  if (mode === "stop") { sendBtn.setAttribute("aria-label", "停止（Esc）"); sendBtn.disabled = false; }
  else { sendBtn.setAttribute("aria-label", S.running ? "插话" : "发送"); sendBtn.disabled = !hasText || S.compacting; }
  hint.replaceChildren(...(S.compacting ? ["正在压缩上下文…"]
    : S.running ? keys(["Enter", "插话"], ["Alt+Enter", "完成后追加"], ["Esc", "停止"])
    : keys(["Enter", "发送"], ["Shift+Enter", "换行"], ["Shift+Tab", "思考强度"])));
  promptEl.placeholder = S.running ? "运行中也可以继续输入…" : `让 goPi 在 ${S.workspace?.name ?? "工作区"} 里做点什么…`;
}
function autosize() { promptEl.style.height = "auto"; promptEl.style.height = `${Math.min(promptEl.scrollHeight, 220)}px`; updateComposer(); }
function renderQueue() {
  queueEl.replaceChildren(...pendingQueue.map((q, i) =>
    el("span", { class: "chip" }, el("b", { text: q.kind === "steer" ? "插话" : "追加" }), el("span", { text: q.text }),
      el("button", { type: "button", "aria-label": `撤回：${q.text}`, title: "撤回", onclick: () => {
        agent.removeQueued(q.kind, pendingQueue.filter((x, j) => x.kind === q.kind && j < i).length);
        pendingQueue.splice(i, 1); renderQueue();
      } }, icon("x")))));
}
function submit(kind = "steer") {
  const text = promptEl.value.trim();
  if (!text) { if (S.running) agent.abort(); return; }
  if (S.compacting) return;
  promptEl.value = ""; autosize();
  if (S.running) {
    pendingQueue.push({ kind, text });
    kind === "steer" ? agent.steer(text) : agent.followUp(text);
    renderQueue();
  } else {
    following = true;
    agent.prompt(text);
  }
}
$("composer").addEventListener("submit", (e) => { e.preventDefault(); submit(); });
promptEl.addEventListener("input", autosize);
promptEl.addEventListener("keydown", (e) => {
  if (e.isComposing) return; // 中文输入法组字时不要发送
  if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); submit(e.altKey ? "followUp" : "steer"); }
  else if (e.key === "Escape" && S.running) { e.preventDefault(); agent.abort(); }
  else if (e.key === "Tab" && e.shiftKey) { e.preventDefault(); cycleThinking(); } // pi 的 app.thinking.cycle
});

// ---------- 模型（自绘按钮 + 浮层，和思考强度、上下文保持同一种交互） ----------
function renderModelButton() {
  const m = modelById(S.modelId);
  $("modelLabel").textContent = m.label;
  $("modelBtn").setAttribute("aria-label", `模型：${m.label}，切换模型`);
}
function selectModel(id) { prefs.modelId = id; prefs.save(); agent.setModel(id); }
$("modelBtn").addEventListener("click", (e) => openPopover(e.currentTarget, "model", buildModelPop));
function buildModelPop() {
  return el("div", {},
    el("div", { class: "pop-head" }, el("h3", { text: "模型" }), el("span", { class: "sub", text: "从下一次请求开始生效" })),
    el("div", { class: "menu", role: "menu", "aria-label": "模型" }, ...MODELS.map((m) =>
      el("button", { class: "menu-item", type: "button", role: "menuitemradio", "aria-checked": String(m.id === S.modelId), onclick: () => { selectModel(m.id); closePopover(true); } },
        el("span", { class: "check" }, m.id === S.modelId ? icon("check") : null),
        el("span", { class: "main-t" }, el("span", { text: m.label }), el("span", { text: `${m.provider} · ${m.id}` })),
        el("span", { class: "tags" },
          el("span", { class: "tag", text: `${fmtK(m.contextWindow)} 窗口` }),
          m.reasoning ? el("span", { class: "tag ok", text: "推理" }) : el("span", { class: "tag", text: "无推理" }))))),
    el("div", { class: "pop-foot", text: "切换会作为 model_change 记进会话。上下文百分比按新模型的窗口重新计算。" }));
}

// ---------- 思考强度（低 / 中 / 高 / 超高；不支持推理的模型固定为关闭） ----------
const effectiveThinking = () => (modelById(S.modelId).reasoning ? S.thinking : "off");
function renderThinkingButton(level) {
  if (level && level !== "off" && modelById(S.modelId).reasoning) S.thinking = level;
  const eff = effectiveThinking();
  $("thinkingLabel").textContent = `思考 ${levelById(eff).label}`;
  $("thinkingBtn").classList.toggle("off", eff === "off");
  $("thinkingBtn").setAttribute("aria-label", `思考强度：${levelById(eff).label}`);
}
function setThinking(level) {
  if (!modelById(S.modelId).reasoning) { toast(`${modelById(S.modelId).label} 不支持推理`); return; }
  prefs.thinkingLevel = level; prefs.save();
  agent.setThinkingLevel(level);
}
function cycleThinking() {
  if (!modelById(S.modelId).reasoning) { toast(`${modelById(S.modelId).label} 不支持推理，思考强度固定为关闭`); return; }
  const i = THINKING_LEVELS.findIndex((l) => l.id === S.thinking);
  const next = THINKING_LEVELS[(i + 1) % THINKING_LEVELS.length];
  setThinking(next.id);
  toast(`思考强度：${next.label}`);
}
$("thinkingBtn").addEventListener("click", (e) => openPopover(e.currentTarget, "thinking", buildThinkingPop));
function buildThinkingPop() {
  const model = modelById(S.modelId);
  const eff = effectiveThinking();
  return el("div", {},
    el("div", { class: "pop-head" }, el("h3", { text: "思考强度" }), el("span", { class: "sub", text: "Shift+Tab 循环切换" })),
    el("div", { class: "menu", role: "menu", "aria-label": "思考强度" }, ...THINKING_LEVELS.map((l) =>
      el("button", {
        class: "menu-item", type: "button", role: "menuitemradio", "aria-checked": String(l.id === eff),
        disabled: !model.reasoning,
        onclick: () => { setThinking(l.id); closePopover(true); },
      },
        el("span", { class: "check" }, l.id === eff ? icon("check") : null),
        el("span", { class: "main-t" }, el("span", { text: l.label }), el("span", { text: `预算约 ${fmtK(l.budget)} tokens` }))))),
    el("div", { class: "pop-foot", text: model.reasoning
      ? "修改会作为 thinking_level_change 记进会话，从下一次请求开始生效。档位越高，回复越慢、越贵。"
      : `${model.label} 不支持推理，思考强度固定为关闭（pi 会把档位限制在模型能力范围内）。` }));
}

// ---------- 上下文统计 ----------
const CTX_PARTS = [
  ["system", "系统提示词", "--c-system"], ["tools", "工具定义", "--c-tools"], ["contextFiles", "上下文文件", "--c-files"],
  ["summary", "压缩摘要", "--c-summary"], ["user", "用户消息", "--c-user"], ["assistant", "助手回复", "--c-assistant"], ["toolResults", "工具结果", "--c-results"],
];
function renderContextMeter() {
  const c = S.context; if (!c) return;
  const btn = $("ctxBtn");
  const known = c.tokens != null;
  const tokens = known ? c.tokens : c.estimated.total;
  const pct = (tokens / c.contextWindow) * 100;
  $("ringFill").setAttribute("stroke-dasharray", `${Math.min(pct, 100).toFixed(1)} 100`);
  const markAt = (c.compactAt / c.contextWindow) * 100;
  $("ringMark").setAttribute("stroke-dashoffset", String(-markAt));
  $("ctxLabel").textContent = known ? `${pct < 10 ? pct.toFixed(1) : Math.round(pct)}%` : "~?";
  btn.dataset.level = !known ? "unknown" : tokens >= c.compactAt * 0.95 ? "danger" : pct >= 75 ? "warn" : "ok";
  btn.setAttribute("aria-label", known ? `上下文：${fmtTok(tokens)} / ${fmtTok(c.contextWindow)} tokens，${pct.toFixed(1)}%` : "上下文：压缩后大小未知，等待下一次回复");
  btn.title = known ? `上下文 ${fmtK(tokens)} / ${fmtK(c.contextWindow)}` : "压缩后大小未知";
}
$("ctxBtn").addEventListener("click", (e) => openPopover(e.currentTarget, "context", buildContextPop, { align: "end" }));
function buildContextPop() {
  const c = S.context;
  const known = c.tokens != null;
  const tokens = known ? c.tokens : c.estimated.total;
  const w = c.contextWindow;
  const parts = CTX_PARTS.filter(([k]) => c.estimated[k] > 0);
  const stack = el("div", { class: "stack", role: "img", "aria-label": `上下文构成，已用 ${(tokens / w * 100).toFixed(1)}%` },
    ...parts.map(([k, name, color]) => el("i", { style: `width:${(c.estimated[k] / w) * 100}%;background:var(${color})`, title: `${name} ${fmtTok(c.estimated[k])}` })),
    el("span", { class: "threshold", style: `left:${(c.compactAt / w) * 100}%`, title: `自动压缩阈值 ${fmtTok(c.compactAt)}` }));
  const canCompact = !S.running && !S.compacting && (S.resumed || S.hasConversation);
  return el("div", { class: "ctx-pop" },
    el("div", { class: "pop-head" }, el("h3", { text: "上下文窗口" }), el("span", { class: "sub", text: modelById(S.modelId).label })),
    el("div", { class: "ctx-total" },
      el("b", { text: known ? fmtK(tokens) : `约 ${fmtK(tokens)}` }), el("span", { text: `/ ${fmtK(w)} tokens` }),
      el("span", { class: "spacer" }), el("span", { text: known ? `${(tokens / w * 100).toFixed(1)}%` : "未知" })),
    stack,
    el("div", { class: "stack-scale" }, el("span", { text: "0" }),
      el("span", { class: "th-label", style: `right:calc(${100 - (c.compactAt / w) * 100}% + 10px)`, text: `自动压缩 ${fmtK(c.compactAt)} ▲` })),
    el("ul", { class: "ctx-rows" }, ...parts.map(([k, name, color]) =>
      el("li", { style: `--c:var(${color})` }, el("span", { class: "sw" }), el("span", { text: name }), el("span", { class: "n", text: fmtTok(c.estimated[k]) }), el("span", { class: "pct", text: `${(c.estimated[k] / w * 100).toFixed(1)}%` })))),
    el("div", { class: "ctx-how", html: known && c.usageTokens == null
      ? "还没有任何回复，没有 usage 可用，所以总量全部是估算值（字符数 ÷ 4）。第一次回复后会换成真实的 usage。"
      : known
      ? `总量 =${c.usageFromTurn === "恢复前" ? "恢复前最后一次回复" : `第 ${c.usageFromTurn} 轮回复`}的 usage <code>${fmtTok(c.usageTokens)}</code> + 之后新增消息的估算 <code>${fmtTok(c.trailingTokens)}</code>（字符数 ÷ 4）。各项构成都是估算值。`
      : `刚压缩过：旧的 usage 已经不能代表当前上下文，真实大小要等下一次回复的 usage。这里显示的是估算值（字符数 ÷ 4）。` }),
    el("div", { class: "ctx-actions" },
      el("span", { style: "font-size:12px;color:var(--muted)", text: `超过窗口 − ${fmtK(COMPACTION.reserveTokens)} 时自动压缩` }),
      el("button", { class: "btn", type: "button", disabled: !canCompact, onclick: () => { closePopover(true); agent.compact("manual"); } }, "立即压缩")));
}

// ---------- 通用浮层（借鉴 beui:popover） ----------
const popEl = $("popover");
const popover = { kind: null, anchor: null, build: null, align: "start", refresh: null };
function openPopover(anchor, kind, build, { align = "start" } = {}) {
  if (popover.kind === kind) { closePopover(true); return; }
  closePopover(false);
  Object.assign(popover, { kind, anchor, build, align });
  popover.refresh = () => { const keep = popEl.contains(document.activeElement) ? [...popEl.querySelectorAll("button")].indexOf(document.activeElement) : -1; popEl.replaceChildren(build()); place(); if (keep >= 0) popEl.querySelectorAll("button")[keep]?.focus({ preventScroll: true }); };
  popEl.replaceChildren(build());
  popEl.hidden = false;
  popEl.setAttribute("aria-label", anchor.getAttribute("aria-label") ?? kind);
  anchor.setAttribute("aria-expanded", "true");
  place();
  (popEl.querySelector('[aria-checked="true"]:not(:disabled)') ?? popEl.querySelector("button:not(:disabled)"))?.focus({ preventScroll: true });
}
function place() {
  const r = popover.anchor.getBoundingClientRect();
  const w = popEl.offsetWidth, h = popEl.offsetHeight, m = 8;
  let top = r.top - h - m;
  if (top < m) top = Math.min(r.bottom + m, innerHeight - h - m);
  let left = popover.align === "end" ? r.right - w : r.left;
  left = Math.max(m, Math.min(left, innerWidth - w - m));
  popEl.style.top = `${Math.max(m, top)}px`; popEl.style.left = `${left}px`;
}
function closePopover(restoreFocus) {
  if (!popover.kind) return;
  popover.anchor?.setAttribute("aria-expanded", "false");
  if (restoreFocus) popover.anchor?.focus({ preventScroll: true });
  popEl.hidden = true; popEl.replaceChildren();
  Object.assign(popover, { kind: null, anchor: null, build: null, refresh: null });
}
popEl.addEventListener("keydown", (e) => {
  if (e.key === "Escape") { e.preventDefault(); closePopover(true); return; }
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    const items = [...popEl.querySelectorAll(".menu-item:not(:disabled)")];
    if (!items.length) return;
    e.preventDefault();
    const i = items.indexOf(document.activeElement);
    items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length].focus();
  }
});
document.addEventListener("pointerdown", (e) => {
  if (popover.kind && !popEl.contains(e.target) && !popover.anchor.contains(e.target)) closePopover(false);
});
addEventListener("resize", () => { if (popover.kind) place(); });

// ---------- 工作区：切换器、打开文件夹、会话列表、文件树 ----------
function renderWorkspace(ws) {
  S.workspace = ws; S.cwd = ws.cwd;
  $("wsName").textContent = ws.name;
  $("wsPath").textContent = ws.cwd;
  $("wsBranch").hidden = !ws.branch;
  $("wsBranchName").textContent = ws.branch ?? "";
  $("wsButton").setAttribute("aria-label", `工作区：${ws.name}（${ws.cwd}），切换工作区`);
  $("sessionCrumb").textContent = ws.cwd;
  document.title = `${ws.name} · goPi 原型`;
  renderSessions();
  renderContextFiles();
  loadTree();
  updateComposer();
}
$("wsButton").addEventListener("click", (e) => openPopover(e.currentTarget, "workspace", buildWorkspacePop));
function buildWorkspacePop() {
  return el("div", {},
    el("div", { class: "pop-head" }, el("h3", { text: "工作区" }), el("span", { class: "sub", text: "agent 的工具只在工作区里工作" })),
    el("div", { class: "menu", role: "menu" }, ...RECENT_WORKSPACES.map((p) => {
      const info = workspaceInfo(p);
      return el("button", { class: "menu-item", type: "button", role: "menuitemradio", "aria-checked": String(p === S.cwd), onclick: () => { closePopover(true); switchWorkspace(p); } },
        el("span", { class: "check" }, p === S.cwd ? icon("check") : null),
        el("span", { class: "ws-mini" }, icon("folder")),
        el("span", { class: "main-t" }, el("span", { text: info.name }), el("span", { class: "mono", text: p })),
        info.branch ? el("span", { class: "tags" }, el("span", { class: "tag" }, icon("branch"), info.branch)) : null);
    })),
    el("div", { class: "pop-sep" }),
    el("div", { class: "menu" }, el("button", { class: "menu-item", type: "button", onclick: () => { closePopover(false); openFolderDialog(); } },
      el("span", { class: "check" }), el("span", { class: "ws-mini" }, icon("plus")), el("span", { class: "main-t" }, el("span", { text: "打开文件夹…" })), el("kbd", { text: "Alt+O" }))),
    el("div", { class: "menu-note", text: "切换工作区会开始一个新会话。会话按工作目录分组保存，切回来时可以继续。" }));
}
function switchWorkspace(cwd) {
  if (cwd === S.cwd) return;
  startSession({ cwd, resumed: false, open: true });
  toast(`已切换到 ${workspaceInfo(cwd).name}`);
}

// 打开文件夹对话框：浏览器拿不到服务端的路径，所以目录列表来自服务端 API（这里是 listDirectory 模拟）
const fd = { path: null, entries: [], sel: -1 };
const dlg = $("folderDialog");
async function openFolderDialog() {
  dlg.showModal();
  await fdLoad(S.cwd);
  $("fdList").focus();
}
async function fdLoad(path) {
  const res = await listDirectory(path);
  if (res.error) { $("fdInfo").textContent = `${path}：${res.error}`; $("fdInput").value = fd.path; return; }
  fd.path = path; fd.entries = res.entries.filter((e) => e.type === "dir"); fd.sel = fd.entries.length ? 0 : -1;
  $("fdInput").value = path;
  const parts = path.split("\\").filter(Boolean);
  $("fdCrumbs").replaceChildren(...parts.flatMap((p, i) => [
    i ? el("span", { class: "sep", "aria-hidden": "true" }, icon("chevron-right")) : null,
    el("button", { type: "button", "aria-current": i === parts.length - 1 ? "page" : null, onclick: () => fdLoad(parts.slice(0, i + 1).join("\\")) }, p),
  ].filter(Boolean)));
  fdRenderList();
  const here = workspaceInfo(path);
  const name = path.split("\\").filter(Boolean).at(-1);
  $("fdOpen").textContent = `打开 “${name}”`;
  $("fdInfo").replaceChildren(
    el("strong", { text: name }),
    here.branch ? " · git 仓库" : " · 不是 git 仓库",
    here.contextFiles.length ? ` · 会加载 ${here.contextFiles.map((f) => f.path.split("\\").slice(-2).join("\\")).join("、")}` : "",
    "。打开后，agent 的 read / write / edit / bash 可以访问这个目录及其子目录。");
}
function fdRenderList() {
  const list = $("fdList");
  if (!fd.entries.length) { list.replaceChildren(el("li", { class: "fd-empty", text: "这里没有子文件夹" })); list.removeAttribute("aria-activedescendant"); return; }
  list.replaceChildren(...fd.entries.map((e, i) => el("li", {
    class: "fd-item", role: "option", id: `fd-opt-${i}`, "aria-selected": String(i === fd.sel),
    onclick: () => { fd.sel = i; fdRenderList(); },
    ondblclick: () => fdLoad(`${fd.path}\\${e.name}`),
  }, el("span", { class: "ico" }, icon("folder")), el("span", { class: "nm", text: e.name }),
    e.git ? el("span", { class: "tag", text: "git" }) : null,
    e.contextFile ? el("span", { class: "tag ctx", text: e.contextFile }) : null)));
  if (fd.sel >= 0) { list.setAttribute("aria-activedescendant", `fd-opt-${fd.sel}`); $(`fd-opt-${fd.sel}`)?.scrollIntoView({ block: "nearest" }); }
}
$("fdList").addEventListener("keydown", (e) => {
  const n = fd.entries.length;
  if (e.key === "ArrowDown" && n) { e.preventDefault(); fd.sel = (fd.sel + 1) % n; fdRenderList(); }
  else if (e.key === "ArrowUp" && n) { e.preventDefault(); fd.sel = (fd.sel - 1 + n) % n; fdRenderList(); }
  else if (e.key === "Home" && n) { e.preventDefault(); fd.sel = 0; fdRenderList(); }
  else if (e.key === "End" && n) { e.preventDefault(); fd.sel = n - 1; fdRenderList(); }
  else if ((e.key === "Enter" || e.key === "ArrowRight") && fd.sel >= 0) { e.preventDefault(); fdLoad(`${fd.path}\\${fd.entries[fd.sel].name}`); }
  else if (e.key === "Backspace" || e.key === "ArrowLeft") { e.preventDefault(); fdLoad(parentPath(fd.path)); }
});
$("fdUp").addEventListener("click", () => fdLoad(parentPath(fd.path)));
$("fdInput").addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); fdLoad($("fdInput").value.trim().replace(/[\\/]+$/, "").replaceAll("/", "\\")); } });
$("fdOpen").addEventListener("click", () => { dlg.close(); switchWorkspace(fd.path); });
dlg.addEventListener("close", () => $("wsButton").focus({ preventScroll: true }));

function renderSessions() {
  const list = $("sessionList");
  const items = [...(SESSIONS_BY_WORKSPACE[S.cwd] ?? [])];
  if (S.sessionId === "new") items.unshift({ id: "new", group: "今天", title: "新会话", meta: "进行中" });
  list.replaceChildren();
  if (!items.length) { list.append(el("li", { class: "session-empty", text: "这个工作区还没有会话。" })); return; }
  let last = "";
  for (const s of items) {
    if (s.group !== last) { list.append(el("li", { class: "session-group", text: s.group })); last = s.group; }
    const isCurrent = s.id === S.sessionId;
    list.append(el("li", { class: "session-item", "aria-current": String(isCurrent) },
      el("button", { type: "button", onclick: () => openSession(s) }, el("span", { class: "session-title", text: s.title }),
        el("span", { class: "session-meta" }, el("span", { class: `dot ${isCurrent ? "live" : ""}` }), isCurrent && s.id !== "new" ? "当前会话" : s.meta))));
  }
}
function openSession(s) {
  if (s.id === S.sessionId) return;
  if (s.resumable) { startSession({ cwd: S.cwd, resumed: true }); return; }
  toast("原型只包含演示会话；真实实现会调用 GET /api/sessions/{id}");
}

function renderContextFiles() {
  const box = $("ctxFiles");
  const files = S.workspace.contextFiles;
  box.replaceChildren(...(files.length ? [el("div", { class: "side-label", text: "已加载的上下文文件" }),
    ...files.map((f) => {
      const parts = f.path.split("\\");
      return el("div", { class: "ctx-file", title: f.path }, icon("file-text"),
        el("span", { class: "p" }, el("b", { text: parts.at(-1) }), el("span", { text: parts.slice(0, -1).join("\\") })),
        el("span", { class: "t", text: `${f.tokens}` }));
    })] : []));
}

// 文件树（借鉴 beui:file-tree：role=tree，方向键导航，文件夹按需加载）。R = agent 读过，M = agent 改过
const treeState = { open: new Set(), focus: null };
async function loadTree() {
  treeState.open.clear();
  const tree = $("fileTree");
  tree.replaceChildren(...(await buildTreeItems(S.cwd, 0)));
  const first = tree.querySelector('[role="treeitem"]');
  if (first) { first.tabIndex = 0; treeState.focus = first; }
}
async function buildTreeItems(dir, depth) {
  const res = await listDirectory(dir);
  return (res.entries ?? []).map((e) => {
    const path = `${dir}\\${e.name}`;
    const rel = path.slice(S.cwd.length + 1);
    const isDir = e.type === "dir";
    const mark = el("span", { class: "mark-slot" });
    const row = el("div", { class: "tree-row", style: `--depth:${depth}` },
      el("span", { class: "twist" }, isDir ? icon("chevron-right") : null),
      icon(isDir ? "folder" : "file", isDir ? "fi dir" : "fi"),
      el("span", { class: `fname ${isDir ? "dirname" : ""}`, text: e.name }), mark);
    const li = el("li", { role: "treeitem", tabindex: "-1", "aria-selected": "false", "data-path": rel, "data-dir": isDir ? "1" : null, "aria-expanded": isDir ? "false" : null, "aria-level": String(depth + 1) }, row);
    if (isDir) li.append(el("ul", { role: "group", hidden: true }));
    li.addEventListener("click", (ev) => { ev.stopPropagation(); focusTree(li); if (isDir) toggleDir(li, path, depth); });
    paintMark(li);
    return li;
  });
}
async function toggleDir(li, path, depth, force) {
  const open = force ?? li.getAttribute("aria-expanded") !== "true";
  li.setAttribute("aria-expanded", String(open));
  const ul = li.querySelector(":scope > ul");
  if (open && !ul.children.length) ul.append(...(await buildTreeItems(path, depth + 1)));
  ul.hidden = !open;
}
function focusTree(li) {
  if (treeState.focus) { treeState.focus.tabIndex = -1; treeState.focus.setAttribute("aria-selected", "false"); }
  li.tabIndex = 0; li.setAttribute("aria-selected", "true"); li.focus({ preventScroll: false }); treeState.focus = li;
}
$("fileTree").addEventListener("keydown", (e) => {
  const items = [...$("fileTree").querySelectorAll('[role="treeitem"]')].filter((n) => !n.closest("ul[hidden]"));
  const cur = document.activeElement.closest?.('[role="treeitem"]');
  const i = items.indexOf(cur);
  if (i < 0) return;
  const depth = Number(cur.getAttribute("aria-level")) - 1;
  const full = `${S.cwd}\\${cur.dataset.path}`;
  if (e.key === "ArrowDown" && items[i + 1]) { e.preventDefault(); focusTree(items[i + 1]); }
  else if (e.key === "ArrowUp" && items[i - 1]) { e.preventDefault(); focusTree(items[i - 1]); }
  else if (e.key === "Home") { e.preventDefault(); focusTree(items[0]); }
  else if (e.key === "End") { e.preventDefault(); focusTree(items.at(-1)); }
  else if (e.key === "ArrowRight" && cur.dataset.dir) { e.preventDefault(); if (cur.getAttribute("aria-expanded") === "true") { const c = cur.querySelector('[role="treeitem"]'); if (c) focusTree(c); } else toggleDir(cur, full, depth, true); }
  else if (e.key === "ArrowLeft") { e.preventDefault(); if (cur.getAttribute("aria-expanded") === "true") toggleDir(cur, full, depth, false); else { const p = cur.parentElement.closest('[role="treeitem"]'); if (p) focusTree(p); } }
  else if ((e.key === "Enter" || e.key === " ") && cur.dataset.dir) { e.preventDefault(); toggleDir(cur, full, depth); }
});
function touchFile(tool, args) {
  if (!args?.path || !["read", "edit", "write"].includes(tool)) return;
  const prev = S.touched.get(args.path);
  S.touched.set(args.path, tool === "read" ? prev ?? "R" : "M");
  const node = $("fileTree").querySelector(`[data-path="${CSS.escape(args.path.replaceAll("/", "\\"))}"]`);
  if (node) paintMark(node);
  const c = $("touchedCount"); c.hidden = false; c.textContent = String(S.touched.size);
}
function paintMark(li) {
  const m = S.touched.get(li.dataset.path);
  const slot = li.querySelector(":scope > .tree-row > .mark-slot");
  const isCtx = S.workspace.contextFiles.some((f) => f.path === `${S.cwd}\\${li.dataset.path}`);
  slot.replaceChildren(m ? el("span", { class: `mark ${m === "M" ? "m" : "r"}`, title: m === "M" ? "本会话中被修改" : "本会话中被读取", text: m }) : isCtx ? el("span", { class: "mark c", title: "上下文文件", text: "C" }) : "");
}

// 侧栏标签（会话 / 文件）
for (const t of ["sessions", "files"]) $(`stab-${t}`).addEventListener("click", () => selectSideTab(t));
function selectSideTab(t) {
  for (const u of ["sessions", "files"]) {
    const on = u === t;
    $(`stab-${u}`).setAttribute("aria-selected", String(on)); $(`stab-${u}`).tabIndex = on ? 0 : -1; $(`spanel-${u}`).hidden = !on;
  }
}
$("stab-sessions").parentElement.addEventListener("keydown", (e) => {
  if (e.key === "ArrowRight" || e.key === "ArrowLeft") { const next = $("stab-sessions").getAttribute("aria-selected") === "true" ? "files" : "sessions"; selectSideTab(next); $(`stab-${next}`).focus(); }
});

// ---------- 会话生命周期 ----------
function onSessionLoaded(ev) {
  S.sessionId = ev.resumed ? "s-demo" : "new";
  S.resumed = ev.resumed;
  renderWorkspace(workspaceInfo(ev.cwd));
  $("sessionTitle").textContent = ev.resumed ? "goPi 项目维护" : "新会话";
  S.modelId = ev.modelId; renderModelButton();
  renderThinkingButton();
  renderWelcome(ev);
}
let agent, generation = 0;
function startSession({ cwd = S.cwd ?? undefined, resumed = false, open = false } = {}) {
  agent?.abort();
  const gen = ++generation;
  // 旧 agent 中断后还会异步发出 aborted / agent_end；换新实例并忽略旧实例的事件
  agent = new MockAgent((msg) => { if (gen === generation) handle(msg); }, { modelId: prefs.modelId, thinkingLevel: prefs.thinkingLevel });
  S.running = false; S.compacting = false; S.hasConversation = false; S.touched.clear(); S.context = null;
  S.modelId = prefs.modelId; S.thinking = prefs.thinkingLevel;
  stopTimer(); closePopover(false);
  inner.replaceChildren(); evList.replaceChildren(); toolCards.clear(); approvals.clear();
  requests.length = 0; usages.length = 0; selectedReq = -1; renderRequests(); renderUsage();
  evTotal = 0; evCount.textContent = "0"; t0 = 0; group = null; current = null; deltaRun = null;
  pendingQueue.length = 0; renderQueue();
  $("touchedCount").hidden = true;
  following = true; jump.hidden = true;
  if (open) agent.openWorkspace(cwd); else agent.loadSession({ cwd, resumed });
  updateComposer();
}

// ---------- Inspector：事件 ----------
const evList = $("evList"), evCount = $("evCount");
const visibleKinds = new Set(["agent", "turn", "message", "tool", "session", "gopi"]);
const SESSION_EVENTS = new Set(["session_loaded", "workspace_opened", "model_change", "thinking_level_change", "compaction_start", "compaction_end"]);
let evTotal = 0, t0 = 0;
function kindOf(type) {
  if (type === "message_update") return "delta";
  if (SESSION_EVENTS.has(type)) return "session";
  if (type.startsWith("agent_")) return "agent";
  if (type.startsWith("turn_")) return "turn";
  if (type.startsWith("message_")) return "message";
  if (type.startsWith("tool_execution")) return "tool";
  return "gopi";
}
function logEvent(id, at, event) {
  if (!t0) t0 = at;
  evTotal += 1; evCount.textContent = evTotal;
  const kind = kindOf(event.type);
  let label = event.type;
  if (event.type === "message_update") label += ` · ${event.assistantMessageEvent.type}`;
  else if (event.message?.role) label += ` · ${event.message.role}${event.message.stopReason && event.message.stopReason !== "pending" ? ` (${event.message.stopReason})` : ""}`;
  else if (event.toolName) label += ` · ${event.toolName}`;
  else if (event.type === "context_usage") label += event.tokens == null ? " · 未知" : ` · ${fmtK(event.tokens)}`;
  else if (event.type === "thinking_level_change") label += ` · ${event.thinkingLevel}`;
  else if (event.type === "model_change") label += ` · ${event.modelId}`;
  const pre = el("pre", { hidden: true });
  const btn = el("button", { type: "button", "aria-expanded": "false" },
    el("span", { class: "seq", text: `#${id}` }), el("span", { class: "etype", text: label }), el("span", { class: "etime", text: `+${((at - t0) / 1000).toFixed(2)}s` }));
  btn.addEventListener("click", () => {
    if (pre.hidden && !pre.textContent) pre.textContent = JSON.stringify(event, null, 2);
    pre.hidden = !pre.hidden; btn.setAttribute("aria-expanded", String(!pre.hidden));
  });
  // 连续的 delta 事件在隐藏时折叠成一行“…N 个 delta”，让序号跳跃有交代
  if (kind === "delta") {
    if (!deltaRun) {
      const label = el("span", { class: "etype" });
      const row = el("li", { class: "ev ev-fold", "data-fold": "1", hidden: visibleKinds.has("delta") },
        el("button", { type: "button", title: "显示 delta 事件", onclick: () => setKind("delta", true) }, el("span", { class: "seq", text: `#${id}` }), label, el("span", { class: "etime", text: "显示" })));
      evList.append(row);
      deltaRun = { label, count: 0 };
    }
    deltaRun.count += 1;
    deltaRun.label.textContent = `… ${deltaRun.count} 个 message_update（delta）`;
  } else deltaRun = null;
  evList.append(el("li", { class: "ev", "data-kind": kind, hidden: !visibleKinds.has(kind) }, btn, pre));
  const panel = $("panel-events");
  if (panel.scrollHeight - panel.scrollTop - panel.clientHeight < 80) panel.scrollTop = panel.scrollHeight;
}
let deltaRun = null;
function setKind(kind, on) {
  on ? visibleKinds.add(kind) : visibleKinds.delete(kind);
  $("evFilter").querySelector(`[data-kind="${kind}"]`).setAttribute("aria-pressed", String(on));
  for (const li of evList.children) li.hidden = li.dataset.fold ? visibleKinds.has("delta") : !visibleKinds.has(li.dataset.kind);
}
$("evFilter").addEventListener("click", (e) => {
  const chip = e.target.closest(".fchip"); if (!chip) return;
  setKind(chip.dataset.kind, chip.getAttribute("aria-pressed") !== "true");
});

// ---------- Inspector：请求 ----------
const requests = [];
let selectedReq = -1;
function addRequest(ev) { requests.push(ev); selectedReq = requests.length - 1; renderRequests(); }
function renderRequests() {
  $("reqTurns").replaceChildren(...requests.map((r, i) => el("button", { type: "button", "aria-pressed": String(i === selectedReq), onclick: () => { selectedReq = i; renderRequests(); } }, `第 ${r.turn} 轮`)));
  const r = requests[selectedReq];
  $("reqBody").textContent = r ? `POST ${r.provider} /v1/messages\n\n${JSON.stringify(r.body, null, 2)}` : "";
  $("reqBody").dataset.empty = r ? "" : "还没有请求。发送一条消息后，这里会显示每一轮实际发给模型的请求体。";
}

// ---------- Inspector：用量 ----------
const usages = [];
function addUsage(message) { if (message.usage && message.stopReason !== "aborted") { usages.push(message.usage); renderUsage(); } }
function renderUsage() {
  $("usageBody").replaceChildren(...usages.map((u, i) => el("tr", {}, el("td", { text: `第 ${i + 1} 轮` }), el("td", { text: fmtTok(u.input) }), el("td", { text: fmtTok(u.cacheRead) }), el("td", { text: fmtTok(u.cacheWrite) }), el("td", { text: fmtTok(u.output) }), el("td", { text: u.cost.total.toFixed(4) }))));
  if (!usages.length) {
    $("usageFoot").replaceChildren(); $("usageBar").replaceChildren();
    $("usageKpis").replaceChildren(el("p", { class: "kpi-empty", text: "还没有回复。每次回复结束后，这里会累计 token 和费用。" }));
    return;
  }
  const sum = usages.reduce((a, u) => ({ input: a.input + u.input, cacheRead: a.cacheRead + u.cacheRead, cacheWrite: a.cacheWrite + u.cacheWrite, output: a.output + u.output, cost: a.cost + u.cost.total }), { input: 0, cacheRead: 0, cacheWrite: 0, output: 0, cost: 0 });
  const prompt = sum.input + sum.cacheRead + sum.cacheWrite;
  const kpi = (label, value, sub) => el("div", { class: "kpi" }, el("span", { class: "kpi-l", text: label }), el("b", { text: value }), el("span", { class: "kpi-s", text: sub }));
  $("usageKpis").replaceChildren(
    kpi("费用", `$${sum.cost.toFixed(4)}`, `${usages.length} 轮请求`),
    kpi("缓存命中", `${prompt ? ((sum.cacheRead / prompt) * 100).toFixed(1) : 0}%`, "输入中读缓存的比例"),
    kpi("输出", fmtK(sum.output), `输入 ${fmtK(prompt)}`));
  $("usageFoot").replaceChildren(el("tr", {}, el("td", { text: "合计" }), el("td", { text: fmtTok(sum.input) }), el("td", { text: fmtTok(sum.cacheRead) }), el("td", { text: fmtTok(sum.cacheWrite) }), el("td", { text: fmtTok(sum.output) }), el("td", { text: sum.cost.toFixed(4) })));
  const total = sum.input + sum.cacheRead + sum.cacheWrite + sum.output || 1;
  $("usageBar").replaceChildren(...[["input", "--c-input"], ["cacheRead", "--c-cache-read"], ["cacheWrite", "--c-cache-write"], ["output", "--c-output"]]
    .map(([k, c]) => el("i", { style: `width:${(sum[k] / total) * 100}%;background:var(${c})`, title: `${k}: ${fmtTok(sum[k])}` })));
}

// ---------- 面板、主题、快捷键 ----------
const tabs = ["events", "request", "usage"];
for (const t of tabs) $(`tab-${t}`).addEventListener("click", () => {
  for (const u of tabs) { const on = u === t; $(`tab-${u}`).setAttribute("aria-selected", String(on)); $(`tab-${u}`).tabIndex = on ? 0 : -1; $(`panel-${u}`).hidden = !on; }
});
function setInspector(open) { app.dataset.inspector = open ? "open" : "closed"; $("toggleInspector").setAttribute("aria-pressed", String(open)); }
$("toggleInspector").addEventListener("click", () => setInspector(app.dataset.inspector !== "open"));
$("closeInspector").addEventListener("click", () => setInspector(false));
if (matchMedia("(max-width: 1180px)").matches) setInspector(false);
function setSidebar(open) { app.dataset.sidebar = open ? "open" : "closed"; $("scrim").hidden = !open; }
$("toggleSidebar").addEventListener("click", () => setSidebar(true));
$("closeSidebar").addEventListener("click", () => setSidebar(false));
$("scrim").addEventListener("click", () => setSidebar(false));

const THEMES = { auto: ["跟随系统", "monitor"], light: ["浅色", "sun"], dark: ["深色", "moon"] };
function applyTheme() {
  if (prefs.theme === "auto") delete document.documentElement.dataset.theme; else document.documentElement.dataset.theme = prefs.theme;
  const [name, ic] = THEMES[prefs.theme];
  $("themeToggle").replaceChildren(icon(ic)); $("themeToggle").setAttribute("aria-label", `切换主题：当前${name}`); $("themeToggle").title = `主题：${name}（点击切换）`;
}
$("themeToggle").addEventListener("click", () => { const order = ["auto", "light", "dark"]; prefs.theme = order[(order.indexOf(prefs.theme) + 1) % 3]; prefs.save(); applyTheme(); });

$("newSession").addEventListener("click", () => { startSession({ cwd: S.cwd, resumed: false }); setSidebar(false); promptEl.focus(); });
$("replay").addEventListener("click", () => { startSession({ cwd: RECENT_WORKSPACES[0], resumed: true }); promptEl.value = DEMO_PROMPT; submit(); });
addEventListener("keydown", (e) => {
  if (!e.altKey || e.ctrlKey || e.metaKey) return;
  const k = e.key.toLowerCase();
  if (k === "n") { e.preventDefault(); $("newSession").click(); }
  else if (k === "o") { e.preventDefault(); if (!dlg.open) openFolderDialog(); }
  else if (k === "i") { e.preventDefault(); $("toggleInspector").click(); }
});

// ---------- 启动：恢复演示会话 ----------
applyTheme();
startSession({ cwd: RECENT_WORKSPACES[0], resumed: true });
