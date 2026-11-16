// 标题栏右边的"⋯"会话菜单（goPi 自己的，pi 的 TUI 里对应 /name、/clone、/export 这几条命令）。
// 2026-11-15 设计检查后加的：会话本身的操作以前塞在输入框的 + 菜单里，和左栏行菜单重复；
// 窄屏上左栏收起后又找不到。现在当前会话的操作放在这里，左栏行菜单管"列表里的任意一个会话"。
//
// 没用原生 <select> 或浏览器菜单（见 SettingsPage.tsx 的约定）：一个按钮加一个绝对定位的面板，
// 点外面或按 Esc 关掉，上下键在菜单项之间移动。

import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { MoreHorizontal } from "lucide-react";

export type SessionMenuItem = { value: string; label: string; disabled?: boolean };

export function SessionMenu({ items, onPick }: { items: SessionMenuItem[]; onPick: (value: string) => void }) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", onDown);
    // 打开时焦点放到第一个可用的菜单项上，键盘用户直接上下键选。
    root.current?.querySelector<HTMLButtonElement>("[role=menuitem]:not(:disabled)")?.focus();
    return () => document.removeEventListener("pointerdown", onDown);
  }, [open]);

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation(); // 不让 Esc 冒泡成"中断运行"
      setOpen(false);
      button.current?.focus();
      return;
    }
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    e.preventDefault();
    const list = [...(root.current?.querySelectorAll<HTMLButtonElement>("[role=menuitem]:not(:disabled)") ?? [])];
    const i = list.indexOf(document.activeElement as HTMLButtonElement);
    list[(i + (e.key === "ArrowDown" ? 1 : list.length - 1)) % list.length]?.focus();
  };

  return (
    <div ref={root} className="relative" onKeyDown={onKeyDown}>
      <button
        ref={button}
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label="会话操作"
        title="会话操作：重命名、克隆、导出"
        onClick={() => setOpen((o) => !o)}
        className="ws-icon-btn"
      >
        <MoreHorizontal className="size-4" aria-hidden />
      </button>
      {open && (
        <div role="menu" aria-label="会话操作" className="ws-menu">
          {items.map((it) => (
            <button
              key={it.value}
              type="button"
              role="menuitem"
              disabled={it.disabled}
              onClick={() => {
                setOpen(false);
                onPick(it.value);
              }}
              className="flex w-full items-center rounded-lg px-2.5 py-1.5 text-left text-sm outline-none hover:bg-muted focus-visible:bg-muted disabled:pointer-events-none disabled:opacity-45"
            >
              {it.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
