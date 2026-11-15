// 全页共用的悬停提示：替代浏览器原生的 title 提示（样式、延迟、位置都由浏览器决定，深色下是系统样式的小框）。
//
// 做法：不给每个元素包一层 <Tooltip>，而是在 document 上监听指针和焦点事件，找到最近的带 title 的元素，
// 把 title 挪到 data-tip（原生提示就不会再出来），再画一个自己的提示框。这样我们自己的代码照常写 title，
// beUI 组件里的 title 也一起换掉，组件源码不用改。
//
//   悬停   450ms 后出现；刚有提示消失不到 300ms（在一排按钮上移动）就立即出现
//   键盘   Tab 聚焦（:focus-visible）时立即出现；鼠标点击得到的焦点不算
//   消失   移开、失焦、按下鼠标、按 Esc、滚动、窗口大小变化
//   位置   默认在元素下方居中，下方放不下就放上方，左右夹在视口里
//
// 读屏：title 原来会成为元素的描述（没有别的名字时成为名字）。挪走后，元素没有 aria-label 又没有文字时，
// 把提示文字补成 aria-label；提示显示期间用 aria-describedby 指向提示框。

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";

const TIP_ID = "gopi-tooltip";
const SHOW_DELAY = 450;
const WARM_WINDOW = 300; // 上一个提示消失后这么久之内，下一个不用等
const GAP = 6;
const MARGIN = 8;

type Tip = { el: HTMLElement; text: string };

/** 把元素的 title 挪到 data-tip，返回提示文字。 */
function takeTitle(el: HTMLElement): string | undefined {
  const title = el.getAttribute("title");
  if (title !== null) {
    el.removeAttribute("title");
    if (title.trim()) {
      el.dataset.tip = title;
      const named = el.hasAttribute("aria-label") || el.hasAttribute("aria-labelledby");
      if (!named && !el.textContent?.trim()) el.setAttribute("aria-label", title);
    } else {
      delete el.dataset.tip;
    }
  }
  return el.dataset.tip || undefined;
}

function tipTarget(node: EventTarget | null): HTMLElement | null {
  return node instanceof Element ? (node.closest("[title], [data-tip]") as HTMLElement | null) : null;
}

export function TooltipLayer() {
  const [tip, setTip] = useState<Tip | null>(null);
  const [pos, setPos] = useState<{ left: number; top: number; side: "top" | "bottom" } | null>(null);
  const bubble = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let timer = 0;
    let shown: HTMLElement | null = null;
    let pending: HTMLElement | null = null;
    let lastHide = 0;

    const show = (el: HTMLElement) => {
      const text = takeTitle(el);
      if (!text) return;
      window.clearTimeout(timer);
      pending = null;
      if (shown && shown !== el) shown.removeAttribute("aria-describedby");
      shown = el;
      el.setAttribute("aria-describedby", TIP_ID);
      setTip({ el, text });
    };
    const hide = () => {
      window.clearTimeout(timer);
      pending = null;
      if (!shown) return;
      shown.removeAttribute("aria-describedby");
      shown = null;
      lastHide = Date.now();
      setTip(null);
    };
    const schedule = (el: HTMLElement) => {
      if (!takeTitle(el)) return; // 先挪走 title，原生提示就不会出来
      if (el === shown || el === pending) return;
      if (shown || Date.now() - lastHide < WARM_WINDOW) return show(el);
      window.clearTimeout(timer);
      pending = el;
      timer = window.setTimeout(() => show(el), SHOW_DELAY);
    };

    const onOver = (e: PointerEvent) => {
      if (e.pointerType === "touch") return; // 触屏没有悬停，长按会和系统菜单打架
      const el = tipTarget(e.target);
      if (el) schedule(el);
      else if (shown || pending) hide();
    };
    const onOut = (e: PointerEvent) => {
      const from = shown ?? pending;
      if (!from) return;
      const to = e.relatedTarget as Node | null;
      if (to && from.contains(to)) return;
      if (tipTarget(to) === from) return;
      hide();
    };
    const onFocusIn = (e: FocusEvent) => {
      const el = tipTarget(e.target);
      if (el && el === e.target && el.matches(":focus-visible")) show(el);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && shown) hide();
    };

    document.addEventListener("pointerover", onOver);
    document.addEventListener("pointerout", onOut);
    document.addEventListener("pointerdown", hide, true);
    document.addEventListener("focusin", onFocusIn);
    document.addEventListener("focusout", hide);
    document.addEventListener("keydown", onKey);
    window.addEventListener("scroll", hide, true);
    window.addEventListener("resize", hide);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("pointerover", onOver);
      document.removeEventListener("pointerout", onOut);
      document.removeEventListener("pointerdown", hide, true);
      document.removeEventListener("focusin", onFocusIn);
      document.removeEventListener("focusout", hide);
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("scroll", hide, true);
      window.removeEventListener("resize", hide);
    };
  }, []);

  // 先不可见地画出来量尺寸，再放到元素下方（放不下就上方）。
  useLayoutEffect(() => {
    if (!tip || !bubble.current) return setPos(null);
    const r = tip.el.getBoundingClientRect();
    const b = bubble.current.getBoundingClientRect();
    const below = r.bottom + GAP + b.height <= window.innerHeight - MARGIN;
    const side = below || r.top - GAP - b.height < MARGIN ? "bottom" : "top";
    const top = side === "bottom" ? r.bottom + GAP : r.top - GAP - b.height;
    const left = Math.min(Math.max(MARGIN, r.left + r.width / 2 - b.width / 2), window.innerWidth - MARGIN - b.width);
    setPos({ left, top, side });
  }, [tip]);

  if (!tip) return null;
  return createPortal(
    <div
      ref={bubble}
      id={TIP_ID}
      role="tooltip"
      className="gopi-tip"
      data-side={pos?.side}
      style={pos ? { left: pos.left, top: pos.top } : { left: 0, top: 0, visibility: "hidden" }}
    >
      {tip.text}
    </div>,
    document.body,
  );
}
