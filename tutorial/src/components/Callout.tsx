import type { ReactNode } from "react";

interface CalloutProps {
  variant?: "info" | "warn" | "ok" | "danger";
  title: string;
  children: ReactNode;
}

export function Callout({ variant = "info", title, children }: CalloutProps) {
  return (
    <div className={`callout callout-${variant}`}>
      <div className="callout-title">{title}</div>
      {children}
    </div>
  );
}
