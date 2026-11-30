import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { AppEntry } from "../api";
import { api } from "../api";
import { AppCard } from "../components/AppCard";
import { EmptyState, Skeleton } from "../components/Feedback";
import { PermissionSheet } from "../components/PermissionSheet";
import { ScreenHeader } from "../components/ScreenHeader";
import { ReloadIcon, SearchIcon, StoreIcon } from "../icons";
import { navigate } from "../router";
import { formatError } from "../text";
import { toast } from "../toast";

export function Store() {
  const [apps, setApps] = useState<AppEntry[]>([]);
  const [phase, setPhase] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("All");
  const [selected, setSelected] = useState<string | null>(null);
  const loaded = useRef(false);
  const [refreshing, setRefreshing] = useState(false);

  const load = useCallback(async (silent = false) => {
    if (!silent) setPhase((current) => (current === "ready" ? current : "loading"));
    try {
      const result = await api.apps();
      setApps(result.apps);
      setPhase("ready");
      setError("");
      loaded.current = true;
    } catch (err) {
      const message = formatError(err);
      setError(message);
      if (!loaded.current) setPhase("error");
      if (silent) toast(message, "error");
    }
  }, []);

  const refresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await load();
    } finally {
      setRefreshing(false);
    }
  }, [load]);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load(true);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [load]);

  const categories = useMemo(() => {
    const unique = new Set<string>();
    for (const app of apps) if (app.category) unique.add(app.category);
    return ["All", ...Array.from(unique).sort((a, b) => a.localeCompare(b))];
  }, [apps]);

  const visible = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return apps.filter((app) => {
      if (category !== "All" && app.category !== category) return false;
      if (!needle) return true;
      return `${app.name} ${app.summary} ${app.category ?? ""}`.toLowerCase().includes(needle);
    });
  }, [apps, category, query]);

  const active = selected ? apps.find((app) => app.id === selected) : undefined;
  const installed = apps.filter((app) => app.installed).length;
  const running = apps.filter((app) => app.installed && app.status === "running").length;

  return (
    <main className="screen store">
      <ScreenHeader
        title="Store"
        subtitle={installed ? `${installed} installed · ${running} running` : "Apps for your box"}
        actions={
          <button className="icon-btn" aria-label="Refresh apps" onClick={() => void refresh()} disabled={refreshing}>
            <ReloadIcon loading={refreshing} />
          </button>
        }
      />

      <div className="store-tools">
        <label className="search">
          <SearchIcon size={18} />
          <input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Search apps"
            aria-label="Search apps"
            type="search"
          />
        </label>
        <div className="chips" role="group" aria-label="Categories">
          {categories.map((item) => (
            <button
              key={item}
              className={item === category ? "chip on" : "chip"}
              aria-pressed={item === category}
              onClick={() => setCategory(item)}
            >
              {item}
            </button>
          ))}
        </div>
      </div>

      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="btn small" onClick={() => void load()}>
            Retry
          </button>
        </div>
      )}

      {phase === "loading" && (
        <div className="app-grid" aria-label="Loading apps">
          {Array.from({ length: 4 }, (_, index) => (
            <div className="app-card skeleton-card" key={index}>
              <Skeleton rows={2} />
            </div>
          ))}
        </div>
      )}

      {phase !== "loading" && (
        <div className="app-grid">
          {visible.map((app) => (
            <AppCard key={app.id} app={app} onOpen={(target) => setSelected(target.id)} />
          ))}
        </div>
      )}

      {phase === "ready" && visible.length === 0 && (
        <EmptyState
          icon={<StoreIcon size={26} />}
          title={apps.length ? "Nothing matches" : "The catalog is empty"}
          body={apps.length ? "Try another category or clear the search." : "Add an app manifest to the hub's catalog directory."}
        />
      )}

      {phase === "ready" && apps.length > 0 && visible.length > 0 && (
        <p className="foot-note">Apps run locally on this box. Install only what you trust.</p>
      )}

      {active && (
        <PermissionSheet
          app={active}
          onClose={() => setSelected(null)}
          onRefresh={() => void load(true)}
          onOpen={() => {
            setSelected(null);
            navigate(`/app/${active.id}`);
          }}
          onError={(message) => toast(message, "error")}
        />
      )}
    </main>
  );
}
