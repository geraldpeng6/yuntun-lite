export type Status = { version: string; paired: boolean; hostname: string };

export type AppField = { key: string; label: string; required: boolean; secret: boolean; default: string };
export type AppPerm = { name: string; why: string };

export type AppEntry = {
  id: string;
  name: string;
  summary: string;
  version: string;
  perms: AppPerm[];
  fields: AppField[];
  installed: boolean;
  status?: string;
  port?: number;
};

export type Thread = { id: string; title: string; status: string; createdAt: number; updatedAt: number };

export type EventData = { role?: string; text?: string; name?: string; input?: string; message?: string; status?: string };
export type ChatEvent = { seq: number; type: string; at: number; data: EventData };

function errorMessage(data: unknown): string | undefined {
  if (typeof data === "object" && data !== null && "error" in data && typeof data.error === "string") {
    return data.error;
  }
  return undefined;
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers: body === undefined ? {} : { "content-type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  const data: unknown = text ? JSON.parse(text) : {};
  if (!res.ok) throw new Error(errorMessage(data) ?? res.statusText);
  return data as T;
}

export const api = {
  status: () => call<Status>("GET", "/api/status"),
  pairing: () => call<{ code: string }>("GET", "/api/pairing"),
  pair: (code: string, name: string) => call<{ ok: boolean }>("POST", "/api/pair", { code, name }),
  apps: () => call<{ apps: AppEntry[] }>("GET", "/api/apps"),
  app: (id: string) => call<AppEntry>("GET", `/api/apps/${id}`),
  install: (id: string, fields: Record<string, string>, perms: string[]) =>
    call<{ ok: boolean; status: string }>("POST", `/api/apps/${id}/install`, { fields, perms }),
  remove: (id: string, purge: boolean) =>
    call<{ ok: boolean }>("DELETE", `/api/apps/${id}${purge ? "?purge=1" : ""}`),
  ticket: (id: string) => call<{ url: string }>("POST", `/api/apps/${id}/ticket`),
  threads: () => call<{ threads: Thread[] }>("GET", "/api/chat/threads"),
  newThread: (title: string) => call<Thread>("POST", "/api/chat/threads", { title }),
  thread: (id: string) => call<{ thread: Thread; events: ChatEvent[] }>("GET", `/api/chat/threads/${id}`),
  send: (id: string, text: string) => call<ChatEvent>("POST", `/api/chat/threads/${id}/messages`, { text }),
  cancel: (id: string) => call<{ ok: boolean }>("POST", `/api/chat/threads/${id}/cancel`),
};
