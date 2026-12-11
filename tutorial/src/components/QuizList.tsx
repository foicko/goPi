import type { ReactNode } from "react";

export interface QuizItem {
  question: ReactNode;
  answer: ReactNode;
}

export function QuizList({ items }: { items: QuizItem[] }) {
  return (
    <div className="quiz-list">
      {items.map((item, i) => (
        <details className="quiz" key={i}>
          <summary>{item.question}</summary>
          <div className="quiz-ans">{item.answer}</div>
        </details>
      ))}
    </div>
  );
}
