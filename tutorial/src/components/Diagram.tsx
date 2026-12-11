import type { ReactNode } from "react";

interface DiagramProps {
  caption: string;
  children: ReactNode;
}

export function Diagram({ caption, children }: DiagramProps) {
  return (
    <figure className="diagram">
      {children}
      <figcaption>{caption}</figcaption>
    </figure>
  );
}
