import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { TooltipLayer } from "./components/TooltipLayer";
import { installScrollbarActivity } from "./scrollbars";
import "./index.css";
import "./theme.css";

// 滚动条只在鼠标或焦点所在的滚动区域里显示（见 scrollbars.ts 和 layout.css）。
installScrollbarActivity();

// beui-scope 放在 body 上：组件和它们 portal 到 body 的浮层（toast、popover）都拿得到 token 和字体。
document.body.classList.add("beui-scope");

// 跟随系统的浅色 / 深色：beui 的深色 token 挂在 .dark 上。
const dark = window.matchMedia("(prefers-color-scheme: dark)");
// html 上也挂一份：layout.css 用它设根元素的 color-scheme（页面滚动条、表单自动填充的底色）。
const applyTheme = () => {
  document.body.classList.toggle("dark", dark.matches);
  document.documentElement.classList.toggle("dark", dark.matches);
};
applyTheme();
dark.addEventListener("change", applyTheme);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
    <TooltipLayer />
  </StrictMode>,
);
