import { useEffect, useState, type ReactNode } from "react";
import { CHAPTERS, LESSON_PAGES, type PageId } from "../data/chapters";
import { TableOfContents } from "./TableOfContents";

interface LayoutProps {
  pageId: PageId;
  subtitle: string;
  isDark: boolean;
  onToggleTheme: () => void;
  completed: Set<PageId>;
  onNavigate: (page: PageId, hash?: string) => void;
  canInstall: boolean;
  onInstall: () => void;
  children: ReactNode;
}

export function Layout({
  pageId,
  subtitle,
  isDark,
  onToggleTheme,
  completed,
  onNavigate,
  canInstall,
  onInstall,
  children,
}: LayoutProps) {
  const [navOpen, setNavOpen] = useState(false);

  useEffect(() => {
    document.body.classList.toggle("nav-open", navOpen);
    return () => {
      document.body.classList.remove("nav-open");
    };
  }, [navOpen]);

  useEffect(() => {
    setNavOpen(false);
  }, [pageId]);

  const totalChapters = 6;
  const doneChapters = CHAPTERS.filter((c) => c.id !== "index" && completed.has(c.id)).length;
  const totalLessons = 1;
  const doneLessons = LESSON_PAGES.filter((l) => l.id !== "lessons" && completed.has(l.id)).length;
  const pct = Math.round(((doneChapters + doneLessons) / (totalChapters + totalLessons)) * 100);
  const isHome = pageId === "index" || pageId === "lessons";

  return (
    <>
      <header className="topbar">
        <div className="topbar-left">
          <button
            type="button"
            className="btn btn-sm menu-toggle"
            aria-label="打开章节导航"
            onClick={() => setNavOpen((v) => !v)}
          >
            <span aria-hidden="true">☰</span>
            <span className="menu-toggle-label">目录</span>
          </button>
          <a
            className="brand"
            href="/"
            onClick={(e) => {
              e.preventDefault();
              onNavigate("index");
            }}
          >
            <span className="brand-badge">goPi</span>
            <span className="brand-title-full">Agent Harness 教程</span>
            <span className="brand-title-short">教程</span>
          </a>
          <span className="topbar-sub">{subtitle}</span>
        </div>
        <div className="topbar-actions">
          {canInstall && (
            <button
              type="button"
              className="btn btn-sm btn-primary"
              aria-label="安装离线应用"
              onClick={onInstall}
            >
              <span aria-hidden="true">＋</span>
              <span className="install-label-full">安装离线应用</span>
              <span className="install-label-short">安装</span>
            </button>
          )}
          {pageId !== "index" && (
            <a
              className="btn btn-sm"
              href="/"
              onClick={(e) => {
                e.preventDefault();
                onNavigate("index");
              }}
            >
              首页
            </a>
          )}
          <button
            type="button"
            className="btn btn-sm theme-btn"
            aria-label={isDark ? "切换到浅色模式" : "切换到深色模式"}
            title={isDark ? "切换到浅色模式" : "切换到深色模式"}
            onClick={onToggleTheme}
          >
            <span aria-hidden="true">{isDark ? "☀" : "☾"}</span>
            <span className="theme-label">{isDark ? "浅色模式" : "深色模式"}</span>
          </button>
        </div>
      </header>

      <div className="backdrop" onClick={() => setNavOpen(false)} />

      <div className={isHome ? "layout layout-home" : "layout"}>
        <aside className="sidebar" aria-label="教程章节">
          <div className="sidebar-mobile-head">
            <span className="brand">
              <span className="brand-badge">goPi</span>
              <span>学习导航</span>
            </span>
            <button
              type="button"
              className="btn btn-sm"
              aria-label="关闭导航"
              onClick={() => setNavOpen(false)}
            >
              ✕
            </button>
          </div>
          <div className="progress-card">
            <div className="progress-head">
              <span>学习进度</span>
              <strong>
                原理 {doneChapters}/{totalChapters} · 带读 {doneLessons}/{totalLessons}
              </strong>
            </div>
            <div className="progress-track">
              <div className="progress-fill" style={{ width: `${pct}%` }} />
            </div>
          </div>

          <div className="sidebar-section">
            <div className="sidebar-label">原理入门（6 章）</div>
            <ul className="nav-list">
              {CHAPTERS.map((ch) => {
                const active = ch.id === pageId;
                const done = ch.id !== "index" && completed.has(ch.id);
                return (
                  <li key={ch.id}>
                    <a
                      className={`nav-link${active ? " active" : ""}`}
                      href={ch.path}
                      onClick={(e) => {
                        e.preventDefault();
                        onNavigate(ch.id);
                      }}
                    >
                      <span className="nav-num">{ch.num}</span>
                      <span>{ch.title}</span>
                      {done && (
                        <span className="nav-check" title="已完成">
                          ✓
                        </span>
                      )}
                    </a>
                  </li>
                );
              })}
            </ul>
          </div>

          <div className="sidebar-section">
            <div className="sidebar-label">源码带读（Lessons）</div>
            <ul className="nav-list">
              {LESSON_PAGES.map((l) => {
                const active = l.id === pageId;
                const done = l.id !== "lessons" && completed.has(l.id);
                return (
                  <li key={l.id}>
                    <a
                      className={`nav-link${active ? " active" : ""}`}
                      href={l.path}
                      onClick={(e) => {
                        e.preventDefault();
                        onNavigate(l.id);
                      }}
                    >
                      <span className="nav-num">{l.num}</span>
                      <span>{l.title}</span>
                      {done && (
                        <span className="nav-check" title="已完成">
                          ✓
                        </span>
                      )}
                    </a>
                  </li>
                );
              })}
            </ul>
          </div>

          {isHome && (
            <div className="sidebar-section">
              <div className="sidebar-label">仓库配套资料</div>
              <ul className="nav-list">
                <li>
                  <span className="nav-link" style={{ opacity: 0.85, cursor: "default" }}>
                    <span className="nav-num">→</span>
                    <span>线上事件契约 (docs/event-contract.md)</span>
                  </span>
                </li>
                <li>
                  <span className="nav-link" style={{ opacity: 0.85, cursor: "default" }}>
                    <span className="nav-num">→</span>
                    <span>架构决策与踩坑笔记 (awesome-learning/README.md)</span>
                  </span>
                </li>
              </ul>
            </div>
          )}
        </aside>

        <main className="content">{children}</main>

        {!isHome && <TableOfContents pageId={pageId} />}
      </div>
    </>
  );
}
