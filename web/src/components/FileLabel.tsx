// 文件改动标题里的路径（goPi 自己的，pi 没有对应）。
//
// 模型给 write/edit 的 path 常常是绝对路径，beui 的 FileDiff 只有一行、末尾截断，于是好几个文件都显示成
// "C:/Users/48174/Desktop/Temp/duck-…"，看不出是哪个文件（2026-11-15 用户反馈）。这里把文件名放在最前面，
// 后面跟着变淡的目录（在工作目录里时写相对路径）；放不下时截掉的是目录，文件名总能看到。完整路径在悬停提示里。

import { createContext, useContext } from "react";

/** 工作目录（App 提供），用来把绝对路径写成相对的；对话和右栏里的 FileLabel 都从这里取，不用一层层传。 */
export const CwdContext = createContext<string | undefined>(undefined);

/** 拆成文件名和目录。在 cwd 里的路径，目录写成相对的（Windows 上不区分大小写，两种斜杠都认）。 */
export function splitPath(path: string, cwd?: string): { name: string; dir: string } {
  const norm = (p: string) => p.replace(/\\/g, "/").replace(/\/+$/, "");
  let p = norm(path);
  if (cwd) {
    const base = norm(cwd);
    if (p.toLowerCase().startsWith(base.toLowerCase() + "/")) p = p.slice(base.length + 1);
  }
  const i = p.lastIndexOf("/");
  return i < 0 ? { name: p, dir: "" } : { name: p.slice(i + 1), dir: p.slice(0, i) };
}

export function FileLabel({ path, note }: { path: string; note?: string }) {
  const { name, dir } = splitPath(path, useContext(CwdContext));
  return (
    <span className="font-mono" title={path}>
      <span className="text-foreground">{name}</span>
      {note && <span className="ml-1.5 font-sans text-muted-foreground">{note}</span>}
      {dir && <span className="ml-1.5 text-muted-foreground">{dir}</span>}
    </span>
  );
}
