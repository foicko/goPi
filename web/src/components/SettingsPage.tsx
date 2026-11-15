// 设置页面：模型、接口协议、接口地址、API key、思考强度、最大输出、上下文窗口。
//
// 和对话不一样，设置不走事件流：GET /api/settings 读，PUT /api/settings 存，存完用响应刷新表单。
// API key 只发不收：服务器只告诉我们"有没有 key、首尾几位"，输入框留空表示不改。
//
// 控件：下拉选择用 beui 的 Select（motion/select.tsx），"可以随便填、也给几个候选"的字段用下面手写的
// Combobox（原生 <datalist> 的三角和弹层是浏览器画的，深色下很突兀，也没法换肤），开关用 Switch。

import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { api, type Settings, type SettingsUpdate, type ThinkingLevel } from "../api";
import { Check, ChevronDown, Eye, EyeOff } from "lucide-react";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./beui/components/motion/select";
import { cn } from "./beui/lib/utils";

// 表单控件的样式（beui 的 token）。圆角 12px、高 36px，和 beui Select 的触发按钮对齐。
const control =
  "h-9 w-full rounded-xl border border-border bg-background px-3 text-sm text-foreground outline-none transition-colors placeholder:text-muted-foreground/70 hover:border-(--color-border-strong) focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30 disabled:opacity-50";
const btn =
  "inline-flex h-9 items-center gap-1.5 rounded-xl border border-border px-3.5 text-sm outline-none transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50";
const help = "text-xs leading-relaxed text-muted-foreground";

const THINKING: { value: ThinkingLevel; label: string }[] = [
  { value: "off", label: "关闭" },
  { value: "low", label: "低（low）" },
  { value: "medium", label: "中（medium）" },
  { value: "high", label: "高（high）" },
  { value: "xhigh", label: "很高（xhigh）" },
];

type Option = { value: string; hint?: string };

// 两种线上协议。goPi 没有厂商目录：任何兼容端点都可以，只要它说这两种协议之一。
// path 是请求发到的路径（拼在接口地址后面），bases 是接口地址的候选值（只是建议）。
const APIS: Record<string, { label: string; path: string; bases: Option[] }> = {
  "anthropic-messages": {
    label: "Anthropic Messages",
    path: "/v1/messages",
    bases: [
      { value: "https://api.anthropic.com", hint: "Anthropic" },
      { value: "https://api.deepseek.com/anthropic", hint: "DeepSeek" },
    ],
  },
  "openai-responses": {
    label: "OpenAI Responses",
    path: "/responses",
    bases: [
      { value: "https://api.openai.com/v1", hint: "OpenAI" },
      { value: "https://api.deepseek.com", hint: "DeepSeek" },
    ],
  },
};

// 输入框的候选值：只是建议，可以填任何兼容的模型。
const MODEL_SUGGESTIONS: Option[] = [
  { value: "claude-opus-5-5", hint: "Anthropic" },
  { value: "claude-sonnet-5-5", hint: "Anthropic" },
  { value: "claude-haiku-5-5", hint: "Anthropic" },
  { value: "deepseek-flash", hint: "DeepSeek" },
  { value: "gpt-6", hint: "OpenAI" },
];

const KEY_SOURCE: Record<string, string> = { file: "设置文件", env: "环境变量 ANTHROPIC_API_KEY", flag: "命令行" };

type Form = { model: string; api: string; baseUrl: string; apiKey: string; reasoning: boolean; thinkingLevel: ThinkingLevel; maxTokens: string; contextWindow: string };

function toForm(s: Settings): Form {
  return { model: s.model, api: s.api, baseUrl: s.baseUrl, apiKey: "", reasoning: s.reasoning, thinkingLevel: s.thinkingLevel, maxTokens: String(s.maxTokens), contextWindow: String(s.contextWindow) };
}

/** 384000 → "≈ 384K"，1000000 → "≈ 1M"：数字输入框右侧的读数，省得数零。 */
function approx(raw: string): string {
  const n = Number(raw);
  if (!raw.trim() || !Number.isFinite(n) || n < 1000) return "";
  if (n >= 1_000_000) return `≈ ${+(n / 1_000_000).toFixed(2)}M`;
  return `≈ ${+(n / 1000).toFixed(1)}K`;
}

export function SettingsPage({ demo, onSaved, onClose }: { demo?: boolean; onSaved: () => void; onClose: () => void }) {
  const [saved, setSaved] = useState<Settings>();
  const [form, setForm] = useState<Form>();
  const [status, setStatus] = useState<{ kind: "ok" | "error"; text: string }>();
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api
      .settings()
      .then((s) => {
        setSaved(s);
        setForm(toForm(s));
      })
      .catch((e) => setStatus({ kind: "error", text: e instanceof Error ? e.message : String(e) }));
  }, []);

  if (!form || !saved) {
    return (
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-[640px] px-6 py-8">{status ? <p className="text-sm text-destructive">{status.text}</p> : <p className={help}>加载中…</p>}</div>
      </div>
    );
  }

  const set = <K extends keyof Form>(k: K, v: Form[K]) => {
    setForm({ ...form, [k]: v });
    setStatus(undefined);
  };

  // 只提交和已保存的值不同的字段：没动过的字段继续跟随环境变量或命令行。
  const changes = (): SettingsUpdate => {
    const u: SettingsUpdate = {};
    if (form.model.trim() !== saved.model) u.model = form.model;
    if (form.api !== saved.api) u.api = form.api;
    if (form.baseUrl.trim() !== saved.baseUrl) u.baseUrl = form.baseUrl;
    if (form.thinkingLevel !== saved.thinkingLevel) u.thinkingLevel = form.thinkingLevel;
    if (form.reasoning !== saved.reasoning) u.reasoning = form.reasoning;
    if (Number(form.maxTokens) !== saved.maxTokens) u.maxTokens = Number(form.maxTokens);
    if (Number(form.contextWindow) !== saved.contextWindow) u.contextWindow = Number(form.contextWindow);
    if (form.apiKey.trim()) u.apiKey = form.apiKey;
    return u;
  };
  const dirty = Object.keys(changes()).length > 0;

  const save = async (u: SettingsUpdate, okText: string) => {
    setBusy(true);
    try {
      const s = await api.saveSettings(u);
      setSaved(s);
      setForm((latest) => {
        if (!latest) return toForm(s);
        const next = toForm(s);
        for (const key of Object.keys(next) as (keyof Form)[]) {
          if (latest[key] !== form[key]) Object.assign(next, { [key]: latest[key] });
        }
        return next;
      });
      setStatus({ kind: "ok", text: okText });
      onSaved();
    } catch (e) {
      setStatus({ kind: "error", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  // 换协议时，如果接口地址还是旧协议的某个候选值，顺手换成新协议对应的那个（同一家厂商的放在同一个位置）。
  const changeApi = (api: string) => {
    const prev = APIS[form.api]?.bases.findIndex((b) => b.value === form.baseUrl.replace(/\/+$/, "")) ?? -1;
    const next = APIS[api];
    setForm({ ...form, api, baseUrl: prev >= 0 && next?.bases[prev] ? next.bases[prev].value : form.baseUrl });
    setStatus(undefined);
  };

  const keyPlaceholder = saved.hasApiKey ? `已有 ${saved.apiKeyHint ?? ""}，留空表示不修改` : "还没有 key，粘贴到这里";

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      {/* noValidate：不用浏览器自带的校验气泡，统一由服务器校验（config.Settings.Validate），错误显示在保存按钮旁边。 */}
      <form
        className="mx-auto flex max-w-[640px] flex-col gap-8 px-6 pt-8"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (dirty && !busy) save(changes(), "已保存，从下一条消息起生效。");
        }}
      >
        <header className="flex flex-col gap-1.5">
          <h2 className="text-lg font-semibold">模型设置</h2>
          <p className={help}>所有会话共用这一份设置。修改从下一条消息起生效，正在运行的回复不受影响。</p>
          {demo && <p className={cn(help, "rounded-xl bg-muted/60 px-3 py-2 text-foreground/80")}>现在是演示模式（-demo），对话用的是内置的假模型，这里的设置要在正常模式下才会用到。</p>}
          {!!saved.overrides?.length && (
            <p className={cn(help, "rounded-xl bg-muted/60 px-3 py-2")}>
              本次启动使用了 {saved.overrides.join("、")}。网页保存的值会更新当前会话后续请求和文件默认值。下次启动时，如果继续传入这些参数，仍以命令行参数为准。
            </p>
          )}
        </header>

        <Section title="模型与接口">
          <Field id="set-model" label="模型 ID" help="发给接口的 model 字段，例如 claude-opus-5-5 或 deepseek-flash。">
            {(ids) => <Combobox {...ids} value={form.model} onChange={(v) => set("model", v)} options={MODEL_SUGGESTIONS} />}
          </Field>

          <Field id="set-api" label="接口协议" help="会话中途可以换：旧回复里别的协议、别的模型才认得的部分（思考的签名、推理 item）会在发送前去掉。" asGroup>
            {() => (
              <Select value={form.api} onValueChange={changeApi}>
                <SelectTrigger className="h-9 py-0">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Object.entries(APIS).map(([id, a]) => (
                    <SelectItem key={id} value={id}>
                      {a.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </Field>

          <Field
            id="set-base"
            label="接口地址"
            help={
              <>
                请求发到 <code className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[11px] text-foreground/80">{(form.baseUrl || "…").replace(/\/+$/, "")}{APIS[form.api]?.path ?? ""}</code>
              </>
            }
          >
            {(ids) => <Combobox {...ids} value={form.baseUrl} onChange={(v) => set("baseUrl", v)} options={APIS[form.api]?.bases ?? []} mono />}
          </Field>

          <Field
            id="set-key"
            label="API key"
            help={
              <>
                {saved.hasApiKey ? <>当前的 key 来自{KEY_SOURCE[saved.apiKeySource ?? ""] ?? "未知来源"}。</> : <>没有 key 时发消息会直接失败。</>}
                填写后保存在本机的设置文件里，不会显示在页面上，也不会写进仓库。
              </>
            }
          >
            {(ids) => (
              <div className="flex gap-2">
                <SecretInput {...ids} value={form.apiKey} placeholder={keyPlaceholder} onChange={(v) => set("apiKey", v)} />
                {saved.apiKeySource === "file" && (
                  <button className={cn(btn, "flex-none text-destructive hover:bg-destructive/10")} type="button" disabled={busy} onClick={() => save({ clearApiKey: true }, "已删除设置文件里的 key。")}>
                    删除已保存的 key
                  </button>
                )}
              </div>
            )}
          </Field>
        </Section>

        <Section title="生成">
          <Field
            id="set-thinking"
            label="思考强度"
            asGroup
            aside={
              <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
                模型支持思考参数
                <Switch checked={form.reasoning} onChange={(v) => set("reasoning", v)} label="模型支持思考参数" />
              </label>
            }
            help={form.reasoning ? "思考越多，回答越慢、用的 token 越多。" : "已关闭：请求里不带思考参数（有些兼容端点不认这个参数）。"}
          >
            {() => (
              <Select value={form.thinkingLevel} onValueChange={(v) => set("thinkingLevel", v as ThinkingLevel)} disabled={!form.reasoning}>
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

          <div className="grid gap-6 sm:grid-cols-2">
            <Field id="set-max" label="最大输出 token" help="单条回复最多生成多少 token。">
              {(ids) => <NumberInput {...ids} value={form.maxTokens} onChange={(v) => set("maxTokens", v)} min={256} max={1000000} />}
            </Field>
            <Field id="set-window" label="上下文窗口（token）" help="接近上限时自动压缩。请按服务商文档填写。">
              {(ids) => <NumberInput {...ids} value={form.contextWindow} onChange={(v) => set("contextWindow", v)} min={4096} />}
            </Field>
          </div>
        </Section>

        <p className={cn(help, "font-mono text-[11px]")}>
          <span className="font-sans">设置文件：</span>
          {saved.path}
          <br />
          <span className="font-sans">优先级：启动 gopi 时命令行上写的参数 &gt; 设置文件 &gt; 环境变量 &gt; 默认值。</span>
        </p>

        {/* 操作条贴在底部：表单长、窗口矮的时候也不用滚到底才能保存。 */}
        <div className="sticky bottom-0 -mx-6 flex flex-wrap items-center gap-2 border-t border-border bg-background/90 px-6 py-3 backdrop-blur">
          <button
            className="inline-flex h-9 items-center gap-1.5 rounded-xl bg-primary px-4 text-sm font-medium text-primary-foreground outline-none transition-opacity hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-40"
            type="submit"
            disabled={!dirty || busy}
          >
            <Check className="size-4" aria-hidden /> {busy ? "保存中…" : "保存"}
          </button>
          <button className={btn} type="button" onClick={() => { setForm(toForm(saved)); setStatus(undefined); }} disabled={!dirty || busy}>
            还原
          </button>
          <button className={cn(btn, "border-transparent text-muted-foreground hover:text-foreground")} type="button" onClick={onClose}>
            返回对话
          </button>
          <span className={cn("ml-auto text-sm", status?.kind === "error" ? "text-destructive" : status ? "text-success" : "text-muted-foreground")} role="status">
            {status?.text ?? (dirty ? "有未保存的修改" : "")}
          </span>
        </div>
      </form>
    </div>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-6" aria-label={title}>
      <h3 className="border-b border-border pb-2 text-xs font-medium text-muted-foreground">{title}</h3>
      {children}
    </section>
  );
}

type FieldIds = { id: string; "aria-describedby"?: string };

/**
 * 一个表单项：标题、控件、说明。控件通过 render 函数拿到 id 和 aria-describedby，说明文字就能被读屏读到。
 * asGroup：控件不是原生输入框（beui Select 的触发按钮拿不到外部 id），标题用 role="group" 关联，不用 <label for>。
 */
function Field({ id, label, help: helpText, aside, asGroup, children }: { id: string; label: string; help?: ReactNode; aside?: ReactNode; asGroup?: boolean; children: (ids: FieldIds) => ReactNode }) {
  const helpId = helpText ? `${id}-help` : undefined;
  const labelId = `${id}-label`;
  const head = (
    <div className="flex items-center justify-between gap-3">
      {asGroup ? (
        <span id={labelId} className="text-sm font-medium">
          {label}
        </span>
      ) : (
        <label htmlFor={id} className="text-sm font-medium">
          {label}
        </label>
      )}
      {aside}
    </div>
  );
  return (
    <div className="flex flex-col gap-2" role={asGroup ? "group" : undefined} aria-labelledby={asGroup ? labelId : undefined} aria-describedby={asGroup ? helpId : undefined}>
      {head}
      {children({ id, "aria-describedby": helpId })}
      {helpText && (
        <p id={helpId} className={help}>
          {helpText}
        </p>
      )}
    </div>
  );
}

/** 数字输入框：右侧显示约数（≈ 384K）。浏览器的上下小箭头在 layout.css 里隐藏了，键盘上下键照样能调。 */
function NumberInput({ value, onChange, min, max, ...ids }: FieldIds & { value: string; onChange: (v: string) => void; min?: number; max?: number }) {
  const reading = approx(value);
  return (
    <div className="relative">
      <input className={cn(control, "pr-20 font-mono tabular-nums")} {...ids} type="number" inputMode="numeric" min={min} max={max} value={value} onChange={(e) => onChange(e.target.value)} />
      {reading && <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center font-mono text-xs text-muted-foreground">{reading}</span>}
    </div>
  );
}

/**
 * 密码框 + 自己的"显示 / 隐藏"按钮（Edge 自带的小眼睛在 layout.css 里隐藏了）。
 * 只显示刚粘贴进来、还没保存的 key：已保存的 key 服务器根本不发给浏览器（见 config.Store.Public）。
 */
function SecretInput({ value, onChange, placeholder, ...ids }: FieldIds & { value: string; onChange: (v: string) => void; placeholder?: string }) {
  const [shown, setShown] = useState(false);
  // 保存或还原之后输入框清空了：回到隐藏状态，下次粘贴的新 key 不会直接明文显示。
  useEffect(() => {
    if (!value) setShown(false);
  }, [value]);
  return (
    <div className="relative min-w-0 flex-1">
      <input
        className={cn(control, "pr-10 font-mono")}
        {...ids}
        type={shown ? "text" : "password"}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value)}
        autoComplete="new-password"
        spellCheck={false}
        autoCapitalize="off"
        autoCorrect="off"
      />
      {value && (
        <button
          type="button"
          onClick={() => setShown((s) => !s)}
          aria-pressed={shown}
          aria-label={shown ? "隐藏 key" : "显示 key"}
          title={shown ? "隐藏 key" : "显示 key"}
          className="absolute inset-y-0 right-0 grid w-10 place-items-center rounded-r-xl text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          {shown ? <EyeOff className="size-4" aria-hidden /> : <Eye className="size-4" aria-hidden />}
        </button>
      )}
    </div>
  );
}

/** 开关（role="switch"）。 */
function Switch({ checked, onChange, label }: { checked: boolean; onChange: (v: boolean) => void; label: string }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      onClick={() => onChange(!checked)}
      className={cn(
        "relative inline-flex h-5 w-9 flex-none items-center rounded-full outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background",
        checked ? "bg-primary" : "bg-foreground/20",
      )}
    >
      <span className={cn("size-4 rounded-full bg-white shadow-sm transition-transform", checked ? "translate-x-[18px]" : "translate-x-0.5")} />
    </button>
  );
}

/**
 * 可以随便填、也给几个候选的输入框（WAI-ARIA combobox，列表不过滤：候选只是建议，过滤反而让人以为只能选这些）。
 * 键盘：↓/↑ 打开并移动，Enter 选中，Esc 关闭；点输入框外面或 Tab 走开也会关。
 */
function Combobox({ id, value, onChange, options, mono, ...rest }: FieldIds & { value: string; onChange: (v: string) => void; options: Option[]; mono?: boolean }) {
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const rootRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = `${useId()}-list`;

  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      if (!rootRef.current?.contains(e.target as Node)) setOpen(false);
    };
    window.addEventListener("pointerdown", onDown);
    return () => window.removeEventListener("pointerdown", onDown);
  }, [open]);

  const show = () => {
    setOpen(true);
    setActive(Math.max(0, options.findIndex((o) => o.value === value)));
  };
  const pick = (v: string) => {
    onChange(v);
    setOpen(false);
    inputRef.current?.focus();
  };
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing || !options.length) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (!open) return show();
      const step = e.key === "ArrowDown" ? 1 : -1;
      setActive((a) => (a + step + options.length) % options.length);
    } else if (e.key === "Enter" && open && active >= 0) {
      e.preventDefault(); // 选候选，不提交表单
      pick(options[active].value);
    } else if (e.key === "Escape" && open) {
      e.preventDefault();
      setOpen(false);
    }
  };

  return (
    <div
      ref={rootRef}
      className="relative"
      onBlur={(e) => {
        if (!rootRef.current?.contains(e.relatedTarget as Node | null)) setOpen(false);
      }}
    >
      <input
        ref={inputRef}
        id={id}
        {...rest}
        role="combobox"
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="none"
        aria-activedescendant={open && active >= 0 ? `${listId}-${active}` : undefined}
        className={cn(control, "pr-9", mono && "font-mono")}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={onKeyDown}
        spellCheck={false}
        autoComplete="off"
      />
      {options.length > 0 && (
        <button
          type="button"
          tabIndex={-1}
          aria-label="候选值"
          aria-expanded={open}
          aria-controls={listId}
          onClick={() => {
            if (open) setOpen(false);
            else show();
            inputRef.current?.focus();
          }}
          className="absolute inset-y-0 right-0 grid w-9 place-items-center rounded-r-xl text-muted-foreground outline-none hover:text-foreground"
        >
          <ChevronDown className={cn("size-4 transition-transform duration-200", open && "rotate-180")} aria-hidden />
        </button>
      )}
      <ul
        id={listId}
        role="listbox"
        hidden={!open}
        className="absolute inset-x-0 top-full z-30 mt-2 max-h-64 overflow-auto rounded-xl border border-border bg-background p-1 shadow-lg"
      >
        {options.map((o, i) => (
          <li
            key={o.value}
            id={`${listId}-${i}`}
            role="option"
            aria-selected={o.value === value}
            onPointerDown={(e) => e.preventDefault() /* 不让输入框失焦 */}
            onPointerEnter={() => setActive(i)}
            onClick={() => pick(o.value)}
            className={cn(
              "flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm transition-colors",
              i === active ? "bg-muted text-foreground" : "text-muted-foreground",
            )}
          >
            <span className={cn("min-w-0 flex-1 truncate", mono && "font-mono text-[13px]")}>{o.value}</span>
            {o.hint && <span className="flex-none text-xs text-muted-foreground/80">{o.hint}</span>}
            <Check className={cn("size-3.5 flex-none", o.value === value ? "opacity-100" : "opacity-0")} aria-hidden />
          </li>
        ))}
      </ul>
    </div>
  );
}
