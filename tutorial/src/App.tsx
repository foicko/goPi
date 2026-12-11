import { useCallback, useEffect, useState } from "react";
import { Layout } from "./components/Layout";
import { ALL_PAGES, PATH_TO_PAGE, getPagePath, type PageId } from "./data/chapters";
import { Chapter1 } from "./pages/Chapter1";
import { Chapter2 } from "./pages/Chapter2";
import { Chapter3 } from "./pages/Chapter3";
import { Chapter4 } from "./pages/Chapter4";
import { Chapter5 } from "./pages/Chapter5";
import { Chapter6 } from "./pages/Chapter6";
import { HomePage } from "./pages/HomePage";
import { Lesson1 } from "./pages/Lesson1";
import { LessonsPage } from "./pages/LessonsPage";

export interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

const STORAGE_THEME = "gopi.tutorial.theme";
const STORAGE_DONE = "gopi.tutorial.completed";

function safeGet(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function safeSet(key: string, val: string): void {
  try {
    window.localStorage.setItem(key, val);
  } catch {
    // ignore storage errors
  }
}

function loadCompleted(): Set<PageId> {
  try {
    const raw = safeGet(STORAGE_DONE);
    const arr = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(arr) ? arr : []);
  } catch {
    return new Set();
  }
}

function getInitialTheme(): boolean {
  const saved = safeGet(STORAGE_THEME);
  if (saved === "dark") return true;
  if (saved === "light") return false;
  return Boolean(window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
}

function resolvePageFromLocation(): PageId {
  const path = window.location.pathname.replace(/\/+$/, "") || "/";
  return PATH_TO_PAGE[path] ?? "index";
}

const SUBTITLES: Record<PageId, string> = {
  index: "零黑盒 · 配图详解 · 可交互实验",
  ch01: "第 1 章 · 什么是 Agent Harness？",
  ch02: "第 2 章 · 核心引擎：Agent Loop",
  ch03: "第 3 章 · 工具系统与安全边界",
  ch04: "第 4 章 · Context Engineering",
  ch05: "第 5 章 · 长任务与人机协作",
  ch06: "第 6 章 · 事件驱动与前后端解耦",
  lessons: "Go 源码带读 · 15 课路线图",
  lesson01: "第 1 课 · Harness 核心结构与调用链",
};

const TITLES: Record<PageId, string> = {
  index: "Agent Harness 实战入门指南 · 基于 goPi",
  ch01: "第 1 章：什么是 Agent Harness？ · goPi 教程",
  ch02: "第 2 章：核心引擎——Agent Loop · goPi 教程",
  ch03: "第 3 章：工具系统与安全边界 · goPi 教程",
  ch04: "第 4 章：Context Engineering（上下文工程） · goPi 教程",
  ch05: "第 5 章：长任务与人机协作 · goPi 教程",
  ch06: "第 6 章：事件驱动与前后端解耦 · goPi 教程",
  lessons: "Go 源码带读（15 课路线） · goPi 教程",
  lesson01: "第 1 课：Harness 核心结构与调用链 · goPi 源码带读",
};

export function App() {
  const [pageId, setPageId] = useState<PageId>(resolvePageFromLocation);
  const [isDark, setIsDark] = useState<boolean>(getInitialTheme);
  const [completed, setCompleted] = useState<Set<PageId>>(loadCompleted);
  const [installPrompt, setInstallPrompt] = useState<BeforeInstallPromptEvent | null>(null);

  useEffect(() => {
    document.documentElement.classList.toggle("dark", isDark);
    safeSet(STORAGE_THEME, isDark ? "dark" : "light");
  }, [isDark]);

  useEffect(() => {
    document.title = TITLES[pageId];
  }, [pageId]);

  useEffect(() => {
    const onPopState = () => {
      setPageId(resolvePageFromLocation());
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  useEffect(() => {
    const onBeforeInstall = (e: Event) => {
      e.preventDefault();
      setInstallPrompt(e as BeforeInstallPromptEvent);
    };
    const onAppInstalled = () => {
      setInstallPrompt(null);
    };
    window.addEventListener("beforeinstallprompt", onBeforeInstall);
    window.addEventListener("appinstalled", onAppInstalled);
    return () => {
      window.removeEventListener("beforeinstallprompt", onBeforeInstall);
      window.removeEventListener("appinstalled", onAppInstalled);
    };
  }, []);

  const handleInstall = useCallback(async () => {
    if (!installPrompt) return;
    await installPrompt.prompt();
    const res = await installPrompt.userChoice;
    if (res.outcome === "accepted") {
      setInstallPrompt(null);
    }
  }, [installPrompt]);

  const handleToggleComplete = useCallback((id: PageId) => {
    setCompleted((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      safeSet(STORAGE_DONE, JSON.stringify(Array.from(next)));
      return next;
    });
  }, []);

  const handleNavigate = useCallback((target: PageId, hash?: string) => {
    const valid = ALL_PAGES.some((c) => c.id === target);
    const url = (valid ? getPagePath(target) : "/") + (hash ? `#${hash}` : "");
    window.history.pushState(null, "", url);
    setPageId(target);

    window.requestAnimationFrame(() => {
      if (hash) {
        const el = document.getElementById(hash);
        if (el) {
          el.scrollIntoView({ behavior: "smooth" });
          return;
        }
      }
      window.scrollTo({ top: 0, behavior: "auto" });
    });
  }, []);

  const commonProps = {
    isCompleted: completed.has(pageId),
    onToggleComplete: handleToggleComplete,
    onNavigate: handleNavigate,
  };

  return (
    <Layout
      pageId={pageId}
      subtitle={SUBTITLES[pageId]}
      isDark={isDark}
      onToggleTheme={() => setIsDark((d) => !d)}
      completed={completed}
      onNavigate={handleNavigate}
      canInstall={installPrompt !== null}
      onInstall={handleInstall}
    >
      {pageId === "index" && <HomePage completed={completed} onNavigate={handleNavigate} />}
      {pageId === "ch01" && <Chapter1 {...commonProps} />}
      {pageId === "ch02" && <Chapter2 {...commonProps} />}
      {pageId === "ch03" && <Chapter3 {...commonProps} />}
      {pageId === "ch04" && <Chapter4 {...commonProps} />}
      {pageId === "ch05" && <Chapter5 {...commonProps} />}
      {pageId === "ch06" && <Chapter6 {...commonProps} />}
      {pageId === "lessons" && <LessonsPage completed={completed} onNavigate={handleNavigate} />}
      {pageId === "lesson01" && <Lesson1 {...commonProps} />}
    </Layout>
  );
}
