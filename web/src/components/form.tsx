// 设置页面用的表单控件。都不用浏览器自己画的控件（原生 <datalist> 的三角和弹层、<select> 的菜单、复选框
// 在深色下很突兀，也没法换肤）：下拉选择用 beui 的 Select（motion/select.tsx），这里补上它没有的几种。
//
//   Field        标题 + 控件 + 说明（说明用 aria-describedby 关联，读屏能读到）
//   Combobox     可以随便填、也给几个候选的输入框（WAI-ARIA combobox）
//   NumberInput  数字框，右侧显示约数（≈ 384K）
//   SecretInput  密码框 + 自己的"显示 / 隐藏"按钮
//   Switch       开关（role="switch"）

import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Check, ChevronDown, Eye, EyeOff } from "lucide-react";
import { cn } from "./beui/lib/utils";

// 表单控件的样式（beui 的 token）。圆角 12px、高 36px，和 beui Select 的触发按钮对齐。
export const control =
  "h-9 w-full rounded-xl border border-border bg-background px-3 text-sm text-foreground outline-none transition-colors placeholder:text-muted-foreground/70 hover:border-(--color-border-strong) focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30 disabled:opacity-50";
export const btn =
  "inline-flex h-9 items-center justify-center gap-1.5 rounded-xl border border-border px-3.5 text-sm outline-none transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50";
export const primaryBtn =
  "inline-flex h-9 items-center justify-center gap-1.5 rounded-xl bg-primary px-4 text-sm font-medium text-primary-foreground outline-none transition-opacity hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-40";
export const help = "text-xs leading-relaxed text-muted-foreground";

export type Option = { value: string; hint?: string };
export type FieldIds = { id: string; "aria-describedby"?: string };

/** 384000 → "≈ 384K"，1000000 → "≈ 1M"：数字输入框右侧的读数，省得数零。 */
export function approx(raw: string | number): string {
  const n = Number(raw);
  if (!String(raw).trim() || !Number.isFinite(n) || n < 1000) return "";
  if (n >= 1_000_000) return `≈ ${+(n / 1_000_000).toFixed(2)}M`;
  return `≈ ${+(n / 1000).toFixed(1)}K`;
}

/**
 * 一个表单项：标题、控件、说明。控件通过 render 函数拿到 id 和 aria-describedby，说明文字就能被读屏读到。
 * asGroup：控件不是原生输入框（beui Select 的触发按钮拿不到外部 id），标题用 role="group" 关联，不用 <label for>。
 */
export function Field({
  id,
  label,
  help: helpText,
  aside,
  asGroup,
  className,
  children,
}: {
  id: string;
  label: ReactNode;
  help?: ReactNode;
  aside?: ReactNode;
  asGroup?: boolean;
  className?: string;
  children: (ids: FieldIds) => ReactNode;
}) {
  const helpId = helpText ? `${id}-help` : undefined;
  const labelId = `${id}-label`;
  return (
    <div className={cn("flex min-w-0 flex-col gap-2", className)} role={asGroup ? "group" : undefined} aria-labelledby={asGroup ? labelId : undefined} aria-describedby={asGroup ? helpId : undefined}>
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
export function NumberInput({
  value,
  onChange,
  min,
  max,
  placeholder,
  className,
  compact,
  ...ids
}: Partial<FieldIds> & { value: string; onChange: (v: string) => void; min?: number; max?: number; placeholder?: string; className?: string; compact?: boolean; "aria-label"?: string }) {
  // compact：放在表格一样的窄列里，不显示约数（空间留给数字本身）。
  const reading = compact ? "" : approx(value || placeholder || "");
  return (
    <div className={cn("relative", className)}>
      <input
        className={cn(control, reading ? "pr-16" : "px-2.5", "font-mono tabular-nums")}
        {...ids}
        type="number"
        inputMode="numeric"
        min={min}
        max={max}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value)}
      />
      {reading && <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center font-mono text-[11px] text-muted-foreground">{reading}</span>}
    </div>
  );
}

/**
 * 密码框 + 自己的"显示 / 隐藏"按钮（Edge 自带的小眼睛在 layout.css 里隐藏了）。
 * 只显示刚粘贴进来、还没保存的 key：已保存的 key 服务器根本不发给浏览器（见 config.Store.Public）。
 */
export function SecretInput({ value, onChange, placeholder, ...ids }: FieldIds & { value: string; onChange: (v: string) => void; placeholder?: string }) {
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
export function Switch({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        "relative inline-flex h-5 w-9 flex-none items-center rounded-full outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:opacity-50",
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
export function Combobox({
  id,
  value,
  onChange,
  options,
  mono,
  placeholder,
  ...rest
}: FieldIds & { value: string; onChange: (v: string) => void; options: Option[]; mono?: boolean; placeholder?: string }) {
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
      e.stopPropagation();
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
        className={cn(control, options.length > 0 && "pr-9", mono && "font-mono")}
        value={value}
        placeholder={placeholder}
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
      <ul id={listId} role="listbox" hidden={!open} className="absolute inset-x-0 top-full z-30 mt-2 max-h-64 overflow-auto rounded-xl border border-border bg-background p-1 shadow-lg">
        {options.map((o, i) => (
          <li
            key={o.value}
            id={`${listId}-${i}`}
            role="option"
            aria-selected={o.value === value}
            onPointerDown={(e) => e.preventDefault() /* 不让输入框失焦 */}
            onPointerEnter={() => setActive(i)}
            onClick={() => pick(o.value)}
            className={cn("flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm transition-colors", i === active ? "bg-muted text-foreground" : "text-muted-foreground")}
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
