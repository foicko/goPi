import { useMemo, useState } from "react";

interface Entry {
  id: string;
  role: "User" | "Assistant" | "ToolResult";
  label: string;
  tokens: number;
}

const ENTRIES: Entry[] = [
  { id: "e1", role: "User", label: "e1 · User: 分析项目结构", tokens: 600 },
  { id: "e2", role: "Assistant", label: "e2 · Assistant: 调用 ls + read", tokens: 1200 },
  { id: "e3", role: "ToolResult", label: "e3 · ToolResult(ls): 文件列表", tokens: 4500 },
  { id: "e4", role: "ToolResult", label: "e4 · ToolResult(read): main.go", tokens: 18000 },
  { id: "e5", role: "User", label: "e5 · User: 修复并发锁 bug", tokens: 800 },
  { id: "e6", role: "Assistant", label: "e6 · Assistant: 调用 grep + read", tokens: 1500 },
  { id: "e7", role: "ToolResult", label: "e7 · ToolResult(grep): 匹配行", tokens: 12000 },
  { id: "e8", role: "ToolResult", label: "e8 · ToolResult(read): session.go", tokens: 19000 },
  { id: "e9", role: "Assistant", label: "e9 · Assistant: 调用 edit 并运行测试", tokens: 2200 },
  { id: "e10", role: "ToolResult", label: "e10 · ToolResult(bash): go test 输出", tokens: 9500 },
  { id: "e11", role: "User", label: "e11 · User: 再加一条回归测试", tokens: 700 },
  { id: "e12", role: "Assistant", label: "e12 · Assistant: 完成修改并总结", tokens: 2400 },
];

export function SimCompaction() {
  const [contextWindow, setContextWindow] = useState(128000);
  const [reserveTokens, setReserveTokens] = useState(16384);
  const [keepRecent, setKeepRecent] = useState(20000);
  const [scale, setScale] = useState(1.6);

  const summaryEst = 1800;

  const r = useMemo(() => {
    const scaled = ENTRIES.map((e) => ({ ...e, t: Math.round(e.tokens * scale) }));
    const total = scaled.reduce((acc, e) => acc + e.t, 0);
    const threshold = Math.max(0, contextWindow - reserveTokens);
    const should = total > threshold;

    let acc = 0;
    let rawCut = 0;
    for (let i = scaled.length - 1; i >= 0; i--) {
      acc += scaled[i].t;
      if (acc >= keepRecent) {
        rawCut = i;
        break;
      }
    }
    let cut = rawCut;
    while (cut < scaled.length && scaled[cut].role === "ToolResult") {
      cut++;
    }
    const splitTurn = cut > 0 && cut < scaled.length && scaled[cut].role !== "User";
    const keptTokens = scaled.slice(cut).reduce((a, b) => a + b.t, 0);
    return { scaled, total, threshold, should, cut, splitTurn, keptTokens };
  }, [contextWindow, reserveTokens, keepRecent, scale]);

  return (
    <div className="sim-box" id="sim-compaction">
      <div className="sim-header">
        <span className="sim-title">交互实验室：ShouldCompact 与 FindCutPoint 切点演示</span>
        <span style={{ fontFamily: "var(--font-mono)", fontSize: "0.8rem", color: "var(--muted)" }}>
          阈值 = contextWindow - reserveTokens
        </span>
      </div>
      <div className="sim-body">
        <div className="sim-slider-row">
          <label htmlFor="sc-win">contextWindow</label>
          <input
            id="sc-win"
            type="range"
            min={32000}
            max={200000}
            step={8000}
            value={contextWindow}
            onChange={(e) => setContextWindow(Number(e.target.value))}
          />
          <code>{contextWindow.toLocaleString()}</code>
        </div>
        <div className="sim-slider-row">
          <label htmlFor="sc-res">reserveTokens</label>
          <input
            id="sc-res"
            type="range"
            min={4096}
            max={32768}
            step={2048}
            value={reserveTokens}
            onChange={(e) => setReserveTokens(Number(e.target.value))}
          />
          <code>{reserveTokens.toLocaleString()}</code>
        </div>
        <div className="sim-slider-row">
          <label htmlFor="sc-keep">keepRecentTokens</label>
          <input
            id="sc-keep"
            type="range"
            min={5000}
            max={60000}
            step={2500}
            value={keepRecent}
            onChange={(e) => setKeepRecent(Number(e.target.value))}
          />
          <code>{keepRecent.toLocaleString()}</code>
        </div>
        <div className="sim-slider-row">
          <label htmlFor="sc-scale">对话膨胀倍率</label>
          <input
            id="sc-scale"
            type="range"
            min={0.5}
            max={3.0}
            step={0.1}
            value={scale}
            onChange={(e) => setScale(Number(e.target.value))}
          />
          <code>{scale.toFixed(1)}×</code>
        </div>

        <div className="sim-note" style={{ marginBottom: "0.9rem" }}>
          <div>
            当前上下文：<strong>{r.total.toLocaleString()} tokens</strong> ｜ 自动压缩阈值：
            <strong>{r.threshold.toLocaleString()} tokens</strong> ｜ 判定：
            <strong style={{ color: r.should ? "var(--warn)" : "var(--ok)" }}>
              {r.should ? "触发压缩 (ShouldCompact = true)" : "暂不压缩 (ShouldCompact = false)"}
            </strong>
          </div>
        </div>

        <div className="sim-grid">
          <div className="sim-pane">
            <h4>原始上下文条目（共 {r.scaled.length} 条）</h4>
            <ul className="sim-list">
              {r.scaled.map((e, idx) => {
                const isCut = idx < r.cut;
                const cls = isCut ? " is-cut" : " is-ok";
                const tag = isCut
                  ? " [被总结]"
                  : idx === r.cut
                    ? " [← firstKeptEntryId 切点]"
                    : " [原样保留]";
                return (
                  <li key={e.id} className={`sim-item${cls}`}>
                    {e.label} ({e.t.toLocaleString()} tok){tag}
                  </li>
                );
              })}
            </ul>
          </div>
          <div className="sim-pane">
            <h4>压缩后的上下文视图</h4>
            <ul className="sim-list">
              <li className="sim-item is-active">
                User(摘要占位前缀 + &lt;summary&gt;)：总结 e1..{r.cut > 0 ? r.scaled[r.cut - 1].id : "无"} 的工作与读改文件清单 (~{summaryEst.toLocaleString()} tok)
              </li>
              {r.splitTurn && (
                <li className="sim-item is-cut">
                  说明：切点落在了回合中间（避开了 ToolResult），goPi 会为该半个回合额外生成一段 Turn Prefix Summary！
                </li>
              )}
              {r.scaled.slice(r.cut).map((e) => (
                <li key={e.id} className="sim-item is-ok">
                  {e.label} ({e.t.toLocaleString()} tok)
                </li>
              ))}
            </ul>
            <div style={{ marginTop: "0.65rem", fontSize: "0.84rem", color: "var(--muted)" }}>
              压缩前：{r.total.toLocaleString()} → 压缩后约：
              <strong>{(summaryEst + r.keptTokens).toLocaleString()} tokens</strong>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
