import { useSyncExternalStore } from "react";

export type Theme = "system" | "light" | "dark";

const KEY = "yuntun:theme";
const listeners = new Set<() => void>();
const query = window.matchMedia("(prefers-color-scheme: dark)");

function stored(): Theme {
  const value = localStorage.getItem(KEY);
  return value === "light" || value === "dark" ? value : "system";
}

let current: Theme = stored();

function emit(): void {
  for (const listener of listeners) listener();
}

function paint(): void {
  const dark = current === "dark" || (current === "system" && query.matches);
  const root = document.documentElement;
  if (current === "system") root.removeAttribute("data-theme");
  else root.setAttribute("data-theme", current);
  root.style.colorScheme = dark ? "dark" : "light";
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", dark ? "#101412" : "#f7f6f3");
}

export function initTheme(): void {
  paint();
  query.addEventListener("change", () => {
    if (current === "system") paint();
  });
}

export function getTheme(): Theme {
  return current;
}

export function setTheme(theme: Theme): void {
  current = theme;
  localStorage.setItem(KEY, theme);
  paint();
  emit();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useTheme(): Theme {
  return useSyncExternalStore(subscribe, getTheme, getTheme);
}
