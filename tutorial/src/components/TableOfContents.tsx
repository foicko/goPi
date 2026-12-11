import { useEffect, useState } from "react";
import type { PageId } from "../data/chapters";

interface TocItem {
  id: string;
  text: string;
  level: "H2" | "H3";
}

export function TableOfContents({ pageId }: { pageId: PageId }) {
  const [items, setItems] = useState<TocItem[]>([]);
  const [activeId, setActiveId] = useState<string>("");

  useEffect(() => {
    const content = document.querySelector(".content");
    if (!content) {
      setItems([]);
      return;
    }
    const headings = Array.from(content.querySelectorAll("h2, h3"));
    const used = new Set<string>();
    const parsed: TocItem[] = headings.map((h, i) => {
      if (!h.id) {
        let slug = `sec-${i + 1}`;
        while (used.has(slug)) slug += "-x";
        h.id = slug;
      }
      used.add(h.id);
      return {
        id: h.id,
        text: h.textContent ?? "",
        level: h.tagName === "H3" ? "H3" : "H2",
      };
    });
    setItems(parsed);
    setActiveId(parsed[0]?.id ?? "");

    if (!("IntersectionObserver" in window) || headings.length === 0) return;
    const obs = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting) {
            setActiveId(entry.target.id);
          }
        }
      },
      { rootMargin: "-70px 0px -70% 0px", threshold: 0.01 }
    );
    headings.forEach((h) => obs.observe(h));
    return () => obs.disconnect();
  }, [pageId]);

  if (items.length === 0) return null;

  return (
    <aside className="toc" aria-label="本页目录">
      <div className="toc-title">本页内容</div>
      <ul>
        {items.map((item) => (
          <li key={item.id} className={item.level === "H3" ? "toc-h3" : undefined}>
            <a
              href={`#${item.id}`}
              className={activeId === item.id ? "active" : undefined}
              onClick={(e) => {
                e.preventDefault();
                const el = document.getElementById(item.id);
                if (el) el.scrollIntoView({ behavior: "smooth" });
                setActiveId(item.id);
              }}
            >
              {item.text}
            </a>
          </li>
        ))}
      </ul>
    </aside>
  );
}
