import { useSyncExternalStore } from "react";

export type Toast = { id: number; message: string; tone: "info" | "success" | "error" };

let toasts: Toast[] = [];
let nextId = 1;
const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function dismissToast(id: number): void {
  toasts = toasts.filter((toast) => toast.id !== id);
  emit();
}

export function toast(message: string, tone: Toast["tone"] = "info"): void {
  const existing = toasts.find((item) => item.message === message && item.tone === tone);
  if (existing) {
    dismissToast(existing.id);
  }
  const id = nextId++;
  toasts = [...toasts.slice(-2), { id, message, tone }];
  emit();
  window.setTimeout(() => dismissToast(id), tone === "error" ? 6000 : 3500);
}

export function useToasts(): Toast[] {
  return useSyncExternalStore(
    subscribe,
    () => toasts,
    () => toasts,
  );
}
