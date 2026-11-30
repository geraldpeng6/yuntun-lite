import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../api";
import { EmptyState, Skeleton } from "../components/Feedback";
import { BackIcon, ExternalIcon, ReloadIcon, StoreIcon, WarningIcon } from "../icons";
import { probeTicket } from "../probe";
import { navigate } from "../router";
import { formatError } from "../text";

type Phase = "loading" | "ready" | "down" | "missing";

export function AppFrame({ id }: { id: string }) {
  const [phase, setPhase] = useState<Phase>("loading");
  const [name, setName] = useState(id);
  const [appUrl, setAppUrl] = useState("");
  const [src, setSrc] = useState("");
  const [detail, setDetail] = useState("");
  const [loaded, setLoaded] = useState(false);
  const token = useRef(0);

  const load = useCallback(async () => {
    const run = ++token.current;
    setPhase("loading");
    setDetail("");
    setLoaded(false);
    try {
      const app = await api.app(id);
      if (run !== token.current) return;
      setName(app.name);
      setAppUrl(app.url ?? `/app/${encodeURIComponent(app.id)}/`);
      if (!app.installed) {
        setPhase("missing");
        return;
      }
      if (app.status === "error") {
        setDetail("The container exited or failed its health check.");
        setPhase("down");
        return;
      }
      // The ticket URL is probed first: the proxy burns the ticket into a
      // cookie and redirects, so a 2xx means the app is reachable. Framing a
      // refused port would only show the browser's error page.
      const { url } = await api.ticket(id);
      const probe = await probeTicket(url);
      if (run !== token.current) return;
      if (!probe.ok) {
        setDetail(probe.detail);
        setPhase("down");
        return;
      }
      setSrc(probe.url);
      setPhase("ready");
    } catch (err) {
      if (run !== token.current) return;
      setDetail(formatError(err));
      setPhase("down");
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  // An app that never fires onLoad is treated as down after 8 seconds.
  useEffect(() => {
    if (phase !== "ready" || loaded) return;
    const timer = window.setTimeout(() => {
      setDetail("The app didn't answer within 8 seconds.");
      setPhase("down");
    }, 8000);
    return () => window.clearTimeout(timer);
  }, [phase, loaded]);

  useEffect(() => {
    const timer = window.setInterval(async () => {
      if (document.visibilityState !== "visible") return;
      try {
        const app = await api.app(id);
        if (!app.installed) {
          setDetail("");
          setPhase("missing");
        } else if (app.status === "error" && phase === "ready") {
          setDetail("The app stopped responding.");
          setPhase("down");
        }
      } catch {
        // The frame itself shows the failure; polling is best-effort.
      }
    }, 8000);
    return () => window.clearInterval(timer);
  }, [id, phase]);

  return (
    <main className="app-frame">
      <header className="frame-head">
        <button className="icon-btn" aria-label="Back to store" onClick={() => navigate("/store")}>
          <BackIcon />
        </button>
        <div className="frame-title">
          <h1 className="frame-title-text">{name}</h1>
          <span className={phase === "down" ? "dot danger" : phase === "ready" ? "dot live" : "dot idle"} aria-hidden />
        </div>
        <button className="icon-btn" aria-label="Reload app" onClick={() => void load()}>
          <ReloadIcon loading={phase === "loading"} />
        </button>
        {src && (
          <a className="icon-btn" href={src} target="_blank" rel="noreferrer" aria-label="Open in a new tab">
            <ExternalIcon />
          </a>
        )}
        {!src && appUrl && (
          <a className="icon-btn" href={appUrl} target="_blank" rel="noreferrer" aria-label="Open in a new tab">
            <ExternalIcon />
          </a>
        )}
      </header>

      <div className="frame-body">
        {phase === "loading" && (
          <div className="frame-loading">
            <Skeleton rows={4} />
            <p className="hint">Starting {name}…</p>
          </div>
        )}

        {phase === "down" && (
          <div className="frame-error">
            <WarningIcon size={30} />
            <h2>{name} isn't answering</h2>
            <p className="muted">The hub reached the app route but the container didn't answer cleanly.</p>
            {detail && <p className="hint mono">{detail}</p>}
            <div className="row center-row">
              <button className="btn primary" onClick={() => void load()}>
                Try again
              </button>
              <button className="btn ghost" onClick={() => navigate("/store")}>
                Back to store
              </button>
            </div>
          </div>
        )}

        {phase === "missing" && (
          <EmptyState
            icon={<StoreIcon size={26} />}
            title="Not installed"
            body="This app isn't installed on the hub any more."
          >
            <button className="btn primary" onClick={() => navigate("/store")}>
              Open store
            </button>
          </EmptyState>
        )}

        {phase === "ready" && src && (
          <>
            {!loaded && (
              <div className="frame-loading overlay">
                <Skeleton rows={3} />
              </div>
            )}
            <iframe
              key={`${src}#${token.current}`}
              className="frame"
              src={src}
              title={name}
              sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
              referrerPolicy="no-referrer"
              onLoad={() => setLoaded(true)}
            />
          </>
        )}
      </div>
    </main>
  );
}
