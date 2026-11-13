// 模拟的 goPi 后端：按 pi 的 AgentEvent 形状发出事件，代替真实的 SSE 流。
//
// 真实实现里，事件来自 GET /api/sessions/{id}/events（SSE），命令走 POST。
// 这里用同一套“事件进、命令出”的接口，界面代码不需要知道背后是模拟还是真实服务器。
//
// 事件分三类：
//   - pi 的 AgentEvent：agent_start/end、turn_start/end、message_start/update/end、tool_execution_start/update/end
//   - 对应 pi 会话记录（session entry）的事件：model_change、thinking_level_change、compaction_start/end
//   - goPi 自己的扩展：session_loaded、workspace_opened、request_sent、context_usage、tool_approval_request/resolved

// ---------- 静态数据 ----------

export const MODELS = [
  { provider: "anthropic", id: "claude-sonnet-5-5", label: "Claude Sonnet 5.5", contextWindow: 200_000, reasoning: true },
  { provider: "anthropic", id: "claude-opus-5-5", label: "Claude Opus 5.5", contextWindow: 200_000, reasoning: true },
  { provider: "openai-compat", id: "qwen3-coder", label: "Qwen3 Coder", contextWindow: 262_144, reasoning: false },
];

// 思考强度：pi 有 7 档（off/minimal/low/medium/high/xhigh/max），goPi 只开放其中 4 档，id 沿用 pi 的命名。
// budget 是示意值（token 预算型 provider 才用得到）
export const THINKING_LEVELS = [
  { id: "low", label: "低", budget: 4096 },
  { id: "medium", label: "中", budget: 10_240 },
  { id: "high", label: "高", budget: 32_768 },
  { id: "xhigh", label: "超高", budget: 65_536 },
];
// 不支持推理的模型被强制设为 off；它不是可选档位，只用来表示“没有思考”
export const THINKING_OFF = { id: "off", label: "关闭", budget: 0 };
export const normalizeThinking = (id) => (THINKING_LEVELS.some((l) => l.id === id) ? id : "medium");

export const COMPACTION = { reserveTokens: 16_384, keepRecentTokens: 20_000 }; // pi 的默认值

const PRICE = { input: 3, output: 15, cacheRead: 0.3, cacheWrite: 3.75 }; // 每百万 token（示意）
const NEEDS_APPROVAL = new Set(["edit", "write", "bash"]);
const SYSTEM_TOKENS = 1_100;
const TOOLS_TOKENS = 880;
const HOME = "C:\\Users\\48174";
const GOPI = `${HOME}\\Desktop\\tianchang\\goPi`;

const SYSTEM_PROMPT =
  "You are an expert coding assistant. You help users with coding tasks by reading files, executing commands, editing code, and writing new files.\n\nAvailable tools: read, write, edit, bash\n\n# Project context\n…";

const TOOLS = [
  { name: "read", description: "Read the contents of a file.", parameters: { path: "string", offset: "number?", limit: "number?" } },
  { name: "write", description: "Write content to a file.", parameters: { path: "string", content: "string" } },
  { name: "edit", description: "Replace exact text in a file.", parameters: { path: "string", oldText: "string", newText: "string" } },
  { name: "bash", description: "Execute a shell command.", parameters: { command: "string", timeout: "number?" } },
];

// 模拟文件系统：对象 = 目录，数字 = 文件。真实实现是 GET /api/fs/list?path=…（只列目录名，由服务端限制可访问范围）
const F = 0;
const FS = {
  "C:": {
    Users: {
      48174: {
        Desktop: {
          tianchang: {
            goPi: {
              ".git": {}, ".claude": { "launch.json": F },
              agent: { "doc.go": F },
              ai: { "doc.go": F, providers: { anthropic: { "doc.go": F }, openai: { "doc.go": F } } },
              "awesome-learning": { "README.md": F, "agent-architecture.md": F, "open-questions.md": F },
              cmd: { gopi: { "main.go": F } },
              docs: { notes: { "README.md": F }, "roadmap.md": F, "webui-prototype.md": F },
              server: { "doc.go": F }, session: { "doc.go": F },
              study: { "00-overview": { "how-pi-works.md": F }, "03-agent-loop": { "agent-loop.ts": F }, "README.md": F },
              tools: { "doc.go": F },
              web: { prototype: { "app.js": F, "index.html": F, "mock-agent.js": F, "styles.css": F }, "doc.go": F },
              ".gitignore": F, "CLAUDE.md": F, "README.md": F, "go.mod": F,
            },
            notes: { "2026-11.md": F },
          },
          "ui-hub-mcp": { ".git": {}, src: {}, server: {}, vendor: {}, "AGENTS.md": F, "README.md": F, "package.json": F },
        },
        Development: { SDKs: { go: {}, msys64: {} }, Environment: { "DEVELOPMENT.md": F } },
        Documents: {},
        go: { pkg: {} },
        "AGENTS.md": F,
      },
    },
  },
};
const CONTEXT_FILE_NAMES = ["AGENTS.md", "CLAUDE.md"];

function nodeAt(path) {
  let node = FS;
  for (const part of path.split("\\").filter(Boolean)) {
    if (node == null || typeof node !== "object" || !(part in node)) return null;
    node = node[part];
  }
  return typeof node === "object" ? node : null;
}
export function parentPath(path) {
  const parts = path.split("\\").filter(Boolean);
  return parts.length <= 1 ? parts[0] ?? "C:" : parts.slice(0, -1).join("\\");
}
const baseName = (path) => path.split("\\").filter(Boolean).at(-1) ?? path;

// pi 从 cwd 一路向上查找 AGENTS.md / CLAUDE.md（另外还有全局的 ~/.pi/agent/AGENTS.md）
function findContextFiles(path) {
  const found = [];
  let p = path;
  while (true) {
    const node = nodeAt(p);
    for (const name of CONTEXT_FILE_NAMES) if (node && name in node) found.push({ path: `${p}\\${name}`, tokens: name === "AGENTS.md" ? 420 : 640 });
    const up = parentPath(p);
    if (up === p) break;
    p = up;
  }
  return found.reverse();
}

export async function listDirectory(path) {
  await new Promise((r) => setTimeout(r, 60));
  const node = nodeAt(path);
  if (!node) return { path, error: "目录不存在或无权访问" };
  const entries = Object.entries(node)
    .filter(([name]) => name !== ".git")
    .map(([name, child]) => {
      const dir = typeof child === "object";
      return {
        name,
        type: dir ? "dir" : "file",
        git: dir && ".git" in child,
        contextFile: dir ? CONTEXT_FILE_NAMES.find((n) => n in child) ?? null : null,
      };
    })
    .sort((a, b) => (a.type === b.type ? a.name.localeCompare(b.name) : a.type === "dir" ? -1 : 1));
  return { path, entries };
}

export function workspaceInfo(path) {
  const node = nodeAt(path) ?? {};
  return { cwd: path, name: baseName(path), branch: ".git" in node ? "main" : null, contextFiles: findContextFiles(path) };
}

export const RECENT_WORKSPACES = [GOPI, `${HOME}\\Desktop\\ui-hub-mcp`, `${HOME}\\Development\\Environment`];

// 每个工作区下的会话（pi 把会话按工作目录分组存放在 ~/.pi/agent/sessions/ 下）
export const SESSIONS_BY_WORKSPACE = {
  [GOPI]: [
    { id: "s-demo", group: "今天", title: "goPi 项目维护", meta: "38 条消息", resumable: true },
    { id: "s-2", group: "今天", title: "阅读 agent-loop.ts 的 runLoop", meta: "12 条消息" },
    { id: "s-3", group: "本周", title: "Anthropic SSE 事件映射", meta: "34 条消息" },
    { id: "s-4", group: "本周", title: "edit 工具的 CRLF 问题", meta: "9 条消息" },
  ],
  [`${HOME}\\Desktop\\ui-hub-mcp`]: [{ id: "u-1", group: "上周", title: "verify 截图对比", meta: "21 条消息" }],
};

// 演示会话：一个已有 38 条消息的旧会话（恢复后约占上下文的 70%）
const DEMO_HISTORY = { messages: 38, user: 6_200, assistant: 38_400, toolResults: 92_600 };

export const DEMO_PROMPT = "把 README 里的项目名改成 goPi，然后确认项目能编译。";

// ---------- 工具函数 ----------

class Aborted extends Error {}
function sleep(ms, signal) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(new Aborted());
    const t = setTimeout(resolve, ms);
    signal?.addEventListener("abort", () => { clearTimeout(t); reject(new Aborted()); }, { once: true });
  });
}
function makeUsage(input, output, cacheRead, cacheWrite) {
  const cost = {
    input: (input * PRICE.input) / 1e6, output: (output * PRICE.output) / 1e6,
    cacheRead: (cacheRead * PRICE.cacheRead) / 1e6, cacheWrite: (cacheWrite * PRICE.cacheWrite) / 1e6,
  };
  cost.total = cost.input + cost.output + cost.cacheRead + cost.cacheWrite;
  return { input, output, cacheRead, cacheWrite, totalTokens: input + output + cacheRead + cacheWrite, cost };
}
// pi 的估算法：字符数 / 4（见 study/08-context-management/compaction.ts 的 estimateTokens）
function estimateTokens(message) {
  let chars = 0;
  const content = typeof message.content === "string" ? [{ type: "text", text: message.content }] : message.content;
  for (const c of content) chars += (c.text ?? c.thinking ?? JSON.stringify(c.arguments ?? "")).length;
  return Math.ceil(chars / 4);
}

// ---------- 模拟 agent ----------

export class MockAgent {
  constructor(onEvent, { modelId, thinkingLevel = "medium" } = {}) {
    this.onEvent = onEvent; // 相当于 EventSource.onmessage
    this.seq = 0; // 相当于 SSE 的 id: 字段，用于 Last-Event-ID 重放
    this.model = MODELS.find((m) => m.id === modelId) ?? MODELS[0];
    this.thinkingLevel = normalizeThinking(thinkingLevel);
    this.alwaysAllow = new Set();
    this.running = false;
    this.workspace = workspaceInfo(GOPI);
  }

  // ---------- 命令（真实实现里是 POST） ----------

  loadSession({ cwd = this.workspace.cwd, resumed = false } = {}) {
    this.abort();
    this.workspace = workspaceInfo(cwd);
    this.messages = []; // AgentMessage[]，真实实现里来自 session JSONL
    this.history = resumed ? { ...DEMO_HISTORY } : null; // 原型里不展开的早期消息
    this.summary = null; // 压缩摘要
    this.steerQueue = [];
    this.followQueue = [];
    this.alwaysAllow.clear();
    this.turnNo = 0;
    this.cachedPrefix = 0;
    this.lastUsage = null; // 最近一条有效 assistant 消息的上下文 token 数，以及它在 messages 里的位置
    this.unknownAfterCompaction = false;
    this.emit({
      type: "session_loaded", cwd, resumed,
      earlierMessages: this.history?.messages ?? 0,
      earlierTokens: this.history ? this.history.user + this.history.assistant + this.history.toolResults : 0,
      provider: this.model.provider, modelId: this.model.id, thinkingLevel: this.effectiveThinking(),
    });
    if (resumed) {
      // 恢复的会话：最后一次回复的 usage 就是当时的上下文大小
      this.lastUsage = { tokens: this.estimateBreakdown().total, index: -1 };
      this.cachedPrefix = 0;
    }
    this.emitContext();
  }

  openWorkspace(cwd) {
    this.workspace = workspaceInfo(cwd);
    this.emit({ type: "workspace_opened", ...this.workspace });
    this.loadSession({ cwd });
  }

  prompt(text) { if (!this.running) this.run(text); }
  steer(text) { this.steerQueue.push(text); }
  followUp(text) { this.followQueue.push(text); }
  removeQueued(kind, index) { (kind === "steer" ? this.steerQueue : this.followQueue).splice(index, 1); }
  abort() { this.controller?.abort(); }
  approve(toolCallId, decision) {
    if (this.pendingApproval?.toolCallId === toolCallId) this.pendingApproval.resolve(decision);
  }

  setModel(modelId) {
    const next = MODELS.find((m) => m.id === modelId);
    if (!next || next.id === this.model.id) return;
    const prevThinking = this.effectiveThinking();
    const previous = this.model;
    this.model = next;
    this.emit({ type: "model_change", provider: next.provider, modelId: next.id, previous: { provider: previous.provider, modelId: previous.id } });
    // pi 会把思考强度限制在模型能力范围内：不支持推理的模型一律是 off
    if (this.effectiveThinking() !== prevThinking) {
      this.emit({ type: "thinking_level_change", thinkingLevel: this.effectiveThinking(), previous: prevThinking, clamped: !next.reasoning });
    }
    this.emitContext();
  }

  setThinkingLevel(level) {
    level = normalizeThinking(level);
    if (!this.model.reasoning || level === this.thinkingLevel) return;
    const previous = this.thinkingLevel;
    this.thinkingLevel = level;
    this.emit({ type: "thinking_level_change", thinkingLevel: level, previous });
  }

  effectiveThinking() { return this.model.reasoning ? this.thinkingLevel : "off"; }

  // 手动压缩（pi 的 /compact）；超过阈值时也会自动触发
  async compact(reason = "manual") {
    if (this.running || (!this.history && this.messages.length < 4)) return;
    this.running = true;
    const before = this.contextTokens() ?? this.estimateBreakdown().total;
    this.emit({ type: "compaction_start", reason });
    await sleep(1600);
    const summary =
      "## 目标\n维护 goPi 项目：Go 版 Pi Agent，用于学习 agent 架构。\n\n## 已完成\n- 搭好骨架（ai / agent / tools / session / server / web）\n- 摘录 pi 源码到 study/，写了阅读指南\n- Web UI 原型：事件驱动、审批、Inspector\n\n## 进行中\n- 阶段 1：ai 类型与 Anthropic provider\n\n## 关键决定\n- provider 手写 net/http + SSE，不用 SDK\n- 核心与适配器分离；SSE + POST";
    // 只保留最近的消息（keepRecentTokens），更早的由摘要代替；原始记录仍在会话树里
    let kept = 0;
    let cut = this.messages.length;
    while (cut > 0 && kept + estimateTokens(this.messages[cut - 1]) <= COMPACTION.keepRecentTokens) kept += estimateTokens(this.messages[--cut]);
    this.messages = this.messages.slice(cut);
    this.history = null;
    this.summary = { text: summary, tokens: 2_350 };
    this.lastUsage = null; // 压缩后真实大小未知，要等下一次回复的 usage
    this.unknownAfterCompaction = true;
    this.cachedPrefix = 0;
    this.running = false;
    this.emit({ type: "compaction_end", reason, tokensBefore: before, summary, estimatedAfter: this.estimateBreakdown().total });
    this.emitContext();
  }

  // ---------- 上下文统计 ----------

  estimateBreakdown() {
    const b = {
      system: SYSTEM_TOKENS,
      tools: TOOLS_TOKENS,
      contextFiles: this.workspace.contextFiles.reduce((s, f) => s + f.tokens, 0),
      summary: this.summary?.tokens ?? 0,
      user: this.history?.user ?? 0,
      assistant: this.history?.assistant ?? 0,
      toolResults: this.history?.toolResults ?? 0,
    };
    for (const m of this.messages) {
      const key = m.role === "toolResult" ? "toolResults" : m.role;
      b[key] += estimateTokens(m);
    }
    b.total = Object.values(b).reduce((s, v) => s + v, 0);
    return b;
  }

  // pi 的算法：最近一次有效 usage 的上下文 token 数 + 之后新增消息的估算值
  // 还没有任何回复时（usage 不存在），pi 退回到全部用估算；刚压缩完则视为未知
  contextTokens() {
    if (!this.lastUsage) return this.unknownAfterCompaction ? null : this.estimateBreakdown().total;
    const trailing = this.messages.slice(this.lastUsage.index + 1).reduce((s, m) => s + estimateTokens(m), 0);
    return this.lastUsage.tokens + trailing;
  }

  emitContext() {
    const window = this.model.contextWindow;
    const tokens = this.contextTokens();
    const breakdown = this.estimateBreakdown();
    const trailing = tokens == null || !this.lastUsage ? null : tokens - this.lastUsage.tokens;
    this.emit({
      type: "context_usage",
      tokens, contextWindow: window,
      percent: tokens == null ? null : (tokens / window) * 100,
      usageTokens: this.lastUsage?.tokens ?? null,
      usageFromTurn: this.lastUsage?.turn ?? (this.history ? "恢复前" : null),
      trailingTokens: trailing,
      estimated: breakdown,
      reserveTokens: COMPACTION.reserveTokens,
      compactAt: window - COMPACTION.reserveTokens,
    });
  }

  // ---------- 内部 ----------

  emit(event) { this.onEvent({ id: ++this.seq, at: Date.now(), event }); }

  // convertToLlm：AgentMessage[] → provider 能理解的消息（这里简化成 Anthropic 风格）
  buildRequest() {
    const messages = [];
    if (this.history) messages.push({ role: "user", content: `…（更早的 ${this.history.messages} 条消息，Inspector 中省略）` });
    if (this.summary) messages.push({ role: "user", content: `<summary>\n${this.summary.text}\n</summary>` });
    for (const m of this.messages) {
      if (m.role === "user") messages.push({ role: "user", content: m.content });
      else if (m.role === "assistant") {
        messages.push({
          role: "assistant",
          content: m.content.map((c) =>
            c.type === "text" ? { type: "text", text: c.text }
            : c.type === "thinking" ? { type: "thinking", thinking: c.thinking, signature: c.thinkingSignature }
            : { type: "tool_use", id: c.id, name: c.name, input: c.arguments }),
        });
      } else if (m.role === "toolResult") {
        const block = { type: "tool_result", tool_use_id: m.toolCallId, content: m.content.map((c) => c.text).join("\n"), is_error: m.isError };
        const last = messages.at(-1);
        if (last?.role === "user" && Array.isArray(last.content) && last.content[0]?.type === "tool_result") last.content.push(block);
        else messages.push({ role: "user", content: [block] });
      }
    }
    const level = THINKING_LEVELS.find((l) => l.id === this.effectiveThinking());
    const system = [{ type: "text", text: SYSTEM_PROMPT, cache_control: { type: "ephemeral" } }];
    for (const f of this.workspace.contextFiles) system.push({ type: "text", text: `<!-- ${f.path} -->\n…` });
    return {
      model: this.model.id,
      max_tokens: 16_384 + (level?.budget ?? 0),
      stream: true,
      ...(level && level.budget ? { thinking: { type: "enabled", budget_tokens: level.budget } } : {}),
      system,
      tools: TOOLS.map((t) => ({ name: t.name, description: t.description, input_schema: t.parameters })),
      messages,
    };
  }

  // 根据当前上下文生成一份“像真的一样”的 usage：前缀命中缓存，新增部分写入缓存
  usageFor(message) {
    const prompt = (this.contextTokens() ?? this.estimateBreakdown().total) - estimateTokens(message);
    const cacheRead = Math.min(this.cachedPrefix || (this.history ? prompt - 900 : 0), prompt);
    const input = Math.min(240, prompt - cacheRead);
    const cacheWrite = prompt - cacheRead - input;
    this.cachedPrefix = prompt;
    return makeUsage(input, estimateTokens(message), cacheRead, cacheWrite);
  }

  async run(firstPrompt) {
    this.running = true;
    this.controller = new AbortController();
    const signal = this.controller.signal;
    this.lastResult = undefined;
    this.emit({ type: "agent_start" });
    let partial = null;
    let unanswered = [];
    try {
      this.pushUser(firstPrompt);
      let script = firstPrompt === DEMO_PROMPT ? demoScript() : genericScript(firstPrompt);
      while (true) {
        const step = script.next(this.lastResult);
        if (step.done) {
          // 循环结束前：先处理插话，再处理追加（pi 的顺序）
          const queued = this.steerQueue.shift() ?? this.followQueue.shift();
          if (queued === undefined) break;
          this.pushUser(queued);
          script = genericScript(queued);
          continue;
        }
        const turn = step.value;
        this.turnNo += 1;
        this.emit({ type: "turn_start" });
        this.emit({ type: "request_sent", turn: this.turnNo, provider: this.model.provider, body: this.buildRequest() });
        await sleep(380, signal);

        partial = { role: "assistant", content: [], api: "anthropic-messages", provider: this.model.provider, model: this.model.id, thinkingLevel: this.effectiveThinking(), usage: makeUsage(0, 0, 0, 0), stopReason: "pending", timestamp: Date.now() };
        this.emit({ type: "message_start", message: { ...partial, content: [] } });
        for (const block of turn.blocks) {
          if (block.type === "thinking" && this.effectiveThinking() === "off") continue;
          await this.streamBlock(partial, block, signal);
        }
        partial.stopReason = turn.blocks.some((b) => b.type === "toolCall") ? "toolUse" : "stop";
        const finished = partial;
        partial = null;
        this.messages.push(finished);
        finished.usage = this.usageFor(finished);
        const u = finished.usage;
        this.lastUsage = { tokens: u.input + u.output + u.cacheRead + u.cacheWrite, index: this.messages.length - 1, turn: this.turnNo };
        this.unknownAfterCompaction = false;
        this.emit({ type: "message_end", message: finished });
        this.emitContext();

        const toolCalls = finished.content.filter((c) => c.type === "toolCall");
        unanswered = [...toolCalls];
        const results = [];
        for (const call of toolCalls) {
          const result = await this.runTool(call, turn.tools[call.id], signal);
          unanswered = unanswered.filter((c) => c.id !== call.id);
          results.push(result);
        }
        if (results.length) this.emitContext();
        this.lastResult = results.map((r) => ({ id: r.toolCallId, isError: r.isError, denied: r.details?.denied }));
        this.emit({ type: "turn_end", message: finished, toolResults: results });

        if (this.steerQueue.length && toolCalls.length) {
          const text = this.steerQueue.shift();
          this.pushUser(text);
          script = genericScript(text);
        }
      }
    } catch (err) {
      if (!(err instanceof Aborted)) throw err;
      // 中断：保留已流出的部分，stopReason 记为 aborted；
      // 并为每个没有结果的 toolCall 补一条错误结果，否则下一次请求会被 provider 拒绝（400）。
      if (partial) {
        partial.stopReason = "aborted";
        partial.errorMessage = "Request was aborted";
        this.messages.push(partial);
        this.emit({ type: "message_end", message: partial });
        unanswered = partial.content.filter((c) => c.type === "toolCall");
      }
      if (this.pendingApproval) {
        this.emit({ type: "tool_approval_resolved", toolCallId: this.pendingApproval.toolCallId, decision: "aborted" });
        this.pendingApproval = null;
      }
      for (const call of unanswered) {
        const r = this.toolResult(call, [{ type: "text", text: "Tool execution was aborted." }], true, { aborted: true });
        this.emit({ type: "tool_execution_end", toolCallId: call.id, toolName: call.name, result: { content: r.content, details: r.details }, isError: true });
        this.emit({ type: "message_start", message: r });
        this.emit({ type: "message_end", message: r });
      }
      const lastAssistant = [...this.messages].reverse().find((m) => m.role === "assistant");
      this.emit({ type: "turn_end", message: lastAssistant, toolResults: [] });
      this.emitContext();
    } finally {
      this.running = false;
      this.controller = null;
      this.steerQueue = [];
      this.followQueue = [];
      this.emit({ type: "agent_end", messages: this.messages });
    }
    // 超过阈值自动压缩（pi：contextTokens > contextWindow - reserveTokens）
    const tokens = this.contextTokens();
    if (tokens != null && tokens > this.model.contextWindow - COMPACTION.reserveTokens) this.compact("threshold");
  }

  pushUser(text) {
    const msg = { role: "user", content: text, timestamp: Date.now() };
    this.messages.push(msg);
    this.emit({ type: "message_start", message: msg });
    this.emit({ type: "message_end", message: msg });
  }

  async streamBlock(partial, block, signal) {
    const index = partial.content.length;
    const kind = block.type === "toolCall" ? "toolcall" : block.type;
    if (block.type === "text") partial.content.push({ type: "text", text: "" });
    if (block.type === "thinking") partial.content.push({ type: "thinking", thinking: "", thinkingSignature: "EpkB…(opaque)" });
    if (block.type === "toolCall") partial.content.push({ type: "toolCall", id: block.id, name: block.name, arguments: {} });
    this.emit({ type: "message_update", assistantMessageEvent: { type: `${kind}_start`, contentIndex: index, ...(block.type === "toolCall" ? { id: block.id, name: block.name } : {}) } });

    const full = block.type === "toolCall" ? JSON.stringify(block.arguments) : block.text;
    const step = block.type === "toolCall" ? 9 : 3;
    for (let i = 0; i < full.length; i += step) {
      await sleep(block.type === "thinking" ? 14 : 22, signal);
      const delta = full.slice(i, i + step);
      const c = partial.content[index];
      if (block.type === "text") c.text += delta;
      else if (block.type === "thinking") c.thinking += delta;
      this.emit({ type: "message_update", assistantMessageEvent: { type: `${kind}_delta`, contentIndex: index, delta } });
    }
    if (block.type === "toolCall") {
      partial.content[index].arguments = block.arguments;
      this.emit({ type: "message_update", assistantMessageEvent: { type: "toolcall_end", contentIndex: index, toolCall: partial.content[index] } });
    } else {
      this.emit({ type: "message_update", assistantMessageEvent: { type: `${kind}_end`, contentIndex: index, content: full } });
    }
  }

  async runTool(call, plan, signal) {
    // 审批（goPi 扩展）：agent 在 beforeToolCall 钩子里阻塞，等待 POST /approve
    if (NEEDS_APPROVAL.has(call.name) && !this.alwaysAllow.has(call.name)) {
      this.emit({ type: "tool_approval_request", toolCallId: call.id, toolName: call.name, args: call.arguments });
      const decision = await new Promise((resolve, reject) => {
        this.pendingApproval = { toolCallId: call.id, resolve };
        signal.addEventListener("abort", () => reject(new Aborted()), { once: true });
      });
      this.pendingApproval = null;
      this.emit({ type: "tool_approval_resolved", toolCallId: call.id, decision });
      if (decision === "always") this.alwaysAllow.add(call.name);
      if (decision === "deny") {
        const r = this.toolResult(call, [{ type: "text", text: "The user denied this tool call." }], true, { denied: true });
        this.emit({ type: "tool_execution_end", toolCallId: call.id, toolName: call.name, result: { content: r.content, details: r.details }, isError: true });
        this.emit({ type: "message_start", message: r });
        this.emit({ type: "message_end", message: r });
        return r;
      }
    }
    const started = performance.now();
    this.emit({ type: "tool_execution_start", toolCallId: call.id, toolName: call.name, args: call.arguments });
    let output = "";
    for (const [ms, chunk] of plan.stream ?? []) {
      await sleep(ms, signal);
      output += chunk;
      this.emit({ type: "tool_execution_update", toolCallId: call.id, toolName: call.name, args: call.arguments, partialResult: { content: [{ type: "text", text: output }] } });
    }
    await sleep(plan.delay ?? 120, signal);
    const r = this.toolResult(call, plan.content, !!plan.isError, plan.details);
    this.emit({ type: "tool_execution_end", toolCallId: call.id, toolName: call.name, result: { content: r.content, details: r.details }, isError: r.isError, durationMs: Math.round(performance.now() - started) });
    this.emit({ type: "message_start", message: r });
    this.emit({ type: "message_end", message: r });
    return r;
  }

  toolResult(call, content, isError, details) {
    const r = { role: "toolResult", toolCallId: call.id, toolName: call.name, content, details, isError, timestamp: Date.now() };
    this.messages.push(r);
    return r;
  }
}

// ---------- 剧本：每个 yield 是一轮 assistant 回复，以及其中工具的模拟执行结果 ----------

function* demoScript() {
  const readme = "# pi-go\n\n一个用 Go 写的 coding agent，用来学习 agent 架构。\n\n## 运行\n\n    go run ./cmd/gopi\n";
  yield {
    blocks: [
      { type: "thinking", text: "用户要改项目名并验证编译。先读 README，确认现在写的名字和上下文，不要凭空猜。" },
      { type: "text", text: "我先看看 README 现在的内容。" },
      { type: "toolCall", id: "toolu_01", name: "read", arguments: { path: "README.md" } },
    ],
    tools: {
      toolu_01: {
        delay: 90,
        content: [{ type: "text", text: readme }],
        details: { kind: "read", path: "README.md", lines: readme.split("\n").slice(0, -1) },
      },
    },
  };

  const r2 = yield {
    blocks: [
      { type: "text", text: "README 第一行写的是 `pi-go`，我把它改成 `goPi`。" },
      { type: "toolCall", id: "toolu_02", name: "edit", arguments: { path: "README.md", oldText: "# pi-go", newText: "# goPi" } },
    ],
    tools: {
      toolu_02: {
        delay: 140,
        content: [{ type: "text", text: "Successfully replaced text in README.md." }],
        details: {
          kind: "diff", path: "README.md", additions: 1, deletions: 1,
          hunks: [{ header: "@@ -1,3 +1,3 @@", lines: [["-", "# pi-go"], ["+", "# goPi"], [" ", ""], [" ", "一个用 Go 写的 coding agent，用来学习 agent 架构。"]] }],
        },
      },
    },
  };
  if (r2?.[0]?.denied) {
    yield { blocks: [{ type: "text", text: "好的，那我先不改 README。需要的话告诉我改成什么名字。" }], tools: {} };
    return;
  }

  yield {
    blocks: [
      { type: "thinking", text: "改动只有一行，但还是要跑一遍编译和 vet，确认没有别处引用旧名字。" },
      { type: "text", text: "改好了。接下来编译并跑一遍 vet，确认没有破坏任何东西。" },
      { type: "toolCall", id: "toolu_03", name: "bash", arguments: { command: "go build ./... && go vet ./..." } },
    ],
    tools: {
      toolu_03: {
        stream: [[420, "$ go build ./...\n"], [900, "$ go vet ./...\n"], [600, ""]],
        delay: 200,
        content: [{ type: "text", text: "$ go build ./...\n$ go vet ./...\n\n(exit code 0)" }],
        details: { kind: "bash", exitCode: 0 },
      },
    },
  };

  yield {
    blocks: [
      {
        type: "text",
        text: "完成了：\n\n- `README.md` 第一行从 `# pi-go` 改成了 `# goPi`\n- `go build ./...` 和 `go vet ./...` 都通过，退出码为 0\n\n代码里没有其他地方引用旧名字，所以只改了这一处。",
      },
    ],
    tools: {},
  };
}

function* genericScript(text) {
  yield {
    blocks: [{ type: "text", text: `收到：「${text}」。\n\n（这是原型里的模拟回复。真实的 goPi 会把这条消息加进上下文，再请求模型。）` }],
    tools: {},
  };
}
