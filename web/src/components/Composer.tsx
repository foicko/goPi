// 输入框旁边的两样东西：附带的图片（粘贴、拖进来、点按钮选），和输入 / 时弹出的斜杠命令菜单。
// 状态由 App 持有（每个会话一份草稿），这里只有画法和纯函数。
//
// 图片在浏览器里只读成 base64，不缩放：服务器（coding.AgentSession）和 read 工具用同一套规则缩放（pi 的 processImage）。
// 斜杠命令来自 GET /api/sessions/{id}/commands：提示词模板（/名字）和技能（/skill:名字），展开也在服务器上做。

import { X } from "lucide-react";
import type { Command, ImageAttachment } from "../api";
import { cn } from "./beui/lib/utils";

/** 单张图片的大小上限（原图）。服务器会缩到 4.5MB 以内，太大的原图上传也慢。 */
export const MAX_IMAGE_BYTES = 20 * 1024 * 1024;

/** 把文件读成附件：只要图片，太大的跳过（返回被跳过的文件名，调用方提示用户）。 */
export async function readImages(files: Iterable<File>): Promise<{ images: ImageAttachment[]; skipped: string[] }> {
  const images: ImageAttachment[] = [];
  const skipped: string[] = [];
  for (const f of files) {
    if (!f.type.startsWith("image/")) continue;
    if (f.size > MAX_IMAGE_BYTES) {
      skipped.push(f.name || "图片");
      continue;
    }
    const url = await new Promise<string>((resolve, reject) => {
      const r = new FileReader();
      r.onload = () => resolve(String(r.result));
      r.onerror = () => reject(r.error);
      r.readAsDataURL(f);
    });
    // data:image/png;base64,XXXX → 只要逗号后面的部分
    images.push({ type: "image", mimeType: f.type, data: url.slice(url.indexOf(",") + 1) });
  }
  return { images, skipped };
}

/** 输入框里正在输入的斜杠命令：整段文字是 "/xxx"（还没有空格）时返回 xxx，否则 undefined。 */
export function slashQuery(draft: string): string | undefined {
  const m = /^\/(\S*)$/.exec(draft);
  return m ? m[1] : undefined;
}

/** 按前缀找命令；没有前缀匹配时退一步按包含匹配。 */
export function matchCommands(commands: Command[], query: string): Command[] {
  const q = query.toLowerCase();
  const prefix = commands.filter((c) => c.name.toLowerCase().startsWith(q));
  return (prefix.length ? prefix : commands.filter((c) => c.name.toLowerCase().includes(q))).slice(0, 8);
}

export function AttachmentStrip({ images, onRemove }: { images: ImageAttachment[]; onRemove: (index: number) => void }) {
  if (!images.length) return null;
  return (
    <ul className="mb-2 flex flex-wrap gap-2" aria-label="附带的图片">
      {images.map((img, i) => (
        <li key={i} className="relative">
          <img src={`data:${img.mimeType};base64,${img.data}`} alt={`图片 ${i + 1}`} className="size-16 rounded-lg border border-border object-cover" />
          <button
            type="button"
            onClick={() => onRemove(i)}
            aria-label={`去掉图片 ${i + 1}`}
            title="去掉这张图片"
            className="absolute -right-1.5 -top-1.5 inline-flex size-5 items-center justify-center rounded-full border border-border bg-background text-muted-foreground shadow-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          >
            <X className="size-3" aria-hidden />
          </button>
        </li>
      ))}
    </ul>
  );
}

/**
 * 斜杠命令菜单。open 表示输入框里正在输入 "/xxx"；这时即使没有可选的命令也显示一行说明，
 * 否则输入框下方的提示写着"/ 模板和技能"，按下去却什么都不出现，看起来像坏了。
 */
export function SlashMenu({
  open,
  query,
  total,
  items,
  active,
  onPick,
  onHover,
}: {
  open: boolean;
  query: string;
  total: number;
  items: Command[];
  active: number;
  onPick: (c: Command) => void;
  onHover: (i: number) => void;
}) {
  if (!open) return null;
  if (!items.length) {
    return (
      <div className="ws-slash px-2.5 py-1.5 text-xs text-muted-foreground" role="status">
        {total === 0 ? (
          <>
            还没有技能或模板。技能放在 <code className="font-mono">.gopi/skills/</code>，模板放在 <code className="font-mono">.gopi/prompts/</code>
            （也可以放在用户配置目录的 gopi 下），放好后在输入框左下角的 + 菜单里点“重新读取项目资源”。
          </>
        ) : (
          <>没有名字里带 “{query}” 的技能或模板。</>
        )}
      </div>
    );
  }
  return (
    <ul role="listbox" aria-label="斜杠命令" className="ws-slash">
      {items.map((c, i) => (
        <li key={c.name} role="option" aria-selected={i === active}>
          <button
            type="button"
            // mousedown 时就选：按钮拿到焦点之前完成，输入框不会失去焦点
            onMouseDown={(e) => {
              e.preventDefault();
              onPick(c);
            }}
            onMouseEnter={() => onHover(i)}
            className={cn("flex w-full items-baseline gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm", i === active && "bg-muted")}
            title={c.path}
          >
            <span className="flex-none font-mono">/{c.name}</span>
            {c.argumentHint && <span className="flex-none font-mono text-xs text-muted-foreground">{c.argumentHint}</span>}
            <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{c.description}</span>
            <span className="flex-none text-[11px] text-muted-foreground">{c.source === "skill" ? "技能" : "模板"}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}
