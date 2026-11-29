import { useCallback, useEffect, useState } from "react";
import type { Status } from "../api";
import { api } from "../api";
import { ScreenHeader } from "../components/ScreenHeader";
import { copyText } from "../copy";
import { CheckIcon, LockIcon } from "../icons";
import type { Theme } from "../theme";
import { setTheme, useTheme } from "../theme";
import { formatError } from "../text";
import { toast } from "../toast";

const THEMES: Array<{ value: Theme; label: string }> = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

export function Settings({ status, onRefresh, unpaired }: { status: Status; onRefresh: () => void; unpaired: boolean }) {
  const theme = useTheme();
  const [code, setCode] = useState("");
  const [pinging, setPinging] = useState(false);

  useEffect(() => {
    if (status.paired) return;
    let dead = false;
    void api
      .pairing()
      .then((result) => {
        if (!dead) setCode(result.code);
      })
      .catch(() => undefined);
    return () => {
      dead = true;
    };
  }, [status.paired]);

  const ping = useCallback(async () => {
    setPinging(true);
    try {
      await api.status();
      onRefresh();
      toast("Hub is reachable.", "success");
    } catch (err) {
      toast(formatError(err), "error");
    } finally {
      setPinging(false);
    }
  }, [onRefresh]);

  return (
    <main className="screen settings">
      <ScreenHeader title="Settings" subtitle={unpaired ? "Not paired" : "This device"} back={unpaired ? "/pair" : undefined} />

      <section className="panel">
        <h2 className="panel-title">Hub</h2>
        <dl className="facts">
          <div>
            <dt>Host</dt>
            <dd>{status.hostname || "unknown"}</dd>
          </div>
          <div>
            <dt>Connection</dt>
            <dd>
              <span className={unpaired ? "dot danger" : "dot live"} /> {unpaired ? "Unpaired" : "Paired"}
            </dd>
          </div>
          <div>
            <dt>Version</dt>
            <dd className="mono">{status.version || "—"}</dd>
          </div>
        </dl>
        <button className="btn" onClick={() => void ping()} disabled={pinging}>
          {pinging ? "Checking…" : "Check connection"}
        </button>
      </section>

      {unpaired && (
        <section className="panel">
          <h2 className="panel-title">Pairing code</h2>
          <p className="muted">Printed in the hub log while this box is unpaired. It rotates on restart.</p>
          <div className="code-line">
            <code className="pair-code">{code || "— — — —"}</code>
            {code && (
              <button
                className="btn small"
                onClick={() => {
                  void copyText(code);
                  toast("Code copied", "success");
                }}
              >
                Copy
              </button>
            )}
          </div>
          <a className="btn primary block center-text" href="#/pair">
            Enter pairing code
          </a>
        </section>
      )}

      <section className="panel">
        <h2 className="panel-title">Appearance</h2>
        <div className="segmented" role="radiogroup" aria-label="Theme">
          {THEMES.map((option) => (
            <button
              key={option.value}
              role="radio"
              aria-checked={theme === option.value}
              className={theme === option.value ? "on" : ""}
              onClick={() => setTheme(option.value)}
            >
              {theme === option.value && <CheckIcon size={14} />}
              {option.label}
            </button>
          ))}
        </div>
        <p className="hint">System follows this device's light or dark schedule.</p>
      </section>

      <section className="panel">
        <h2 className="panel-title">About</h2>
        <p className="muted">
          Yuntun is a single-admin home AI box. The store runs containerized apps locally, and chat talks to the agent
          on the hub.
        </p>
        <p className="hint">
          <LockIcon size={13} /> Session cookies are HttpOnly and same-origin. App frames run sandboxed.
        </p>
      </section>

      <p className="foot-note center-text">Yuntun {status.version}</p>
    </main>
  );
}
