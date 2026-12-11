// 设置页面：模型服务商的列表（添加、编辑、删除），以及新会话的默认模型和思考强度。
//
// 对应 pi 的 models.json（自定义 provider：名称、协议、地址、key、模型列表）和 settings.json 的
// defaultProvider / defaultModel / defaultThinkingLevel，格式见 config/config.go。
// 每个会话用哪个模型不在这里选，在输入框的模型菜单里选（选的同时也会存成新会话的默认值）。
//
// 设置不走事件流：GET /api/settings 读，PUT/DELETE 改，每次修改的响应就是改完后的完整设置，直接换上。
// API key 只发不收：服务器只告诉我们"有没有 key、首尾几位、是不是从环境变量来的"，输入框留空表示不改。

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Check, Cpu, Download, FileText, FolderOpen, Pencil, Plus, RefreshCw, Server, Sparkles, Trash2, X } from "lucide-react";
import { api, type ApprovalMode, type ModelConfig, type ProviderInfo, type ProviderUpdate, type Settings, type SystemPromptPreset, type SystemPromptsResponse, type ThinkingLevel } from "../api";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./beui/components/motion/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./beui/components/motion/tabs";
import { cn } from "./beui/lib/utils";
import { btn, Combobox, Field, help, NumberInput, primaryBtn, SecretInput, Switch, type Option } from "./form";

const THINKING: { value: ThinkingLevel; label: string }[] = [
  { value: "off", label: "关闭" },
  { value: "low", label: "低（low）" },
  { value: "medium", label: "中（medium）" },
  { value: "high", label: "高（high）" },
  { value: "xhigh", label: "很高（xhigh）" },
];

// 两种线上协议。goPi 没有厂商目录：任何兼容端点都可以，只要它说这两种协议之一。
// path 是请求发到的路径（拼在接口地址后面），bases 是接口地址的候选值（只是建议）。
const APIS: Record<string, { label: string; short: string; path: string; bases: Option[] }> = {
  "anthropic-messages": {
    label: "Anthropic Messages",
    short: "Messages",
    path: "/v1/messages",
    bases: [
      { value: "https://api.anthropic.com", hint: "Anthropic" },
      { value: "https://api.deepseek.com/anthropic", hint: "DeepSeek" },
    ],
  },
  "openai-responses": {
    label: "OpenAI Responses",
    short: "Responses",
    path: "/responses",
    bases: [
      { value: "https://api.openai.com/v1", hint: "OpenAI" },
      { value: "https://api.deepseek.com", hint: "DeepSeek" },
      { value: "http://127.0.0.1:11434/v1", hint: "本机 Ollama" },
    ],
  },
};

// 新建服务商时的模板：填好名称、协议、地址和几个常用模型，key 还是要自己填。
const PRESETS: { id: string; name: string; api: string; baseUrl: string; models: ModelConfig[] }[] = [
  {
    id: "anthropic",
    name: "Anthropic",
    api: "anthropic-messages",
    baseUrl: "https://api.anthropic.com",
    models: [
      { id: "claude-opus-5-5", reasoning: true, input: ["text", "image"], contextWindow: 200000 },
      { id: "claude-sonnet-5-5", reasoning: true, input: ["text", "image"], contextWindow: 200000 },
      { id: "claude-haiku-5-5", reasoning: true, input: ["text", "image"], contextWindow: 200000 },
    ],
  },
  { id: "deepseek", name: "DeepSeek", api: "anthropic-messages", baseUrl: "https://api.deepseek.com/anthropic", models: [{ id: "deepseek-flash", reasoning: true }] },
  { id: "openai", name: "OpenAI", api: "openai-responses", baseUrl: "https://api.openai.com/v1", models: [{ id: "gpt-6", reasoning: true, input: ["text", "image"] }] },
  { id: "local", name: "本机模型", api: "openai-responses", baseUrl: "http://127.0.0.1:11434/v1", models: [] },
];

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

export type SettingsTab = "models" | "prompts";

const PROMPT_MODES: Record<SystemPromptPreset["mode"], { label: string; hint: string }> = {
  preamble: { label: "开场白 · 保留工具", hint: "替换默认开场白，保留 <tools> 和 <rules>" },
  replace: { label: "完整替换", hint: "替换开场白，不再生成 <tools> 和 <rules>" },
  append: { label: "追加指令", hint: "保留默认提示词，追加到 <addendum> 段" },
};

export function SettingsPage({
  demo,
  initialTab = "models",
  onSaved,
  onNotify,
  onClose,
}: {
  demo?: boolean;
  initialTab?: SettingsTab;
  onSaved: () => void;
  onNotify?: (text: string, kind?: "ok" | "error") => void;
  onClose: () => void;
}) {
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [settings, setSettings] = useState<Settings>();
  const [loadError, setLoadError] = useState<string>();
  // 正在编辑的服务商 ID；"new" 是新建。一次只开一个编辑器。
  const [editing, setEditing] = useState<string>();
  const [notice, setNotice] = useState<{ kind: "ok" | "error"; text: string }>();

  useEffect(() => {
    setTab(initialTab);
  }, [initialTab]);

  useEffect(() => {
    api.settings().then(setSettings).catch((e) => setLoadError(errText(e)));
  }, []);

  if (!settings) {
    return (
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-[820px] px-6 py-8">{loadError ? <p className="text-sm text-destructive">{loadError}</p> : <p className={help}>加载中…</p>}</div>
      </div>
    );
  }

  const applied = (s: Settings, text: string) => {
    setSettings(s);
    setNotice({ kind: "ok", text });
    onNotify?.(text, "ok");
    onSaved();
  };

  const failed = (text: string) => {
    setNotice({ kind: "error", text });
    onNotify?.(text, "error");
  };

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="@container mx-auto flex max-w-[820px] flex-col gap-6 px-6 py-8">
        <Tabs value={tab} onValueChange={(v) => setTab(v as SettingsTab)} variant="pill" className="flex flex-col gap-6">
          <header className="flex flex-col gap-4 border-b border-border pb-5">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="flex flex-col gap-1">
                <h2 className="text-xl font-semibold tracking-tight">工作区设置</h2>
                <p className={help}>管理模型服务商、默认推理参数与独立文件夹中的系统提示词预设。所有改动从下一条消息起生效。</p>
              </div>
              <TabsList aria-label="设置分区" className="flex-none">
                <TabsTrigger value="models" icon={<Cpu className="size-3.5" aria-hidden />}>
                  模型与默认
                </TabsTrigger>
                <TabsTrigger value="prompts" icon={<Sparkles className="size-3.5" aria-hidden />}>
                  系统提示词
                </TabsTrigger>
              </TabsList>
            </div>
            {demo && <p className={cn(help, "rounded-xl bg-muted/60 px-3.5 py-2.5 text-foreground/80")}>现在是演示模式（-demo），对话用的是内置的假模型，模型设置要在正常模式下才会用到。</p>}
            {!!settings.overrides?.length && (
              <p className={cn(help, "rounded-xl bg-muted/60 px-3.5 py-2.5")}>本次启动用了命令行参数 {settings.overrides.join("、")}：它们只影响这次启动，不会写进设置文件。</p>
            )}
          </header>

          <TabsContent value="models" className="flex flex-col gap-7">
            <DefaultsSection settings={settings} onApplied={applied} onError={failed} />

            <section className="flex flex-col gap-3" aria-labelledby="providers-title">
              <div className="flex items-end justify-between gap-3">
                <div className="flex flex-col gap-0.5">
                  <h3 id="providers-title" className="text-sm font-semibold text-foreground">
                    模型服务商
                  </h3>
                  <p className={help}>添加兼容 Anthropic Messages 或 OpenAI Responses 的端点与 API key。</p>
                </div>
                {notice && (
                  <p role="status" className={cn("flex items-center gap-1.5 text-xs", notice.kind === "ok" ? "text-success" : "text-destructive")}>
                    {notice.kind === "ok" && <Check className="size-3.5" aria-hidden />}
                    {notice.text}
                  </p>
                )}
              </div>

              {settings.providers.length === 0 && editing !== "new" && (
                <p className={cn(help, "rounded-2xl border border-dashed border-border px-4 py-6 text-center")}>还没有服务商：先添加一个，填上 API key。</p>
              )}

              {settings.providers.map((p) =>
                editing === p.id ? (
                  <ProviderEditor
                    key={p.id}
                    initial={p}
                    existingIds={settings.providers.map((q) => q.id)}
                    onCancel={() => setEditing(undefined)}
                    onSaved={(s) => {
                      setEditing(undefined);
                      applied(s, `已保存 ${p.name}`);
                    }}
                  />
                ) : (
                  <ProviderCard
                    key={p.id}
                    provider={p}
                    defaultModel={settings.defaultProvider === p.id ? settings.defaultModel : undefined}
                    onEdit={() => {
                      setEditing(p.id);
                      setNotice(undefined);
                    }}
                    onDelete={async () => {
                      try {
                        applied(await api.deleteProvider(p.id), `已删除 ${p.name}`);
                      } catch (e) {
                        failed(errText(e));
                      }
                    }}
                  />
                ),
              )}

              {editing === "new" ? (
                <ProviderEditor
                  existingIds={settings.providers.map((q) => q.id)}
                  onCancel={() => setEditing(undefined)}
                  onSaved={(s, name) => {
                    setEditing(undefined);
                    applied(s, `已添加 ${name}`);
                  }}
                />
              ) : (
                <button
                  type="button"
                  onClick={() => {
                    setEditing("new");
                    setNotice(undefined);
                  }}
                  className="flex h-13 items-center justify-center gap-2 rounded-2xl border border-dashed border-(--color-border-strong) text-sm text-muted-foreground outline-none transition-colors hover:border-ring hover:bg-muted/40 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <Plus className="size-4" aria-hidden /> 添加模型服务商
                </button>
              )}
            </section>
          </TabsContent>

          <TabsContent value="prompts" className="flex flex-col gap-6">
            <SystemPromptsSection settings={settings} onApplied={applied} onError={failed} />
          </TabsContent>
        </Tabs>

        <footer className="flex flex-wrap items-end justify-between gap-3 border-t border-border pt-4">
          <p className={cn(help, "font-mono text-xs")}>
            <span className="font-sans">设置文件：</span>
            {settings.path}
            <br />
            <span className="font-sans">key 可以直接填，也可以写成 $环境变量名（用的时候才读，不写进文件）。</span>
          </p>
          <button className={cn(btn, "border-transparent text-muted-foreground hover:text-foreground")} type="button" onClick={onClose}>
            返回对话
          </button>
        </footer>
      </div>
    </div>
  );
}

/** 系统提示词预设选择与预览：扫描 system-prompts/*.md，选中即保存到 settings.json 并于下一条消息生效。 */
function SystemPromptsSection({
  settings,
  onApplied,
  onError,
}: {
  settings: Settings;
  onApplied: (s: Settings, text: string) => void;
  onError: (text: string) => void;
}) {
  const [data, setData] = useState<SystemPromptsResponse>();
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string>();
  const [previewId, setPreviewId] = useState<string>();

  const refresh = useCallback(async (showToast?: boolean) => {
    setLoading(true);
    try {
      const res = await api.systemPrompts();
      setData(res);
      setPreviewId((prev) => (prev && res.presets.some((p) => p.id === prev) ? prev : res.active || res.presets[0]?.id));
      if (showToast) onApplied(settings, `已重新扫描，发现 ${res.presets.length} 份系统提示词`);
    } catch (e) {
      onError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [onApplied, onError, settings]);

  useEffect(() => {
    void refresh(false);
    // 仅在首次挂载时扫描一次；手动点"重新扫描"再刷新
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const activeId = settings.systemPrompt || data?.active || "default";
  const presets = data?.presets ?? [];
  const preview = presets.find((p) => p.id === previewId) ?? presets.find((p) => p.id === activeId) ?? presets[0];

  const selectPreset = async (preset: SystemPromptPreset) => {
    setPreviewId(preset.id);
    if (preset.id === activeId && settings.systemPrompt === preset.id) return;
    setBusyId(preset.id);
    try {
      const next = await api.saveDefaults({ systemPrompt: preset.id });
      setData((prev) => (prev ? { ...prev, active: preset.id } : prev));
      onApplied(next, `系统提示词已切换为「${preset.name}」`);
    } catch (e) {
      onError(errText(e));
    } finally {
      setBusyId(undefined);
    }
  };

  return (
    <section className="flex flex-col gap-5" aria-labelledby="prompts-title">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h3 id="prompts-title" className="text-sm font-semibold text-foreground">
            系统提示词预设（Markdown）
          </h3>
          <p className={help}>
            将 <code className="font-mono text-xs">.md</code> 文件放入 <code className="font-mono text-xs">system-prompts/</code> 文件夹即可自动发现；切换后从下一条消息起生效。
          </p>
        </div>
        <button type="button" className={cn(btn, "h-8 px-3")} disabled={loading} onClick={() => void refresh(true)}>
          <RefreshCw className={cn("size-3.5", loading && "animate-spin")} aria-hidden />
          重新扫描
        </button>
      </div>

      {data?.overridden && (
        <p className={cn(help, "rounded-xl border border-warning/30 bg-warning/10 px-3.5 py-2.5 text-foreground")}>
          本次启动指定了命令行 <code className="font-mono text-xs">-system-prompt</code>，它会优先生效；去掉该参数后将使用这里选中的预设。
        </p>
      )}

      {loading && !data ? (
        <p className={help}>正在扫描系统提示词目录…</p>
      ) : presets.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-border px-5 py-8 text-center">
          <FileText className="mx-auto mb-2 size-6 text-muted-foreground/60" aria-hidden />
          <p className="text-sm font-medium">还没有发现系统提示词文件</p>
          <p className={cn(help, "mt-1")}>在项目的 <code className="font-mono text-xs">system-prompts/</code> 目录创建 <code className="font-mono text-xs">.md</code> 文件后点击「重新扫描」。</p>
        </div>
      ) : (
        <div className="grid gap-3 @xl:grid-cols-2" role="radiogroup" aria-label="系统提示词列表">
          {presets.map((p) => {
            const isActive = p.id === activeId;
            const isInspecting = preview?.id === p.id;
            const modeMeta = PROMPT_MODES[p.mode] ?? PROMPT_MODES.preamble;
            return (
              <button
                key={p.id}
                type="button"
                role="radio"
                aria-checked={isActive}
                disabled={busyId === p.id}
                onClick={() => void selectPreset(p)}
                className={cn(
                  "ws-preset-card group flex flex-col gap-2.5 rounded-2xl border px-4 py-3.5 text-left outline-none transition-all focus-visible:ring-2 focus-visible:ring-ring",
                  isActive
                    ? "border-primary/70 bg-primary/[0.06] shadow-[0_0_0_1px_color-mix(in_oklab,var(--primary)_25%,transparent)]"
                    : isInspecting
                      ? "border-(--color-border-strong) bg-card/80"
                      : "border-border bg-card/40 hover:border-(--color-border-strong) hover:bg-card/70",
                )}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span
                      className={cn(
                        "flex size-4 flex-none items-center justify-center rounded-full border transition-colors",
                        isActive ? "border-primary bg-primary text-primary-foreground" : "border-(--color-border-strong) bg-background",
                      )}
                      aria-hidden
                    >
                      {isActive && <Check className="size-2.5 stroke-[3]" />}
                    </span>
                    <span className="truncate text-sm font-semibold text-foreground">{p.name}</span>
                  </div>
                  <span className="flex flex-none items-center gap-1">
                    <span className="rounded-md bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground" title={modeMeta.hint}>
                      {modeMeta.label}
                    </span>
                    <span className="rounded-md border border-border px-1.5 py-0.5 text-[11px] text-muted-foreground">{p.source === "global" ? "全局" : "项目"}</span>
                  </span>
                </div>
                <p className="line-clamp-2 text-xs leading-relaxed text-muted-foreground">{p.description || "无说明"}</p>
                <div className="mt-auto flex items-center justify-between gap-2 pt-0.5">
                  <span className="truncate font-mono text-[11px] text-muted-foreground/80">{p.id}.md</span>
                  {isActive && <span className="text-[11px] font-medium text-primary">当前生效</span>}
                </div>
              </button>
            );
          })}
        </div>
      )}

      {preview && (
        <div className="flex flex-col gap-2.5 rounded-2xl border border-border bg-card/40 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-2.5">
            <div className="flex min-w-0 items-center gap-2">
              <FileText className="size-4 flex-none text-muted-foreground" aria-hidden />
              <span className="text-sm font-medium">{preview.name}</span>
              <span className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{preview.id}.md</span>
            </div>
            <span className="truncate font-mono text-[11px] text-muted-foreground" title={preview.filePath}>
              {preview.filePath}
            </span>
          </div>
          <pre className="max-h-64 overflow-y-auto whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-foreground/90">{preview.content}</pre>
        </div>
      )}

      {!!data?.dirs?.length && (
        <div className="flex flex-col gap-1.5 rounded-xl bg-muted/40 px-3.5 py-3 text-xs text-muted-foreground">
          <p className="flex items-center gap-1.5 font-medium text-foreground/80">
            <FolderOpen className="size-3.5" aria-hidden /> 扫描目录（按优先级从高到低）
          </p>
          <ul className="flex flex-col gap-0.5 font-mono text-[11px]">
            {data.dirs.map((d) => (
              <li key={d} className="truncate" title={d}>
                {d}
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

/** 新会话的默认模型和思考强度：选了就保存（PUT /api/settings）。 */
function DefaultsSection({ settings, onApplied, onError }: { settings: Settings; onApplied: (s: Settings, text: string) => void; onError: (text: string) => void }) {
  const models = settings.providers.flatMap((p) => p.models.map((m) => ({ value: `${p.id}/${m.id}`, label: `${p.name} · ${m.name || m.id}`, provider: p.id, model: m.id, reasoning: !!m.reasoning })));
  const current = `${settings.defaultProvider}/${settings.defaultModel}`;
  const reasoning = models.find((m) => m.value === current)?.reasoning ?? true;
  const save = async (u: Parameters<typeof api.saveDefaults>[0], text: string) => {
    try {
      onApplied(await api.saveDefaults(u), text);
    } catch (e) {
      onError(errText(e));
    }
  };
  return (
    <section className="flex flex-col gap-3" aria-labelledby="defaults-title">
      <div className="flex flex-col gap-0.5">
        <h3 id="defaults-title" className="text-sm font-semibold text-foreground">
          新会话默认值与行为
        </h3>
        <p className={help}>新会话默认使用的模型、思考强度，以及上下文压缩与自动重试开关。</p>
      </div>
      <div className="flex flex-col gap-5 rounded-2xl border border-border bg-card/40 p-5">
        <div className="grid gap-5 @xl:grid-cols-[minmax(0,1fr)_14rem]">
        <Field id="set-default-model" label="默认模型" asGroup help="在输入框里给某个会话换模型时，这里也会跟着变成那个模型。">
          {() =>
            models.length ? (
              <Select
                value={current}
                onValueChange={(v) => {
                  const m = models.find((x) => x.value === v);
                  if (m) save({ defaultProvider: m.provider, defaultModel: m.model }, `默认模型改为 ${m.label}`);
                }}
              >
                <SelectTrigger className="h-9 min-w-0 py-0">
                  <SelectValue placeholder="选择模型" className="min-w-0 truncate text-left" />
                </SelectTrigger>
                <SelectContent className="max-h-72 overflow-y-auto">
                  {models.map((m) => (
                    <SelectItem key={m.value} value={m.value}>
                      {m.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : (
              <p className={cn(help, "flex h-9 items-center rounded-xl border border-dashed border-border px-3")}>先在下面添加服务商和模型</p>
            )
          }
        </Field>
        <Field id="set-default-thinking" label="思考强度" asGroup help={reasoning ? "思考越多，回答越慢、用的 token 越多。" : "默认模型不支持思考参数。"}>
          {() => (
            <Select
              value={settings.defaultThinkingLevel}
              disabled={!reasoning}
              onValueChange={(v) => save({ defaultThinkingLevel: v as ThinkingLevel }, `默认思考强度改为 ${v}`)}
            >
              <SelectTrigger className="h-9 py-0">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {THINKING.map((t) => (
                  <SelectItem key={t.value} value={t.value}>
                    {t.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        </Field>
      </div>
        <div className="flex flex-col divide-y divide-border border-t border-border pt-2">
          <div className="flex items-start justify-between gap-4 py-3 text-sm">
            <span>
              <span className="font-medium">自动压缩</span>
              <span className={cn(help, "block")}>上下文快满时，把较早的对话总结成摘要（pi 的 compaction.enabled）。关掉后只能手动压缩；模型报"上下文超长"时这一轮会失败。</span>
            </span>
            <Switch checked={settings.autoCompaction} onChange={(v) => save({ autoCompaction: v }, v ? "已打开自动压缩" : "已关闭自动压缩")} label="自动压缩" />
          </div>
          <div className="flex items-start justify-between gap-4 py-3 text-sm">
            <span>
              <span className="font-medium">工具审批模式</span>
              <span className={cn(help, "block")}>
                默认模式下仅只读工具（read / grep / find / ls）免审批；Turbo 模式会跳过所有命令与文件修改的手动审批，请确认信任当前工作区。
              </span>
            </span>
            <div className="w-44 flex-none">
              <Select
                value={settings.approvalMode || "default"}
                onValueChange={(v) =>
                  save({ approvalMode: v as ApprovalMode }, v === "turbo" ? "已切换为 Turbo 模式（全部自动放行）" : "已切换为默认审批模式")
                }
              >
                <SelectTrigger className="h-9 py-0">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="default">默认（白名单外审批）</SelectItem>
                  <SelectItem value="turbo">Turbo（全部自动允许）</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
          <div className="flex items-start justify-between gap-4 pt-3 text-sm">
            <span>
              <span className="font-medium">自动重试</span>
              <span className={cn(help, "block")}>遇到 429、529、网络中断这类临时错误时，等一会儿自动再试，最多 3 次（pi 的 retry.enabled）。</span>
            </span>
            <Switch checked={settings.autoRetry} onChange={(v) => save({ autoRetry: v }, v ? "已打开自动重试" : "已关闭自动重试")} label="自动重试" />
          </div>
        </div>
      </div>
    </section>
  );
}

/** 一个服务商的卡片：名字、协议、key 状态，下面是地址和模型；右边是编辑、删除（点两下才删）。 */
function ProviderCard({ provider: p, defaultModel, onEdit, onDelete }: { provider: ProviderInfo; defaultModel?: string; onEdit: () => void; onDelete: () => void }) {
  const [confirming, setConfirming] = useState(false);
  useEffect(() => {
    if (!confirming) return;
    const t = window.setTimeout(() => setConfirming(false), 4000);
    return () => window.clearTimeout(t);
  }, [confirming]);

  const status = p.keyError
    ? { ok: false, text: p.keyError }
    : p.hasApiKey
      ? { ok: true, text: p.apiKeyEnv ? `key 来自 $${p.apiKeyEnv}` : `已配置 key ${p.apiKeyHint ?? ""}` }
      : { ok: false, text: p.apiKeyEnv ? `环境变量 $${p.apiKeyEnv} 是空的` : "缺 API key" };

  return (
    <article className="flex flex-col gap-3 rounded-2xl border border-border px-5 py-4" aria-label={p.name}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h4 className="text-[15px] font-semibold">{p.name}</h4>
        <span className="rounded-md border border-border px-1.5 py-0.5 text-xs text-muted-foreground" title={APIS[p.api]?.label ?? p.api}>
          {APIS[p.api]?.short ?? p.api}
        </span>
        {p.transient && <span className="rounded-md bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">命令行参数</span>}
        <span className={cn("flex min-w-0 items-center gap-1.5 text-xs", status.ok ? "text-success" : "text-destructive")}>
          <span className={cn("size-2 flex-none rounded-full", status.ok ? "bg-success" : "bg-destructive")} aria-hidden />
          <span className="truncate font-mono">{status.text}</span>
        </span>
        {!p.transient && (
          <span className="ml-auto flex items-center gap-1">
            <button type="button" className={cn(btn, "h-8 px-3")} onClick={onEdit}>
              <Pencil className="size-3.5" aria-hidden /> 编辑
            </button>
            <button
              type="button"
              className={cn(btn, "h-8 border-transparent px-3", confirming ? "bg-destructive text-white hover:bg-destructive/90" : "text-destructive hover:bg-destructive/10")}
              onClick={() => (confirming ? onDelete() : setConfirming(true))}
            >
              <Trash2 className="size-3.5" aria-hidden /> {confirming ? "确认删除" : "删除"}
            </button>
          </span>
        )}
      </div>
      <p className="truncate font-mono text-xs text-muted-foreground" title={p.baseUrl}>
        {p.baseUrl}
      </p>
      {p.models.length ? (
        <ul className="flex flex-wrap gap-1.5" aria-label="模型">
          {p.models.map((m) => (
            <li key={m.id} className={cn("flex items-center gap-1.5 rounded-lg bg-muted/70 px-2 py-1 font-mono text-xs", m.id === defaultModel ? "text-foreground" : "text-muted-foreground")}>
              {m.name || m.id}
              {m.id === defaultModel && <span className="rounded bg-primary/15 px-1 font-sans text-[11px] text-primary">默认</span>}
            </li>
          ))}
        </ul>
      ) : (
        <p className={help}>还没有模型：点"编辑"添加。</p>
      )}
    </article>
  );
}

type ModelRow = { key: number; id: string; name: string; reasoning: boolean; image: boolean; contextWindow: string; maxTokens: string };

let rowKey = 0;
const toRow = (m: ModelConfig): ModelRow => ({
  key: ++rowKey,
  id: m.id,
  name: m.name ?? "",
  reasoning: !!m.reasoning,
  image: !!m.input?.includes("image"),
  contextWindow: m.contextWindow ? String(m.contextWindow) : "",
  maxTokens: m.maxTokens ? String(m.maxTokens) : "",
});

/** "DeepSeek 2" → "deepseek-2"：新建服务商时从名字生成 ID（ID 写进设置文件和会话文件，创建后不能改）。 */
function slug(name: string, taken: string[]) {
  const base =
    name
      .toLowerCase()
      .replace(/[^a-z0-9._-]+/g, "-")
      .replace(/^[-._]+|[-._]+$/g, "")
      .slice(0, 32) || "custom";
  let id = base;
  for (let i = 2; taken.includes(id); i++) id = `${base}-${i}`;
  return id;
}

/** 编辑或新建一个服务商。保存时整个替换（PUT /api/settings/providers/{id}）。 */
function ProviderEditor({ initial, existingIds, onCancel, onSaved }: { initial?: ProviderInfo; existingIds: string[]; onCancel: () => void; onSaved: (s: Settings, name: string) => void }) {
  const isNew = !initial;
  const [name, setName] = useState(initial?.name ?? "");
  const [id, setId] = useState(initial?.id ?? "");
  const [idTouched, setIdTouched] = useState(false);
  const [apiType, setApiType] = useState(initial?.api ?? "anthropic-messages");
  const [baseUrl, setBaseUrl] = useState(initial?.baseUrl ?? "");
  const [apiKey, setApiKey] = useState("");
  const [clearKey, setClearKey] = useState(false);
  const [rows, setRows] = useState<ModelRow[]>(() => (initial?.models.length ? initial.models.map(toRow) : [toRow({ id: "", reasoning: true })]));
  const [found, setFound] = useState<ModelConfig[]>();
  const [discovering, setDiscovering] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // 获取模型列表的错误单独放在那两个按钮下面，和保存的错误分开：它不影响保存，也不该挤在保存按钮旁边。
  const [discoverError, setDiscoverError] = useState<string>();
  const first = useRef<HTMLInputElement>(null);

  useEffect(() => {
    document.getElementById(isNew ? "pe-name" : "pe-key")?.focus();
  }, [isNew]);

  const takenIds = existingIds.filter((x) => x !== initial?.id);
  const effectiveId = isNew && !idTouched ? slug(name, takenIds) : id;

  const applyPreset = (p: (typeof PRESETS)[number]) => {
    setName(p.name);
    setIdTouched(false);
    setApiType(p.api);
    setBaseUrl(p.baseUrl);
    setRows(p.models.length ? p.models.map(toRow) : [toRow({ id: "", reasoning: true })]);
    setFound(undefined);
    setError(undefined);
    setDiscoverError(undefined);
  };

  const setRow = (key: number, patch: Partial<ModelRow>) => setRows((rs) => rs.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  const addModels = (ms: ModelConfig[]) =>
    setRows((rs) => {
      const kept = rs.filter((r) => r.id.trim());
      const have = new Set(kept.map((r) => r.id.trim()));
      return [...kept, ...ms.filter((m) => !have.has(m.id)).map((m) => toRow({ reasoning: true, ...m }))];
    });

  const discover = async () => {
    setDiscovering(true);
    setDiscoverError(undefined);
    try {
      const { models } = await api.discoverModels({ providerId: initial?.id, api: apiType, baseUrl, apiKey });
      setFound(models);
      if (!models.length) setDiscoverError("接口返回的模型列表是空的。");
    } catch (e) {
      setFound(undefined);
      setDiscoverError(errText(e));
    } finally {
      setDiscovering(false);
    }
  };

  const save = async () => {
    const models = rows
      .filter((r) => r.id.trim())
      .map((r): ModelConfig => ({
        id: r.id.trim(),
        name: r.name.trim() || undefined,
        reasoning: r.reasoning,
        // 不能看图时不写 input（和 pi 一样，默认只收文字）。
        input: r.image ? ["text", "image"] : undefined,
        contextWindow: Number(r.contextWindow) || undefined,
        maxTokens: Number(r.maxTokens) || undefined,
      }));
    const u: ProviderUpdate = { name: name.trim() || effectiveId, api: apiType, baseUrl, models, apiKey: apiKey.trim() || undefined, clearApiKey: clearKey || undefined };
    setBusy(true);
    setError(undefined);
    try {
      onSaved(await api.putProvider(effectiveId, u), u.name);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const keyPlaceholder = clearKey
    ? "保存后删除已保存的 key"
    : initial?.hasApiKey
      ? `已有 ${initial.apiKeyEnv ? "$" + initial.apiKeyEnv : initial.apiKeyHint ?? ""}，留空表示不修改`
      : "粘贴 API key，或写 $环境变量名";
  const have = new Set(rows.map((r) => r.id.trim()));

  return (
    <form
      className="flex flex-col gap-5 rounded-2xl border border-ring/60 bg-muted/20 px-5 py-5 shadow-sm"
      aria-label={isNew ? "添加模型服务商" : `编辑 ${initial?.name}`}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        if (!busy) save();
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape" && !e.defaultPrevented) onCancel();
      }}
    >
      <div className="flex items-center justify-between gap-3">
        <h4 className="flex items-center gap-2 text-[15px] font-semibold">
          <Server className="size-4 text-muted-foreground" aria-hidden />
          {isNew ? "添加模型服务商" : `编辑 ${initial?.name}`}
        </h4>
        <button type="button" onClick={onCancel} aria-label="取消" title="取消（Esc）" className="ws-icon-btn">
          <X className="size-4" aria-hidden />
        </button>
      </div>

      {isNew && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="mr-1 text-xs text-muted-foreground">从模板开始：</span>
          {PRESETS.map((p) => (
            <button key={p.id} type="button" onClick={() => applyPreset(p)} className="rounded-lg border border-border px-2.5 py-1 text-xs outline-none transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring">
              {p.name}
            </button>
          ))}
        </div>
      )}

      <div className="grid gap-5 @xl:grid-cols-2">
        <Field id="pe-name" label="名称">
          {(ids) => <input ref={first} className={controlCls} {...ids} value={name} onChange={(e) => setName(e.target.value)} placeholder="例如 DeepSeek" autoComplete="off" />}
        </Field>
        <Field id="pe-id" label="ID" help={isNew ? "写进设置文件和会话记录，创建后不能改。" : "创建后不能改。"}>
          {(ids) => (
            <input
              className={cn(controlCls, "font-mono")}
              {...ids}
              value={effectiveId}
              disabled={!isNew}
              onChange={(e) => {
                setIdTouched(true);
                setId(e.target.value.toLowerCase());
              }}
              spellCheck={false}
              autoComplete="off"
            />
          )}
        </Field>
      </div>

      <div className="grid gap-5 @xl:grid-cols-[14rem_minmax(0,1fr)]">
        <Field id="pe-api" label="接口协议" asGroup>
          {() => (
            <Select
              value={apiType}
              onValueChange={(v) => {
                // 地址还是旧协议的某个候选值时，顺手换成新协议对应的那个（同一家厂商的放在同一个位置）。
                const prev = APIS[apiType]?.bases.findIndex((b) => b.value === baseUrl.replace(/\/+$/, "")) ?? -1;
                const next = APIS[v]?.bases[prev];
                setApiType(v);
                if (prev >= 0 && next) setBaseUrl(next.value);
              }}
            >
              <SelectTrigger className="h-9 py-0">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {Object.entries(APIS).map(([k, a]) => (
                  <SelectItem key={k} value={k}>
                    {a.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        </Field>
        <Field
          id="pe-base"
          label="接口地址"
          help={
            <>
              请求发到 <code className="break-all rounded-md bg-muted px-1.5 py-0.5 font-mono text-xs text-foreground/80">{(baseUrl || "…").replace(/\/+$/, "")}{APIS[apiType]?.path ?? ""}</code>
            </>
          }
        >
          {(ids) => <Combobox {...ids} value={baseUrl} onChange={setBaseUrl} options={APIS[apiType]?.bases ?? []} mono placeholder="https://…" />}
        </Field>
      </div>

      <Field
        id="pe-key"
        label="API key"
        help={initial?.keyError ?? "保存在本机的设置文件里，不会显示在页面上，也不会写进仓库。"}
        aside={
          initial?.hasApiKey && !initial.apiKeyEnv ? (
            <button type="button" className={cn("text-xs underline-offset-2 hover:underline", clearKey ? "text-foreground" : "text-destructive")} onClick={() => setClearKey((c) => !c)}>
              {clearKey ? "不删除了" : "删除已保存的 key"}
            </button>
          ) : undefined
        }
      >
        {(ids) => (
          <SecretInput
            {...ids}
            value={apiKey}
            placeholder={keyPlaceholder}
            onChange={(v) => {
              setApiKey(v);
              if (v) setClearKey(false);
            }}
          />
        )}
      </Field>

      <ModelsEditor rows={rows} setRow={setRow} setRows={setRows} />

      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <button type="button" className={cn(btn, "h-8 px-3")} onClick={() => setRows((rs) => [...rs, toRow({ id: "", reasoning: true })])}>
            <Plus className="size-3.5" aria-hidden /> 添加模型
          </button>
          <button type="button" className={cn(btn, "h-8 px-3")} onClick={discover} disabled={discovering || !baseUrl.trim()} title="用上面的地址和 key 请求模型列表（GET /v1/models 或 /models）">
            <Download className="size-3.5" aria-hidden /> {discovering ? "获取中…" : "从接口获取模型列表"}
          </button>
        </div>
        {discoverError && (
          <p role="alert" className="break-words text-sm text-destructive">
            {discoverError}
          </p>
        )}
        {found && found.length > 0 && (
          <div className="flex flex-col gap-2 rounded-xl border border-border bg-background px-3 py-2.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs text-muted-foreground">接口上有 {found.length} 个模型，点一下加入列表：</span>
              <button type="button" className="text-xs text-primary hover:underline" onClick={() => addModels(found)}>
                全部加入
              </button>
            </div>
            <ul className="flex max-h-40 flex-wrap gap-1.5 overflow-y-auto">
              {found.map((m) => (
                <li key={m.id}>
                  <button
                    type="button"
                    disabled={have.has(m.id)}
                    onClick={() => addModels([m])}
                    className="flex items-center gap-1 rounded-lg border border-border px-2 py-1 font-mono text-xs outline-none transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring disabled:border-transparent disabled:bg-muted/60 disabled:text-muted-foreground"
                  >
                    {have.has(m.id) ? <Check className="size-3" aria-hidden /> : <Plus className="size-3" aria-hidden />}
                    {m.id}
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2 border-t border-border pt-4">
        <button className={primaryBtn} type="submit" disabled={busy}>
          <Check className="size-4" aria-hidden /> {busy ? "保存中…" : isNew ? "添加" : "保存"}
        </button>
        <button className={btn} type="button" onClick={onCancel}>
          取消
        </button>
        {error && (
          <p role="alert" className="min-w-0 flex-1 basis-60 break-words text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
    </form>
  );
}

const controlCls =
  "h-9 w-full rounded-xl border border-border bg-background px-3 text-sm text-foreground outline-none transition-colors placeholder:text-muted-foreground/70 hover:border-(--color-border-strong) focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30 disabled:opacity-50";

/** 模型列表：每行一个模型（ID、上下文窗口、最大输出、是否支持思考、能不能看图），空的数字用默认值。 */
function ModelsEditor({ rows, setRow, setRows }: { rows: ModelRow[]; setRow: (key: number, patch: Partial<ModelRow>) => void; setRows: (f: (rs: ModelRow[]) => ModelRow[]) => void }) {
  const cols = "grid grid-cols-[minmax(6rem,1fr)_5.25rem_5.25rem_2.75rem_2.75rem_2rem] items-center gap-2";
  const header: ReactNode[] = ["模型 ID", "上下文窗口", "最大输出", "思考", "看图", ""];
  return (
    <div className="flex flex-col gap-2" role="group" aria-labelledby="pe-models-label">
      <span id="pe-models-label" className="text-sm font-medium">
        模型
      </span>
      <div className="overflow-x-auto">
        <div className="flex min-w-[25rem] flex-col gap-1.5">
          <div className={cn(cols, "px-0.5 text-xs text-muted-foreground")} aria-hidden>
            {header.map((h, i) => (
              <span key={i}>{h}</span>
            ))}
          </div>
          {rows.map((r, i) => (
            <div key={r.key} className={cols}>
              <input
                className={cn(controlCls, "px-2.5 font-mono text-[13px]")}
                aria-label={`第 ${i + 1} 个模型的 ID`}
                value={r.id}
                placeholder="例如 deepseek-flash"
                onChange={(e) => setRow(r.key, { id: e.target.value })}
                spellCheck={false}
                autoComplete="off"
              />
              <NumberInput aria-label={`${r.id || "这个模型"}的上下文窗口`} value={r.contextWindow} onChange={(v) => setRow(r.key, { contextWindow: v })} placeholder="128000" min={4096} compact />
              <NumberInput aria-label={`${r.id || "这个模型"}的最大输出`} value={r.maxTokens} onChange={(v) => setRow(r.key, { maxTokens: v })} placeholder="16384" min={256} compact />
              <span className="flex justify-center">
                <Switch checked={r.reasoning} onChange={(v) => setRow(r.key, { reasoning: v })} label={`${r.id || "这个模型"}支持思考参数`} />
              </span>
              <span className="flex justify-center">
                <Switch checked={r.image} onChange={(v) => setRow(r.key, { image: v })} label={`${r.id || "这个模型"}能看图`} />
              </span>
              <button type="button" className="ws-icon-btn" aria-label={`删除模型 ${r.id}`} title="删除这个模型" onClick={() => setRows((rs) => rs.filter((x) => x.key !== r.key))}>
                <X className="size-4" aria-hidden />
              </button>
            </div>
          ))}
          {rows.length === 0 && <p className={help}>没有模型：这个服务商不会出现在模型菜单里。</p>}
        </div>
      </div>
      <p className={help}>单位都是 token。上下文窗口决定什么时候自动压缩，空着用 128000；最大输出空着用 16384。"看图"关着时，图片（贴进对话的、read 读到的）不会发给这个模型。请按服务商文档填写。</p>
    </div>
  );
}

/** 输入框模型菜单要用的列表：所有服务商下的模型。 */
export function useModelOptions(settings?: Settings) {
  return useMemo(
    () =>
      (settings?.providers ?? []).flatMap((p) =>
        p.models.map((m) => ({ value: `${p.id}/${m.id}`, provider: p.id, model: m.id, label: m.name || m.id, providerName: p.name, usable: p.hasApiKey, reasoning: !!m.reasoning })),
      ),
    [settings],
  );
}
