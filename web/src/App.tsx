import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, type AppEntry, type ChatEvent, type Thread } from "./api";

type View = { name: "apps" } | { name: "chat"; threadId?: string } | { name: "app"; id: string };

export default function App() {
  const [view, setView] = useState<View>({ name: "apps" });
  const [paired, setPaired] = useState<boolean | null>(null);
  const [host, setHost] = useState("");
  const [version, setVersion] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState("");

  const refresh = useCallback(async () => {
    try {
      const s = await api.status();
      setPaired(s.paired);
      setHost(s.hostname);
      setVersion(s.version);
      if (!s.paired) setCode((await api.pairing()).code);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  return (
    <div className="shell">
      <header className="bar">
        <span className="brand">Yuntun</span>
        <span className="host">{host}</span>
        <nav className="tabs">
          <button className={view.name === "apps" ? "on" : ""} onClick={() => setView({ name: "apps" })}>
            Apps
          </button>
          <button className={view.name === "chat" ? "on" : ""} onClick={() => setView({ name: "chat" })}>
            Chat
          </button>
        </nav>
      </header>

      {error && (
        <p className="error" onClick={() => setError("")}>
          {error}
        </p>
      )}

      {paired === false && <Pairing code={code} onPaired={() => void refresh()} onError={setError} />}
      {paired === true && view.name === "apps" && (
        <Launcher onOpen={(id) => setView({ name: "app", id })} onError={setError} />
      )}
      {paired === true && view.name === "chat" && (
        <Chat initialThread={view.threadId} onError={setError} />
      )}
      {paired === true && view.name === "app" && (
        <AppFrame id={view.id} onBack={() => setView({ name: "apps" })} onError={setError} />
      )}

      <footer className="foot">
        <span>{version}</span>
        <span>{paired ? "paired" : "unpaired"}</span>
      </footer>
    </div>
  );
}

function Pairing(props: { code: string; onPaired: () => void; onError: (m: string) => void }) {
  const [input, setInput] = useState("");
  const [name, setName] = useState("");
  return (
    <section className="card narrow">
      <h2>Pair this box</h2>
      <p className="muted">The code is printed in the hub log and rotates on restart.</p>
      <code className="code">{props.code || "…"}</code>
      <form
        onSubmit={async (ev) => {
          ev.preventDefault();
          try {
            await api.pair(input, name);
            props.onPaired();
          } catch (err) {
            props.onError(err instanceof Error ? err.message : String(err));
          }
        }}
      >
        <label>
          Code
          <input value={input} onChange={(e) => setInput(e.target.value)} autoComplete="one-time-code" />
        </label>
        <label>
          Your name
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <button type="submit">Pair</button>
      </form>
    </section>
  );
}

function Launcher(props: { onOpen: (id: string) => void; onError: (m: string) => void }) {
  const [apps, setApps] = useState<AppEntry[]>([]);
  const load = useCallback(async () => {
    try {
      setApps((await api.apps()).apps);
    } catch (err) {
      props.onError(err instanceof Error ? err.message : String(err));
    }
  }, [props]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <main className="grid">
      {apps.map((app) => (
        <article key={app.id} className="card">
          <h3>{app.name}</h3>
          <p className="muted">{app.summary}</p>
          {app.perms.length > 0 && (
            <ul className="perms">
              {app.perms.map((p) => (
                <li key={p.name} title={p.why}>
                  {p.name}
                </li>
              ))}
            </ul>
          )}
          {app.installed ? (
            <div className="row">
              <button onClick={() => props.onOpen(app.id)}>Open</button>
              <button
                className="ghost"
                onClick={async () => {
                  try {
                    await api.remove(app.id, true);
                    void load();
                  } catch (err) {
                    props.onError(err instanceof Error ? err.message : String(err));
                  }
                }}
              >
                Remove
              </button>
              <span className={`pill ${app.status ?? ""}`}>{app.status ?? "unknown"}</span>
            </div>
          ) : (
            <Install app={app} onDone={load} onError={props.onError} />
          )}
        </article>
      ))}
      {apps.length === 0 && <p className="muted">No catalog apps found.</p>}
    </main>
  );
}

function Install(props: { app: AppEntry; onDone: () => void; onError: (m: string) => void }) {
  const [open, setOpen] = useState(false);
  const [values, setValues] = useState<Record<string, string>>({});
  const [perms, setPerms] = useState<string[]>(props.app.perms.map((p) => p.name));

  return (
    <div className="col">
      {!open && <button onClick={() => setOpen(true)}>Install</button>}
      {open && (
        <form
          onSubmit={async (ev) => {
            ev.preventDefault();
            try {
              await api.install(props.app.id, values, perms);
              props.onDone();
            } catch (err) {
              props.onError(err instanceof Error ? err.message : String(err));
            }
          }}
        >
          {props.app.fields.map((f) => (
            <label key={f.key}>
              {f.label}
              <input
                type={f.secret ? "password" : "text"}
                required={f.required}
                placeholder={f.default}
                value={values[f.key] ?? ""}
                onChange={(e) => setValues({ ...values, [f.key]: e.target.value })}
              />
            </label>
          ))}
          {props.app.perms.map((p) => (
            <label key={p.name} className="check">
              <input
                type="checkbox"
                checked={perms.includes(p.name)}
                onChange={(e) =>
                  setPerms(e.target.checked ? [...perms, p.name] : perms.filter((n) => n !== p.name))
                }
              />
              {p.name}
            </label>
          ))}
          <button type="submit">Confirm install</button>
        </form>
      )}
    </div>
  );
}

function AppFrame(props: { id: string; onBack: () => void; onError: (m: string) => void }) {
  const [url, setUrl] = useState("");

  useEffect(() => {
    void (async () => {
      try {
        setUrl((await api.ticket(props.id)).url);
      } catch (err) {
        props.onError(err instanceof Error ? err.message : String(err));
      }
    })();
  }, [props]);

  return (
    <main className="frameWrap">
      <div className="row">
        <button className="ghost" onClick={props.onBack}>
          ← Back
        </button>
        {url && (
          <a href={url} target="_blank" rel="noreferrer">
            Open in tab
          </a>
        )}
      </div>
      {url && <iframe className="frame" src={url} title={props.id} />}
    </main>
  );
}

function Chat(props: { initialThread?: string; onError: (m: string) => void }) {
  const [threads, setThreads] = useState<Thread[]>([]);
  const [active, setActive] = useState<string | undefined>(props.initialThread);
  const [events, setEvents] = useState<ChatEvent[]>([]);
  const [text, setText] = useState("");
  const sock = useRef<WebSocket | null>(null);
  const bottom = useRef<HTMLDivElement | null>(null);

  const loadThreads = useCallback(async () => {
    try {
      setThreads((await api.threads()).threads);
    } catch (err) {
      props.onError(err instanceof Error ? err.message : String(err));
    }
  }, [props]);

  useEffect(() => {
    void loadThreads();
  }, [loadThreads]);

  useEffect(() => {
    if (!active) return;
    let since = 0;
    setEvents([]);
    void (async () => {
      try {
        const { events: initial } = await api.thread(active);
        since = initial.at(-1)?.seq ?? 0;
        setEvents(initial);
      } catch (err) {
        props.onError(err instanceof Error ? err.message : String(err));
      }
    })();

    const proto = location.protocol === "https:" ? "wss" : "ws";
    const ws = new WebSocket(`${proto}://${location.host}/api/chat/threads/${active}/events?since=${since}`);
    sock.current = ws;
    ws.onmessage = (msg) => {
      const ev = JSON.parse(String(msg.data)) as ChatEvent;
      setEvents((prev) => (prev.some((p) => p.seq === ev.seq) ? prev : [...prev, ev]));
    };
    ws.onerror = () => props.onError("event stream dropped");
    return () => {
      ws.close();
      sock.current = null;
    };
  }, [active, props]);

  useEffect(() => {
    bottom.current?.scrollIntoView({ block: "end" });
  }, [events]);

  const sorted = useMemo(() => [...events].sort((a, b) => a.seq - b.seq), [events]);

  return (
    <main className="chat">
      <aside className="sidebar">
        <button
          onClick={async () => {
            try {
              const t = await api.newThread("New chat");
              await loadThreads();
              setActive(t.id);
            } catch (err) {
              props.onError(err instanceof Error ? err.message : String(err));
            }
          }}
        >
          New chat
        </button>
        {threads.map((t) => (
          <button
            key={t.id}
            className={t.id === active ? "thread on" : "thread"}
            onClick={() => setActive(t.id)}
          >
            {t.title}
          </button>
        ))}
      </aside>
      <section className="convo">
        <div className="events">
          {sorted.map((ev) => (
            <EventRow key={ev.seq} ev={ev} />
          ))}
          <div ref={bottom} />
        </div>
        <form
          className="composer"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!active || !text.trim()) return;
            const t = text;
            setText("");
            try {
              await api.send(active, t);
            } catch (err) {
              props.onError(err instanceof Error ? err.message : String(err));
            }
          }}
        >
          <input value={text} onChange={(e) => setText(e.target.value)} placeholder="Ask the agent…" disabled={!active} />
          <button type="submit" disabled={!active}>
            Send
          </button>
          {active && (
            <button type="button" className="ghost" onClick={() => void api.cancel(active)}>
              Stop
            </button>
          )}
        </form>
      </section>
    </main>
  );
}

function EventRow(props: { ev: ChatEvent }) {
  const { ev } = props;
  if (ev.type === "text") {
    return (
      <p className={`bubble ${ev.data.role === "user" ? "me" : "bot"}`}>{ev.data.text}</p>
    );
  }
  if (ev.type === "tool") return <pre className="tool">$ {ev.data.input ?? ev.data.name}</pre>;
  if (ev.type === "diff") return <pre className="tool">{ev.data.text ?? ev.data.message}</pre>;
  if (ev.type === "question") return <p className="question">{ev.data.text}</p>;
  if (ev.type === "error") return <p className="error">{ev.data.message}</p>;
  return null;
}
