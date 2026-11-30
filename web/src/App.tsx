import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Status } from "./api";
import { api, UNAUTHORIZED_EVENT } from "./api";
import { dismissToast, toast, useToasts } from "./toast";
import { navigate, parseRoute, useRouteHash } from "./router";
import { AppFrame } from "./screens/AppFrame";
import { Chat } from "./screens/Chat";
import { Pairing } from "./screens/Pairing";
import { Settings } from "./screens/Settings";
import { Store } from "./screens/Store";
import { TabBar } from "./components/TabBar";
import { ToastHost } from "./components/Toast";
import { Skeleton } from "./components/Feedback";
import { formatError } from "./text";
import { useKeyboardViewport } from "./useKeyboardViewport";
import { shouldAnnounceUnauthorized } from "./unauthorized";

export default function App() {
  const hash = useRouteHash();
  const route = useMemo(() => parseRoute(hash), [hash]);
  const [status, setStatus] = useState<Status | null>(null);
  const [bootError, setBootError] = useState("");
  const toasts = useToasts();
  const resumedApp = useRef(false);
  const pairedRef = useRef(false);
  const bootedAt = useRef(Date.now());
  const routeName = route.name;
  const routeNameRef = useRef(routeName);
  routeNameRef.current = routeName;
  useKeyboardViewport();

  const refresh = useCallback(async () => {
    try {
      const next = await api.status();
      setStatus(next);
      setBootError("");
    } catch (err) {
      setBootError(formatError(err));
    }
  }, []);

  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void refresh();
    }, 30000);
    return () => window.clearInterval(timer);
  }, [refresh]);

  useEffect(() => {
    pairedRef.current = !!status?.paired;
  }, [status]);

  useEffect(() => {
    const onUnauthorized = () => {
      const paired = pairedRef.current;
      setStatus((current) => (current ? { ...current, paired: false } : { paired: false, version: "", hostname: "" }));
      if (shouldAnnounceUnauthorized({ paired, routeName: routeNameRef.current, bootedAt: bootedAt.current })) {
        toast("This device is no longer paired.", "error");
      }
    };
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
  }, []);

  useEffect(() => {
    if (!status) return;
    if (status.paired) {
      if (route.name === "pair") navigate("/store", { replace: true });
    } else if (route.name !== "pair" && route.name !== "settings") {
      navigate("/pair", { replace: true });
    }
  }, [status, route]);

  // The proxy sends unauthenticated app hits to /.?app=<id>; resume them after pairing.
  useEffect(() => {
    if (!status?.paired || resumedApp.current) return;
    resumedApp.current = true;
    const app = new URLSearchParams(location.search).get("app");
    if (!app) return;
    navigate(`/app/${encodeURIComponent(app)}`, { replace: true });
    history.replaceState(null, "", location.pathname + location.hash);
  }, [status]);

  useEffect(() => {
    const names: Record<string, string> = {
      pair: "Pair",
      store: "Store",
      chat: "Chat",
      settings: "Settings",
      app: "App",
    };
    document.title = `${names[route.name] ?? "Yuntun"} · Yuntun`;
  }, [route]);

  if (!status) {
    return (
      <div className="boot">
        <div className="brand-mark small">Y</div>
        {bootError ? (
          <>
            <h1>Can't reach the hub</h1>
            <p className="muted">{bootError}</p>
            <button className="btn primary" onClick={() => void refresh()}>
              Retry
            </button>
          </>
        ) : (
          <div className="boot-skeleton">
            <Skeleton rows={3} />
          </div>
        )}
      </div>
    );
  }

  const showTabs = status.paired && route.name !== "app" && route.name !== "pair";

  return (
    <div className={route.name === "app" ? "app app-frame-mode" : route.name === "pair" ? "app app-bare-mode" : "app"}>
      <div className="app-scroll">
        {route.name === "pair" && (
          <Pairing
            onPaired={() => {
              setStatus((current) => (current ? { ...current, paired: true } : current));
              navigate("/store", { replace: true });
            }}
          />
        )}
        {route.name === "store" && status.paired && <Store />}
        {route.name === "chat" && status.paired && <Chat key="chat" threadId={route.threadId} />}
        {route.name === "app" && status.paired && <AppFrame id={route.id} key={route.id} />}
        {route.name === "settings" && (
          <Settings status={status} unpaired={!status.paired} onRefresh={() => void refresh()} />
        )}
        {route.name === "store" && !status.paired && null}
        {route.name === "chat" && !status.paired && null}
        {route.name === "app" && !status.paired && null}
      </div>
      {showTabs && <TabBar route={route} />}
      <ToastHost toasts={toasts} onDismiss={dismissToast} />
    </div>
  );
}
