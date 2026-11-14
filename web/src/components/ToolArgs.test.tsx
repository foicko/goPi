// ToolArgs 的渲染测试：用 react-dom/server 渲染成 HTML 字符串检查，不需要浏览器环境。

import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { ToolView } from "../state/reducer";
import { ToolArgs } from "./ToolArgs";

const tool = (name: string, args: unknown, extra: Partial<ToolView> = {}): ToolView => ({
  id: "t1",
  name,
  args,
  argsText: JSON.stringify(args, null, 2),
  status: "waiting",
  approval: "pending",
  ...extra,
});

const html = (t: ToolView) => renderToStaticMarkup(<ToolArgs tool={t} />);

describe("ToolArgs", () => {
  it("write 显示路径和带行号的内容，换行是真的换行而不是 \\n", () => {
    const out = html(tool("write", { path: "a.svg", content: "<svg>\n  <rect/>\n</svg>\n" }));
    expect(out).toContain("a.svg");
    expect(out).toContain("3 行");
    expect(out).toContain("<span>2</span><span>  &lt;rect/&gt;</span>");
    expect(out).not.toContain("\\n");
  });

  it("write 超过 20 行时折叠", () => {
    const content = Array.from({ length: 50 }, (_, i) => `line ${i + 1}`).join("\n");
    const out = html(tool("write", { path: "big.txt", content }));
    expect(out).toContain("line 20");
    expect(out).not.toContain("line 21");
    expect(out).toContain("展开全部 50 行");
  });

  it("edit 显示每处修改的删除和新增行", () => {
    const out = html(tool("edit", { path: "x.go", edits: [{ oldText: "a\nb", newText: "c" }, { oldText: "d", newText: "e" }] }));
    expect(out).toContain("2 处");
    expect(out).toContain("第 2 处");
    expect(out).toContain('<div class="ln del"><span>-</span><span>b</span></div>');
    expect(out).toContain('<div class="ln add"><span>+</span><span>c</span></div>');
  });

  it("edit 成功后（结果里有 diff）不再重复显示修改预览", () => {
    const out = html(
      tool("edit", { path: "x.go", edits: [{ oldText: "old", newText: "new" }] }, {
        status: "success",
        result: { content: [], details: { diff: "-1 old\n+1 new" } },
      }),
    );
    expect(out).toContain("x.go");
    expect(out).not.toContain("ln del");
  });

  it("bash 显示命令和超时", () => {
    const out = html(tool("bash", { command: "go test ./...", timeout: 60 }));
    expect(out).toContain("$ </span>go test ./...");
    expect(out).toContain("超时 60 秒");
  });

  it("read 显示范围", () => {
    expect(html(tool("read", { path: "go.mod", offset: 10, limit: 5 }))).toContain("第 10–14 行");
  });

  it("参数还没完整、或者格式不认识时显示原文", () => {
    expect(html(tool("write", undefined, { argsText: '{"path":"a' }))).toContain("{&quot;path&quot;:&quot;a");
    expect(html(tool("write", { path: "a" }))).toContain("&quot;path&quot;");
    expect(html(tool("mystery", { x: 1 }))).toContain("&quot;x&quot;: 1");
  });
});
