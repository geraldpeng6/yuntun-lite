import type { ReactNode } from "react";
import { BackIcon } from "../icons";
import { navigate } from "../router";

export function ScreenHeader({
  title,
  subtitle,
  back,
  actions,
}: {
  title: string;
  subtitle?: ReactNode;
  back?: string;
  actions?: ReactNode;
}) {
  return (
    <header className="screen-head">
      <div className="screen-head-main">
        {back && (
          <button className="icon-btn" aria-label="Back" onClick={() => navigate(back)}>
            <BackIcon />
          </button>
        )}
        <div className="screen-titles">
          <h1>{title}</h1>
          {subtitle && <p className="muted small">{subtitle}</p>}
        </div>
      </div>
      {actions && <div className="screen-actions">{actions}</div>}
    </header>
  );
}
