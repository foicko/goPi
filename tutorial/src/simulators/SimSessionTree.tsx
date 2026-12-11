import { useMemo, useState } from "react";

interface TreeEntry {
  id: string;
  parentId: string | null;
  type: "message";
  role: "user" | "assistant";
  text: string;
}

const INITIAL: TreeEntry[] = [
  { id: "n1", parentId: null, type: "message", role: "user", text: "1. 用 Redis 实现限流" },
  { id: "n2", parentId: "n1", type: "message", role: "assistant", text: "2. 建议用滑动窗口脚本..." },
  { id: "n3", parentId: "n2", type: "message", role: "user", text: "3. 改成单机内存令牌桶吧" },
  { id: "n4", parentId: "n3", type: "message", role: "assistant", text: "4. 好的，已改成 sync.Mutex 实现" },
  { id: "n5", parentId: "n2", type: "message", role: "user", text: "3'. 分支：还是保留 Redis，但用 Lua" },
  { id: "n6", parentId: "n5", type: "message", role: "assistant", text: "4'. 已生成 EVALSHA Lua 脚本方案" },
];

export function SimSessionTree() {
  const [entries, setEntries] = useState<TreeEntry[]>(INITIAL);
  const [leafId, setLeafId] = useState<string>("n4");
  const [seq, setSeq] = useState<number>(7);

  const { activePath, activeSet } = useMemo(() => {
    const byId = Object.fromEntries(entries.map((e) => [e.id, e]));
    const path: TreeEntry[] = [];
    let cur: TreeEntry | undefined = byId[leafId];
    while (cur) {
      path.unshift(cur);
      cur = cur.parentId ? byId[cur.parentId] : undefined;
    }
    return { activePath: path, activeSet: new Set(path.map((x) => x.id)) };
  }, [entries, leafId]);

  const handleAppend = () => {
    const uId = `n${seq}`;
    const aId = `n${seq + 1}`;
    setEntries((prev) => [
      ...prev,
      { id: uId, parentId: leafId, type: "message", role: "user", text: `${uId}. 用户新提问（基于 ${leafId}）` },
      { id: aId, parentId: uId, type: "message", role: "assistant", text: `${aId}. 助手新回复` },
    ]);
    setLeafId(aId);
    setSeq((s) => s + 2);
  };

  const handleReset = () => {
    setEntries(INITIAL);
    setLeafId("n4");
    setSeq(7);
  };

  return (
    <div className="sim-box" id="sim-session-tree">
      <div className="sim-header">
        <span className="sim-title">交互实验室：JSONL 只追加会话树与 Branch</span>
        <button type="button" className="btn btn-sm" onClick={handleReset}>
          恢复初始树
        </button>
      </div>
      <div className="sim-body">
        <div className="sim-controls">
          <button type="button" className="btn btn-sm btn-primary" onClick={handleAppend}>
            在当前叶子 ({leafId}) 后追加新消息
          </button>
          <span style={{ fontSize: "0.84rem", color: "var(--muted)" }}>
            点击下方任意节点即可把叶子指针 <code>leafId</code> 切换过去（模拟 Branch）
          </span>
        </div>
        <div className="sim-grid">
          <div className="sim-pane">
            <h4>磁盘上的 JSONL 文件（只追加、永不删改行）</h4>
            <ul className="sim-list">
              {entries.map((e) => {
                const onPath = activeSet.has(e.id);
                const isLeaf = e.id === leafId;
                return (
                  <li
                    key={e.id}
                    className={`sim-item${isLeaf ? " is-active" : onPath ? " is-ok" : ""}`}
                    style={{ cursor: "pointer" }}
                    onClick={() => setLeafId(e.id)}
                  >
                    {`{"id":"${e.id}","parentId":${e.parentId ? `"${e.parentId}"` : "null"},"text":"${e.text}"}`}
                    {isLeaf && <strong> ◀ LEAF</strong>}
                  </li>
                );
              })}
            </ul>
          </div>
          <div className="sim-pane">
            <h4>BuildSessionContext() 还原出的上下文路径（从根到 {leafId}）</h4>
            <ul className="sim-list">
              {activePath.map((e) => (
                <li key={e.id} className="sim-item is-ok">
                  [{e.role}] {e.text}
                </li>
              ))}
            </ul>
            <div style={{ marginTop: "0.65rem", fontSize: "0.84rem", color: "var(--muted)" }}>
              注意：旧分支的数据仍然留在文件里，但不在从 <code>{leafId}</code> 回溯的路径上，所以不会发给模型。
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
