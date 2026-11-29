import { useSyncExternalStore } from "react";

export type Route =
  | { name: "pair" }
  | { name: "store" }
  | { name: "chat"; threadId?: string }
  | { name: "app"; id: string }
  | { name: "settings" };

const listeners = new Set<() => void>();
let cachedHash = "";

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  const onChange = () => listener();
  window.addEventListener("hashchange", onChange);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("hashchange", onChange);
  };
}

function snapshot(): string {
  const hash = window.location.hash;
  if (hash !== cachedHash) cachedHash = hash;
  return cachedHash;
}

function decode(part: string): string {
  try {
    return decodeURIComponent(part);
  } catch {
    return part;
  }
}

export function parseRoute(hash: string): Route {
  const path = hash.replace(/^#/, "").split("?")[0] ?? "";
  const parts = path.split("/").filter(Boolean);
  switch (parts[0]) {
    case "pair":
      return { name: "pair" };
    case "chat":
      return parts[1] ? { name: "chat", threadId: decode(parts[1]) } : { name: "chat" };
    case "app":
      return parts[1] ? { name: "app", id: decode(parts[1]) } : { name: "store" };
    case "settings":
      return { name: "settings" };
    default:
      return { name: "store" };
  }
}

export function navigate(hash: string, options: { replace?: boolean } = {}): void {
  const target = hash.startsWith("#") ? hash : `#${hash}`;
  if (window.location.hash === target) return;
  if (options.replace) {
    history.replaceState(null, "", target);
    for (const listener of listeners) listener();
  } else {
    window.location.hash = target;
  }
  window.scrollTo({ top: 0 });
}

export function useRouteHash(): string {
  return useSyncExternalStore(subscribe, snapshot, () => "");
}
