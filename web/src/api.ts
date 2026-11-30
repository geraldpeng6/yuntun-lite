export type Status = { version: string; paired: boolean; hostname: string };

export type AppField = {
  key: string;
  label: string;
  required?: boolean;
  secret?: boolean;
  default?: string;
  help?: string;
  placeholder?: string;
  type?: "text" | "password" | "url" | "number";
};

export type AppPerm = { name: string; why: string };

export type AppStatus = "running" | "error";

export type AppEntry = {
  id: string;
  name: string;
  summary: string;
  icon?: string;
  category?: string;
  version?: string;
  perms: AppPerm[];
  fields: AppField[];
  installed: boolean;
  status?: AppStatus;
  url?: string;
};

export type ThreadStatus = "idle" | "running" | "done" | "cancelled" | "error";

export type Thread = {
  id: string;
  title: string;
  status: ThreadStatus;
  createdAt: number;
  updatedAt: number;
};

export type ToolStatus = "pending" | "in_progress" | "ok" | "error" | "cancelled";

export type ChatEvent =
  | { seq: number; at: number; type: "text"; data: { role: "user" | "assistant"; text: string } }
  | {
      seq: number;
      at: number;
      type: "tool";
      data: { name: string; input?: string; status: ToolStatus; options?: string[] };
    }
  | { seq: number; at: number; type: "question"; data: { text: string; options?: string[] } }
  | { seq: number; at: number; type: "diff"; data: { summary: string; patch?: string } }
  | { seq: number; at: number; type: "done"; data: { status: "ok" | "cancelled" } }
  | { seq: number; at: number; type: "error"; data: { message: string } };

export type InstallResult = { ok: boolean; status: AppStatus; port?: number; error?: string };

export const UNAUTHORIZED_EVENT = "yuntun:unauthorized";

export class ApiError extends Error {
  status: number;

  constructor(message: string, status: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

function messageFor(status: number, body: unknown): string {
  if (body && typeof body === "object" && "error" in body && typeof body.error === "string" && body.error) {
    return body.error;
  }
  switch (status) {
    case 400:
      return "Check the highlighted values.";
    case 401:
      return "Pair this device with the hub first.";
    case 403:
      return "That pairing code didn't match.";
    case 404:
      return "Not found.";
    case 409:
      return "No free port is available.";
    case 502:
      return "The app didn't start.";
    default:
      return `Request failed (${status}).`;
  }
}

async function bodyOf(res: Response): Promise<unknown> {
  const text = await res.text();
  if (!text) return null;
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

async function raw(method: string, path: string, body?: unknown): Promise<{ res: Response; data: unknown }> {
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: body === undefined ? undefined : { "content-type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("Can't reach the hub. Check the connection.", 0);
  }
  const data = await bodyOf(res);
  if (res.status === 401) {
    window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
  }
  return { res, data };
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const { res, data } = await raw(method, path, body);
  if (!res.ok) throw new ApiError(messageFor(res.status, data), res.status);
  return data as T;
}

const enc = encodeURIComponent;

export const api = {
  status: () => call<Status>("GET", "/api/status"),
  pairing: () => call<{ code: string }>("GET", "/api/pairing"),
  pair: (code: string, name: string) => call<{ ok: boolean }>("POST", "/api/pair", { code, name }),

  apps: () => call<{ apps: AppEntry[] }>("GET", "/api/apps"),
  app: (id: string) => call<AppEntry>("GET", `/api/apps/${enc(id)}`),
  async install(id: string, fields: Record<string, string>, perms: string[]): Promise<InstallResult> {
    const { res, data } = await raw("POST", `/api/apps/${enc(id)}/install`, { fields, perms });
    if (res.status === 502 && data && typeof data === "object" && "status" in data) {
      return data as InstallResult;
    }
    if (!res.ok) throw new ApiError(messageFor(res.status, data), res.status);
    return data as InstallResult;
  },
  remove: (id: string, purge: boolean) =>
    call<{ ok: boolean }>("DELETE", `/api/apps/${enc(id)}${purge ? "?purge=1" : ""}`),
  ticket: (id: string) => call<{ url: string }>("POST", `/api/apps/${enc(id)}/ticket`),

  threads: () => call<{ threads: Thread[] }>("GET", "/api/chat/threads"),
  newThread: (title: string) => call<Thread>("POST", "/api/chat/threads", { title }),
  thread: (id: string) =>
    call<{ thread: Thread; events: ChatEvent[] | null }>("GET", `/api/chat/threads/${enc(id)}`),
  send: (id: string, text: string) =>
    call<ChatEvent>("POST", `/api/chat/threads/${enc(id)}/messages`, { text }),
  cancel: (id: string) => call<{ ok: boolean }>("POST", `/api/chat/threads/${enc(id)}/cancel`),
};

export type StreamHandlers = {
  onOpen?: () => void;
  onEvent: (event: ChatEvent) => void;
  onClose?: (retryable: boolean) => void;
};

const EVENT_TYPES: Record<string, true> = {
  text: true,
  tool: true,
  question: true,
  diff: true,
  done: true,
  error: true,
};

export function parseEvent(raw: string): ChatEvent | null {
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!value || typeof value !== "object") return null;
  if (!("seq" in value) || !("type" in value) || !("data" in value)) return null;
  const { seq, type, data } = value;
  if (typeof seq !== "number" || typeof type !== "string" || type in EVENT_TYPES === false) return null;
  if (!data || typeof data !== "object") return null;
  const at = "at" in value ? value.at : undefined;
  return {
    seq,
    type,
    at: typeof at === "number" ? at : Date.now(),
    data,
  } as ChatEvent;
}

export function streamEvents(threadId: string, since: number, handlers: StreamHandlers): () => void {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const url = `${proto}//${location.host}/api/chat/threads/${enc(threadId)}/events?since=${Math.max(0, since)}`;
  const ws = new WebSocket(url);
  let closed = false;

  ws.onopen = () => {
    if (!closed) handlers.onOpen?.();
  };
  ws.onmessage = (message) => {
    if (closed) return;
    if (typeof message.data !== "string") return;
    const event = parseEvent(message.data);
    if (event) handlers.onEvent(event);
  };
  ws.onclose = () => {
    if (!closed) handlers.onClose?.(true);
  };
  ws.onerror = () => {
    // onclose follows; nothing else to do.
  };

  return () => {
    closed = true;
    ws.close();
  };
}
