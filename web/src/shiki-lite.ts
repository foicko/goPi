// 给 beui 的 agent-code（components/beui/components/agents/agent-code.tsx）用的精简版 shiki。
//
// 组件写的是 `import { createHighlighter } from "shiki"`，完整的 shiki 会把两百多种语言和几十个主题都打进
// dist（11 MB），而 dist 是要 go:embed 进 gopi 可执行文件的。组件源码不改（UI Hub 的约定），所以在
// vite.config.ts 里把裸的 "shiki" 换成这个文件：只带组件实际用到的 5 种语言和 2 个主题，引擎用 JavaScript
// 正则（不用 wasm 版的 Oniguruma）。组件里语言或主题的列表变了，这里要一起改。

import { createHighlighterCore, type HighlighterCore } from "shiki/core";
import { createJavaScriptRegexEngine } from "shiki/engine/javascript";

export type Highlighter = HighlighterCore;

export function createHighlighter(_options?: unknown): Promise<Highlighter> {
  return createHighlighterCore({
    themes: [import("shiki/themes/github-light-high-contrast.mjs"), import("shiki/themes/github-dark-high-contrast.mjs")],
    langs: [
      import("shiki/langs/bash.mjs"),
      import("shiki/langs/diff.mjs"),
      import("shiki/langs/json.mjs"),
      import("shiki/langs/tsx.mjs"),
      import("shiki/langs/typescript.mjs"),
    ],
    engine: createJavaScriptRegexEngine(),
  });
}
