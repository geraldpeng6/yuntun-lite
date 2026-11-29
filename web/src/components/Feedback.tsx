import type { ReactNode } from "react";
import { SparkIcon } from "../icons";

export function Skeleton({ rows = 3 }: { rows?: number }) {
  return (
    <div className="skeleton" aria-hidden>
      {Array.from({ length: rows }, (_, index) => (
        <span key={index} style={{ width: `${88 - index * 17}%` }} />
      ))}
    </div>
  );
}

export function EmptyState({
  icon,
  title,
  body,
  children,
}: {
  icon?: ReactNode;
  title: string;
  body: string;
  children?: ReactNode;
}) {
  return (
    <div className="empty">
      <span className="empty-icon">{icon ?? <SparkIcon size={26} />}</span>
      <h2>{title}</h2>
      <p className="muted">{body}</p>
      {children}
    </div>
  );
}
