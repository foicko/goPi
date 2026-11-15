// 滚动条"用到时才出现"：给鼠标所在、焦点所在的滚动区域加上 data-scroll-active，layout.css 只给这些区域画滚动条。
//
// 为什么不直接用 CSS 的 `:hover::-webkit-scrollbar-thumb`：Chromium 在 :hover 变化时不重绘自定义滚动条。
// 移进去时有时能出现，移出去之后滚动条却留在那里，要等下一次滚动或布局变化才消失（在浏览器里试出来的）。
// 改元素自己的属性则会立即重绘，所以由这里根据指针和焦点去切换属性。
//
//   悬停   指针所在元素往上的每一个滚动容器（overflow 是 auto / scroll）
//   焦点   焦点所在元素往上的每一个滚动容器（键盘用户也看得到自己在哪个区域里滚）
//   拖动   按着鼠标（比如在拖滚动条）时不更新，松开后按指针下的元素重新算
//   离开   指针移出窗口时清掉悬停的那部分

const ATTR = "data-scroll-active";

function scrollContainers(start: Element | null): Set<Element> {
  const out = new Set<Element>();
  for (let el = start; el && el !== document.documentElement; el = el.parentElement) {
    const cs = getComputedStyle(el);
    if (/(auto|scroll)/.test(cs.overflowY) || /(auto|scroll)/.test(cs.overflowX)) out.add(el);
  }
  return out;
}

export function installScrollbarActivity() {
  let hovered = new Set<Element>();
  let focused = new Set<Element>();
  let marked = new Set<Element>();

  const apply = () => {
    const next = new Set([...hovered, ...focused]);
    for (const el of marked) if (!next.has(el)) el.removeAttribute(ATTR);
    for (const el of next) if (!marked.has(el)) el.setAttribute(ATTR, "");
    marked = next;
  };

  document.addEventListener(
    "pointerover",
    (e) => {
      if (e.buttons) return;
      hovered = scrollContainers(e.target as Element);
      apply();
    },
    true,
  );
  document.addEventListener(
    "pointerup",
    (e) => {
      hovered = scrollContainers(document.elementFromPoint(e.clientX, e.clientY));
      apply();
    },
    true,
  );
  document.documentElement.addEventListener("pointerleave", () => {
    hovered = new Set();
    apply();
  });
  document.addEventListener(
    "focusin",
    (e) => {
      focused = scrollContainers(e.target as Element);
      apply();
    },
    true,
  );
  document.addEventListener(
    "focusout",
    (e) => {
      if (!e.relatedTarget) {
        focused = new Set();
        apply();
      }
    },
    true,
  );
}
