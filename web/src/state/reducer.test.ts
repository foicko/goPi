// 把 protocol/testdata 里的 golden 事件流（Go 那边 protocol.CheckStream 认可的合法流）喂给 reducer，
// 检查界面状态。Go 和前端共用同一份样例，事件格式一改，两边的测试都会提醒。

import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type { AssistantMessage, Envelope } from "./events";
import { initialView, prependHistory, reduce, resultText, type AssistantItem, type SessionView } from "./reducer";

function replay(name: string): SessionView {
  const url = new URL(`../../../protocol/testdata/${name}.jsonl`, import.meta.url);
  const lines = readFileSync(url, "utf-8").split("\n").filter((l) => l.trim() !== "");
  return lines.map((l) => JSON.parse(l) as Envelope).reduce(reduce, initialView);
}

const assistants = (s: SessionView) => s.items.filter((i): i is AssistantItem => i.kind === "assistant");

it("prepends stable history items without rewinding the live event cursor", () => {
  const tail = reduce(initialView, {
    id: 20, at: 20, event: {
      type: "session_loaded", sessionId: "s", before: "tail", messageIds: ["tail"],
      messages: [{ role: "user", timestamp: 20, content: [{ type: "text", text: "recent" }] }],
    },
  });
  const older = {
    messageIds: ["older"],
    messages: [{ role: "user" as const, timestamp: 10, content: [{ type: "text" as const, text: "older" }] }],
    durationAfter: { older: 500 },
  };
  const combined = prependHistory(tail, "tail", older);
  expect(combined.items.map((item) => item.key)).toEqual(["h:older", "h:older-t", "h:tail"]);
  expect(combined.items.at(-1)).toBe(tail.items[0]);
  expect(combined.lastEventId).toBe(20);
  const branched = reduce(combined, {
    id: 21, at: 21, event: { type: "session_loaded", sessionId: "s", messages: [] },
  });
  expect(prependHistory(branched, "tail", older)).toBe(branched);
});

describe("reducer over golden streams", () => {
  it("text: thinking + answer", () => {
    const s = replay("text");
    // 运行结束（agent_settled）后，任务最后面多一行用时。
    expect(s.items.map((i) => i.kind)).toEqual(["user", "assistant", "duration"]);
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

describe("reducer: sessions and retries", () => {
  it("session: a restored session starts from session_loaded, then continues normally", () => {
    const s = replay("session");
    // 恢复的部分没有 taskDurations（这份样例里没有），只有接着跑的那次运行有用时。
    expect(s.items.map((i) => i.kind)).toEqual(["user", "assistant", "assistant", "user", "assistant", "duration"]);
    const read = Object.values(s.tools)[0];
    expect(read.name).toBe("read");
    expect(read.status).toBe("success");
    expect(resultText(read.result)).toContain("module gopi");
    expect(s.running).toBe(false);
  });

  it("session_loaded resets the view even if its id was seen before (server restarted)", () => {
    const url = new URL("../../../protocol/testdata/session.jsonl", import.meta.url);
    const envs = readFileSync(url, "utf-8").split("\n").filter(Boolean).map((l) => JSON.parse(l) as Envelope);
    const stale = replay("tools"); // 上一次启动时看到的另一段对话，lastEventId 已经很大
    const s = envs.reduce(reduce, stale);
    expect(s).toEqual(replay("session"));
  });

  it("retry: notices for each attempt and the outcome", () => {
    const s = replay("retry");
    const notices = s.items.filter((i) => i.kind === "notice").map((i) => (i.kind === "notice" ? `${i.tone}:${i.text}` : ""));
    expect(notices).toEqual([
      "warn:请求失败，2 秒后自动重试（第 1/3 次）",
      "ok:请求失败，已自动重试，第 2 次成功", // 成功改写在最近那条失败提示上，不追加在最后
      "warn:请求失败，2 秒后自动重试（第 1/3 次）",
      "error:已取消重试",
    ]);
    expect(s.retry).toBeUndefined();
    expect(s.lastSettled?.aborted).toBe(true);
  });

  it("retry: while waiting, the view knows when the next attempt starts", () => {
    const url = new URL("../../../protocol/testdata/retry.jsonl", import.meta.url);
    const envs = readFileSync(url, "utf-8").split("\n").filter(Boolean).map((l) => JSON.parse(l) as Envelope);
    const i = envs.findIndex((e) => e.event.type === "auto_retry_start");
    const s = envs.slice(0, i + 1).reduce(reduce, initialView);
    expect(s.retry).toEqual({ attempt: 1, maxAttempts: 3, until: envs[i].at + 2000, errorMessage: "HTTP 529 overloaded_error: Overloaded" });
    expect(s.running).toBe(true);
  });
});

describe("reducer: compaction and branching", () => {
  it("compaction: notices for each compaction, then the branch resets the view", () => {
    const url = new URL("../../../protocol/testdata/compaction.jsonl", import.meta.url);
    const envs = readFileSync(url, "utf-8").split("\n").filter(Boolean).map((l) => JSON.parse(l) as Envelope);
    const beforeBranch = envs.slice(0, envs.findIndex((e) => e.event.type === "session_loaded")).reduce(reduce, initialView);
    const notices = beforeBranch.items.filter((i) => i.kind === "notice");
    expect(notices.map((n) => (n.kind === "notice" ? n.tone : ""))).toEqual(["ok", "ok", "error"]);
    expect(notices[0].kind === "notice" && notices[0].detail).toContain("## Goal");
    expect(notices[2].kind === "notice" && notices[2].text).toContain("Already compacted");
    expect(beforeBranch.compacting).toBeUndefined();

    const s = replay("compaction");
    // 分支之后：只剩 session_loaded 带来的两条消息，加上新的一问一答。
    expect(s.items.map((i) => i.kind)).toEqual(["user", "assistant", "user", "assistant", "duration"]);
    expect(s.items[0].kind === "user" && s.items[0].timestamp).toBeGreaterThan(0);
  });

  it("queue: steers and follow-ups show up as user messages, discarded ones can be restored", () => {
    const s = replay("queue");
    const users = s.items.filter((i) => i.kind === "user").map((i) => (i.kind === "user" ? i.text : ""));
    expect(users).toEqual(["看看 agent 目录有什么", "顺便看看测试", "最后总结一下", "go.mod 里是什么模块？", "还有 Go 版本", "解释一下 runLoop"]);
    expect(s.queue).toEqual({ steering: [], followUp: [] });
    const [notice, duration] = s.items.slice(-2);
    expect(notice.kind === "notice" && notice.restore).toBe("再画个图");
    expect(duration.kind === "duration" && duration.outcome).toBe("aborted"); // 这次运行被中断
    expect(s.running).toBe(false);
  });

  it("task duration: from the first agent_start to agent_settled, a retry's agent_start does not restart it", () => {
    const evs: Envelope["event"][] = [
      { type: "agent_start" },
      { type: "agent_end", messages: [] },
      { type: "auto_retry_start", attempt: 1, maxAttempts: 3, delayMs: 2000, errorMessage: "529" },
      { type: "agent_start" },
      { type: "agent_end", messages: [] },
      { type: "auto_retry_end", success: true, attempt: 1 },
      { type: "agent_settled", aborted: false },
    ];
    const s = evs.map((event, i): Envelope => ({ id: i + 1, at: 1000 + i * 1000, event })).reduce(reduce, initialView);
    expect(s.items.at(-1)).toEqual({ kind: "duration", key: "e7", ms: 6000 });
    expect(s.taskStartedAt).toBeUndefined();
  });

  it("task duration: time spent waiting for approval is reported separately, including an approval cut short by abort", () => {
    const req = (id: string): Envelope["event"] => ({ type: "tool_approval_request", toolCallId: id, toolName: "bash", args: {} }) as Envelope["event"];
    const evs: [number, Envelope["event"]][] = [
      [0, { type: "agent_start" }],
      [1000, req("a")],
      [6000, { type: "tool_approval_resolved", toolCallId: "a", toolName: "bash", decision: "once" }],
      [7000, req("b")],
      [9000, { type: "agent_settled", aborted: true }], // 第二次审批还没答就中断了
    ];
    const s = evs.map(([at, event], i): Envelope => ({ id: i + 1, at, event })).reduce(reduce, initialView);
    expect(s.items.at(-1)).toEqual({ kind: "duration", key: "e5", ms: 9000, outcome: "aborted", waitMs: 7000 });
    expect(s.approvalSince).toBeUndefined();
    expect(s.approvalWaitMs).toBeUndefined();
  });

  it("restored task durations go after each task, before the next prompt; steering does not split a task", () => {
    const user = (text: string, timestamp: number) => ({ role: "user" as const, content: [{ type: "text" as const, text }], timestamp });
    const usage = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0 };
    const reply: AssistantMessage = { role: "assistant", content: [{ type: "text", text: "ok" }], model: "m", provider: "p", usage, stopReason: "stop", timestamp: 0 };
    // 插话 "steer" 不在 taskDurations 里，所以不开新任务；"c" 还没有回复（0），不显示用时。
    const messages = [user("a", 10), reply, user("steer", 15), reply, user("b", 50), reply, user("c", 90)];
    const env: Envelope = { id: 1, at: 1, event: { type: "session_loaded", sessionId: "s", messages, taskDurations: { "10": 30000, "50": 5000, "90": 0 } } };
    const s = reduce(initialView, env);
    expect(s.items.map((i) => (i.kind === "duration" ? `t${i.ms}` : i.kind))).toEqual(["user", "assistant", "user", "assistant", "t30000", "user", "assistant", "t5000", "user"]);
  });

  it("a restored compaction summary is shown as a notice, not as something the user said", () => {
    const text = "The conversation history before this point was compacted into the following summary:\n\n<summary>\n## Goal\nx\n</summary>";
    const env: Envelope = { id: 1, at: 1, event: { type: "session_loaded", sessionId: "s", messages: [{ role: "user", content: [{ type: "text", text }], timestamp: 1 }] } };
    const s = reduce(initialView, env);
    expect(s.items).toEqual([{ kind: "notice", key: "h0", tone: "ok", text: "之前的对话已压缩成摘要", detail: "## Goal\nx" }]);
  });

  it("user images are kept on the item, plain text messages have no images field", () => {
    const img = { type: "image" as const, data: "AAAA", mimeType: "image/png" };
    const env: Envelope = {
      id: 1,
      at: 1,
      event: {
        type: "session_loaded",
        sessionId: "s",
        messages: [
          { role: "user", content: [{ type: "text", text: "看图" }, img], timestamp: 1 },
          { role: "user", content: [{ type: "text", text: "plain" }], timestamp: 2 },
        ],
      },
    };
    const s = reduce(initialView, env);
    expect(s.items).toEqual([
      { kind: "user", key: "h0", text: "看图", timestamp: 1, images: [img] },
      { kind: "user", key: "h1", text: "plain", timestamp: 2 },
    ]);
  });
});
