import { getPagePath, type PageId } from "../data/chapters";

interface PagerTarget {
  page: PageId;
  dir: string;
  title: string;
}

interface ChapterFooterProps {
  pageId: PageId;
  isCompleted: boolean;
  onToggleComplete: (id: PageId) => void;
  prev: PagerTarget;
  next: PagerTarget;
  onNavigate: (page: PageId, hash?: string) => void;
  completeLabel?: string;
  doneButtonText?: { done: string; todo: string };
}

export function ChapterFooter({
  pageId,
  isCompleted,
  onToggleComplete,
  prev,
  next,
  onNavigate,
  completeLabel = "学完本章了吗？",
  doneButtonText = { done: "✓ 已学完本章（点击取消）", todo: "标记本章为已学完" },
}: ChapterFooterProps) {
  return (
    <footer className="chapter-footer">
      <div className="complete-bar">
        <span>{completeLabel}</span>
        <button
          type="button"
          className={`btn${isCompleted ? "" : " btn-primary"}`}
          onClick={() => onToggleComplete(pageId)}
        >
          {isCompleted ? doneButtonText.done : doneButtonText.todo}
        </button>
      </div>
      <div className="pager">
        <a
          className="pager-link"
          href={getPagePath(prev.page)}
          onClick={(e) => {
            e.preventDefault();
            onNavigate(prev.page);
          }}
        >
          <span className="pager-dir">{prev.dir}</span>
          <span className="pager-title">{prev.title}</span>
        </a>
        <a
          className="pager-link next"
          href={getPagePath(next.page)}
          onClick={(e) => {
            e.preventDefault();
            onNavigate(next.page);
          }}
        >
          <span className="pager-dir">{next.dir}</span>
          <span className="pager-title">{next.title}</span>
        </a>
      </div>
    </footer>
  );
}
