import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import type { Thread } from "../api";
import { api, streamEvents } from "../api";
import { ArrowDownIcon, BackIcon, ChatIcon, PlusIcon, ReloadIcon, StopIcon } from "../icons";
import { navigate } from "../router";
import { formatError, relativeTime } from "../text";
import { toast } from "../toast";
import { Composer } from "../components/Composer";
import type { Attachment } from "../components/Composer";
import { EmptyState, Skeleton } from "../components/Feedback";
import { MessageBubble } from "../components/MessageBubble";
import { ToolCard } from "../components/ToolCard";
import { DiffCard, QuestionCard } from "../components/Cards";
import { blocksOf, emptyEvents, eventsReducer } from "../events";

const STARTERS = [
  "What is running on this box right now?",
  "Check disk space and suggest what to clean up.",
  "Add a note to PLAN.md about today's work.",
];

export function Chat({ threadId }: { threadId?: string }) {
  const [threads, setThreads] = useState<Thread[]>([]);
  const [threadsLoading, setThreadsLoading] = useState(true);
  const [title, setTitle] = useState("");
  const [draft, setDraft] = useState("");
  const [ready, setReady] = useState(false);
  const [generation, setGeneration] = useState(0);
  const [reconnecting, setReconnecting] = useState(false);
  const [atBottom, setAtBottom] = useState(true);
  const [state, dispatch] = useReducer(eventsReducer, emptyEvents);

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const atBottomRef = useRef(true);
  const stateRef = useRef(state);
  const gapRef = useRef(false);
  const pending = useRef<{ id: string; prompt: string } | null>(null);
  stateRef.current = state;

  const blocks = useMemo(() => blocksOf(state.events), [state.events]);

  const loadThreads = useCallback(async () => {
    try {
      const result = await api.threads();
      setThreads(result.threads ?? []);
    } catch (err) {
      toast(formatError(err), "error");
    } finally {
      setThreadsLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadThreads();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible" && !stateRef.current.running) void loadThreads();
    }, 12000);
    return () => window.clearInterval(timer);
  }, [loadThreads]);

  // Load the thread snapshot before opening the stream.
  useEffect(() => {
    if (!threadId) {
      setReady(false);
      setTitle("");
      return;
    }
    let dead = false;
    setReady(false);
    setReconnecting(false);
    setDraft("");
    setAtBottom(true);
    atBottomRef.current = true;
    dispatch({ type: "reset", events: [], running: false });
    void (async () => {
      try {
        const result = await api.thread(threadId);
        if (dead) return;
        setTitle(result.thread.title);
        dispatch({ type: "reset", events: result.events ?? [], running: result.thread.status === "running" });
        setReady(true);
      } catch (err) {
        if (dead) return;
        toast(formatError(err), "error");
        navigate("/chat", { replace: true });
      }
    })();
    return () => {
      dead = true;
    };
  }, [threadId]);

  // Stream with resume-from-last-seq and exponential backoff.
  useEffect(() => {
    if (!threadId || !ready) return;
    let dead = false;
    let attempt = 0;
    let timer = 0;
    let close: (() => void) | undefined;

    function connect() {
      if (dead) return;
      close = streamEvents(threadId as string, stateRef.current.lastSeq, {
        onOpen: () => {
          attempt = 0;
          setReconnecting(false);
        },
        onEvent: (event) => dispatch({ type: "ingest", event }),
        onClose: () => {
          if (dead) return;
          const delay = Math.min(10_000, 400 * 2 ** attempt++);
          setReconnecting(true);
          timer = window.setTimeout(connect, delay * (0.7 + Math.random() * 0.6));
        },
      });
    }

    connect();
    return () => {
      dead = true;
      window.clearTimeout(timer);
      close?.();
    };
  }, [threadId, ready, generation]);

  // A sequence hole means we dropped a frame: reconnect from lastSeq.
  useEffect(() => {
    if (state.gap && !gapRef.current) {
      gapRef.current = true;
      setGeneration((value) => value + 1);
    } else if (!state.gap) {
      gapRef.current = false;
    }
  }, [state.gap]);

  const send = useCallback(
    async (text: string, attachments: Attachment[] = []): Promise<boolean> => {
      if (!threadId) return false;
      const trimmed = text.trim();
      const names = attachments.map((file) => file.name);
      const full = names.length ? `${trimmed}\n\n${names.map((name) => `Attached: ${name}`).join("\n")}` : trimmed;
      if (!full) return false;
      setDraft("");
      dispatch({ type: "sent" });
      try {
        const event = await api.send(threadId, full);
        dispatch({ type: "ingest", event });
        void loadThreads();
        return true;
      } catch (err) {
        toast(formatError(err), "error");
        setDraft(trimmed);
        return false;
      }
    },
    [threadId, loadThreads],
  );

  // A prompt queued while the new thread was still loading.
  useEffect(() => {
    const queued = pending.current;
    if (!ready || !threadId || !queued || queued.id !== threadId) return;
    pending.current = null;
    void send(queued.prompt);
  }, [ready, threadId, send]);

  const newChat = useCallback(
    async (prompt?: string) => {
      try {
        const thread = await api.newThread("New chat");
        pending.current = prompt ? { id: thread.id, prompt } : null;
        setThreads((current) => [thread, ...current]);
        navigate(`/chat/${thread.id}`);
      } catch (err) {
        toast(formatError(err), "error");
      }
    },
    [],
  );

  const stop = useCallback(async () => {
    if (!threadId) return;
    try {
      await api.cancel(threadId);
      dispatch({ type: "running", running: false });
      void loadThreads();
    } catch (err) {
      toast(formatError(err), "error");
    }
  }, [threadId, loadThreads]);

  const virtualizer = useVirtualizer({
    count: blocks.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 78,
    overscan: 8,
    getItemKey: (index) => blocks[index]?.seq ?? index,
  });

  const lastSignature = (() => {
    const last = blocks[blocks.length - 1];
    if (!last) return "";
    return last.kind === "text" ? `${last.seq}:${last.text.length}` : `${last.seq}:${last.kind}`;
  })();

  useEffect(() => {
    if (!ready || !threadId) return;
    atBottomRef.current = true;
    setAtBottom(true);
    const frame = requestAnimationFrame(() => {
      const el = scrollRef.current;
      if (el) el.scrollTop = el.scrollHeight;
      if (blocks.length) virtualizer.scrollToIndex(blocks.length - 1, { align: "end" });
    });
    return () => cancelAnimationFrame(frame);
  }, [ready, threadId]);

  useEffect(() => {
    if (!ready || !blocks.length) return;
    if (!atBottomRef.current) {
      setAtBottom(false);
      return;
    }
    let second = 0;
    const pin = () => {
      const el = scrollRef.current;
      if (el) el.scrollTop = el.scrollHeight;
      virtualizer.scrollToIndex(blocks.length - 1, { align: "end" });
    };
    const first = requestAnimationFrame(() => {
      pin();
      second = requestAnimationFrame(pin);
      setAtBottom(true);
    });
    return () => {
      cancelAnimationFrame(first);
      cancelAnimationFrame(second);
    };
  }, [lastSignature, blocks.length, ready]);

  const onScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const near = el.scrollHeight - el.scrollTop - el.clientHeight < 96;
    atBottomRef.current = near;
    setAtBottom(near);
  };

  const activeThread = threadId ? threads.find((thread) => thread.id === threadId) : undefined;
  const statusText = state.running
    ? "Working"
    : activeThread?.status === "done"
      ? "Finished"
      : activeThread?.status === "cancelled"
        ? "Stopped"
        : activeThread?.status === "error"
          ? "Failed"
          : "Idle";

  return (
    <main className={threadId ? "chat-layout in-thread" : "chat-layout"}>
      <aside className="threads" aria-label="Chats">
        <header className="threads-head">
          <h1>Chat</h1>
        </header>
        <div className="thread-list">
          {threadsLoading && <Skeleton rows={3} />}
          {!threadsLoading && threads.length === 0 && <p className="hint pad">No chats yet.</p>}
          {threads.map((thread) => (
            <button
              key={thread.id}
              className={thread.id === threadId ? "thread on" : "thread"}
              onClick={() => navigate(`/chat/${thread.id}`)}
            >
              <span className={`dot ${thread.status === "running" ? "live" : thread.status === "error" ? "danger" : "idle"}`} />
              <span className="thread-body">
                <span className="thread-title">{thread.title}</span>
                <span className="thread-meta">{relativeTime(thread.updatedAt)}</span>
              </span>
            </button>
          ))}
        </div>
        <div className="threads-foot">
          <button className="btn primary block" onClick={() => void newChat()}>
            <PlusIcon size={17} /> New chat
          </button>
        </div>
      </aside>

      <section className="convo">
        {!threadId ? (
          <div className="chat-empty">
            <EmptyState
              icon={<ChatIcon size={27} />}
              title="What should we work on?"
              body="Ask the agent to inspect the box, edit files, or run a command. It asks before anything risky."
            >
              <div className="starters">
                {STARTERS.map((starter) => (
                  <button key={starter} className="starter" onClick={() => void newChat(starter)}>
                    {starter}
                  </button>
                ))}
              </div>
            </EmptyState>
          </div>
        ) : (
          <>
            <header className="convo-head">
              <button className="icon-btn back-btn" aria-label="All chats" onClick={() => navigate("/chat")}>
                <BackIcon />
              </button>
              <div className="convo-title">
                <h1 className="convo-title-text">{title || "Chat"}</h1>
                <span className="convo-status">
                  {state.running && <span className="spinner" />}
                  {statusText}
                </span>
              </div>
              <button className="icon-btn" aria-label="Refresh thread" onClick={() => setGeneration((value) => value + 1)}>
                <ReloadIcon size={19} loading={state.running} />
              </button>
              {state.running && (
                <button className="btn small stop-btn" onClick={() => void stop()}>
                  <StopIcon size={13} /> Stop
                </button>
              )}
            </header>

            {reconnecting && (
              <div className="banner warn" role="status">
                Reconnecting to the hub…
              </div>
            )}

            <div
              className="chat-scroll"
              ref={scrollRef}
              onScroll={onScroll}
              aria-label="Conversation"
              role="log"
              aria-live="polite"
              aria-relevant="additions text"
            >
              <div className="chat-list" style={{ height: virtualizer.getTotalSize() }}>
                {virtualizer.getVirtualItems().map((item) => {
                  const block = blocks[item.index];
                  if (!block) return null;
                  const answered = block.kind === "question" && blocks.slice(item.index + 1).some((later) => later.kind === "text" && later.role === "user");
                  const streaming = state.running && item.index === blocks.length - 1 && block.kind === "text" && block.role === "assistant";
                  return (
                    <div
                      key={block.seq}
                      ref={virtualizer.measureElement}
                      data-index={item.index}
                      className="chat-row"
                      style={{ transform: `translateY(${item.start}px)` }}
                    >
                      {block.kind === "text" && <MessageBubble role={block.role} text={block.text} streaming={streaming} />}
                      {block.kind === "tool" && (
                        <ToolCard
                          name={block.name}
                          input={block.input}
                          status={block.status}
                          options={block.options}
                          answered={blocks.slice(item.index + 1).some((later) => later.kind === "text" && later.role === "user")}
                          onReply={(text) => void send(text)}
                        />
                      )}
                      {block.kind === "question" && (
                        <QuestionCard
                          text={block.text}
                          options={block.options}
                          answered={answered}
                          onReply={(text) => void send(text)}
                        />
                      )}
                      {block.kind === "diff" && <DiffCard summary={block.summary} patch={block.patch} />}
                      {block.kind === "done" && (
                        <div className="divider">
                          <span>{block.status === "cancelled" ? "Stopped" : "Done"}</span>
                        </div>
                      )}
                      {block.kind === "error" && (
                        <div className="run-error" role="alert">
                          {block.message}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
              {ready && blocks.length === 0 && <p className="chat-start hint">Send a message to start this chat.</p>}
            </div>

            {!atBottom && blocks.length > 0 && (
              <button
                className="jump"
                onClick={() => {
                  atBottomRef.current = true;
                  setAtBottom(true);
                  virtualizer.scrollToIndex(blocks.length - 1, { align: "end" });
                }}
              >
                <ArrowDownIcon size={16} /> Jump to latest
              </button>
            )}

            <Composer value={draft} onChange={setDraft} onSend={send} onStop={() => void stop()} running={state.running} disabled={!ready} />
          </>
        )}
      </section>
    </main>
  );
}
