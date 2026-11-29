import { useState } from "react";
import type { AppEntry } from "../api";
import { api } from "../api";
import { formatError } from "../text";
import { AppIcon } from "./AppIcon";
import { InstallForm } from "./InstallForm";
import { Sheet } from "./Sheet";

export function PermissionSheet({
  app,
  onClose,
  onRefresh,
  onOpen,
  onError,
}: {
  app: AppEntry;
  onClose: () => void;
  onRefresh: () => void;
  onOpen: () => void;
  onError: (message: string) => void;
}) {
  const [perms, setPerms] = useState<string[]>(() =>
    app.perms.filter((perm) => perm.name !== "docker.socket").map((perm) => perm.name),
  );
  const [confirming, setConfirming] = useState(false);
  const [purge, setPurge] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const togglePerm = (name: string) => {
    setPerms((current) => (current.includes(name) ? current.filter((perm) => perm !== name) : [...current, name]));
  };

  const remove = async () => {
    setBusy(true);
    setError("");
    try {
      await api.remove(app.id, purge);
      onClose();
      onRefresh();
    } catch (err) {
      setError(formatError(err));
      onError(formatError(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet title={app.name} subtitle={app.summary} onClose={onClose}>
      <div className="detail-head">
        <AppIcon icon={app.icon} name={app.name} size="lg" />
        <div className="detail-meta">
          {app.category && <span className="chip static">{app.category}</span>}
          {app.version && <span className="hint">v{app.version}</span>}
          {app.installed && (
            <span className={app.status === "error" ? "status-pill error" : "status-pill"}>
              <span className={app.status === "error" ? "dot danger" : "dot live"} />
              {app.status === "error" ? "Needs attention" : "Running"}
            </span>
          )}
        </div>
      </div>

      {app.installed && (
        <div className="detail-actions">
          <button className="btn primary grow" onClick={onOpen} disabled={busy}>
            Open app
          </button>
          <button className="btn" onClick={() => setConfirming((value) => !value)} disabled={busy}>
            Uninstall
          </button>
        </div>
      )}

      {confirming && (
        <div className="confirm">
          <p className="confirm-title">Uninstall {app.name}?</p>
          <label className="check-line">
            <input type="checkbox" checked={purge} onChange={(event) => setPurge(event.target.checked)} />
            Also delete the app's data
          </label>
          {error && (
            <p className="form-error" role="alert">
              {error}
            </p>
          )}
          <div className="row">
            <button className="btn danger" onClick={remove} disabled={busy}>
              Remove
            </button>
            <button className="btn ghost" onClick={() => setConfirming(false)} disabled={busy}>
              Cancel
            </button>
          </div>
        </div>
      )}

      <InstallForm
        app={app}
        perms={perms}
        onTogglePerm={togglePerm}
        onInstalled={() => {
          onRefresh();
          onClose();
        }}
        onChanged={onRefresh}
        onError={onError}
      />
    </Sheet>
  );
}
