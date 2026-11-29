import type { AppEntry } from "../api";
import { clsx } from "../clsx";
import { AppIcon } from "./AppIcon";

export function AppCard({ app, onOpen }: { app: AppEntry; onOpen: (app: AppEntry) => void }) {
  return (
    <button className="app-card" onClick={() => onOpen(app)} aria-haspopup="dialog">
      <AppIcon icon={app.icon} name={app.name} />
      <span className="app-card-text">
        <span className="app-card-head">
          <span className="app-card-name">{app.name}</span>
          {app.installed && (
            <span className={clsx("badge", app.status === "error" ? "danger" : "soft")}>
              {app.status === "error" ? "Needs help" : "Installed"}
            </span>
          )}
        </span>
        <span className="app-card-summary">{app.summary}</span>
        {app.installed && app.status === "running" && (
          <span className="app-card-live">
            <span className="dot live" /> Running
          </span>
        )}
      </span>
    </button>
  );
}
