// 把 protocol/testdata 里的 golden 事件流（Go 那边 protocol.CheckStream 认可的合法流）喂给 reducer，
// 检查界面状态。Go 和前端共用同一份样例，事件格式一改，两边的测试都会提醒。

import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type { Envelope } from "./events";
import { initialView, reduce, resultText, type AssistantItem, type SessionView } from "./reducer";

function replay(name: string): SessionView {
  const url = new URL(`../../../protocol/testdata/${name}.jsonl`, import.meta.url);
  const lines = readFileSync(url, "utf-8").split("\n").filter((l) => l.trim() !== "");
  return lines.map((l) => JSON.parse(l) as Envelope).reduce(reduce, initialView);
}

const assistants = (s: SessionView) => s.items.filter((i): i is AssistantItem => i.kind === "assistant");

describe("reducer over golden streams", () => {
  it("text: thinking + answer", () => {
    const s = replay("text");
    expect(s.items.map((i) => i.kind)).toEqual(["user", "assistant"]);
    const a = assistants(s)[0];
    expect(a.blocks.map((b) => b.kind)).toEqual(["thinking", "text"]);
    expect(a.blocks.every((b) => b.kind === "tool" || b.done)).toBe(true);
    expect(s.running).toBe(false);
  });

  it("tools: two calls in one message, then an answer", () => {
    const s = replay("tools");
    const a = assistants(s)[0];
    const toolBlocks = a.blocks.filter((b) => b.kind === "tool");
    expect(toolBlocks).toHaveLength(2);
    for (const t of Object.values(s.tools)) {
      expect(t.status).toBe("success");
      expect(t.partial).toBeUndefined();
      expect(t.result).toBeDefined();
    }
    expect(s.turn).toBe(2);
  });

  it("approval: allowed once, then denied", () => {
    const s = replay("approval");
    const byName = Object.fromEntries(Object.values(s.tools).map((t) => [t.name, t]));
    expect(byName.bash.approval).toBe("once");
    expect(byName.bash.status).toBe("success");
    expect(byName.write.approval).toBe("deny");
    expect(byName.write.status).toBe("error");
    expect(resultText(byName.write.result)).toContain("denied");
  });

  it("abort: waiting for approval and mid-stream", () => {
    const s = replay("abort");
    expect(s.lastSettled?.aborted).toBe(true);
    expect(Object.values(s.tools)[0].approval).toBe("aborted");
    const last = assistants(s).at(-1)!;
    expect(last.stopReason).toBe("aborted");
    expect(s.running).toBe(false);
  });

  it("errors: truncated call, provider error, run that never started", () => {
    const s = replay("errors");
    const stops = assistants(s).map((a) => a.stopReason);
    expect(stops).toEqual(["length", "error"]);
    expect(assistants(s)[1].errorMessage).toContain("429");
    expect(s.lastSettled?.errorMessage).toContain("API key");
  });

  it("is idempotent: duplicated envelopes after a reconnect are ignored", () => {
    const once = replay("tools");
    const url = new URL("../../../protocol/testdata/tools.jsonl", import.meta.url);
    const envs = readFileSync(url, "utf-8").split("\n").filter(Boolean).map((l) => JSON.parse(l) as Envelope);
    const twice = [...envs, ...envs.slice(5)].reduce(reduce, initialView);
    expect(twice).toEqual(once);
  });
});
