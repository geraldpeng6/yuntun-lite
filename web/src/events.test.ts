import { describe, expect, it } from "vitest";
import type { ChatEvent } from "./api";
import { blocksOf, emptyEvents, eventsReducer } from "./events";

function text(seq: number, value: string, role: "user" | "assistant" = "assistant"): ChatEvent {
  return { seq, at: seq, type: "text", data: { role, text: value } };
}

function tool(seq: number, status: "pending" | "in_progress" | "ok"): ChatEvent {
  return { seq, at: seq, type: "tool", data: { name: "shell", input: "ls", status } };
}

function done(seq: number): ChatEvent {
  return { seq, at: seq, type: "done", data: { status: "ok" } };
}

describe("eventsReducer", () => {
  it("resets order and dedupes by seq", () => {
    const state = eventsReducer(emptyEvents, {
      type: "reset",
      events: [text(3, "c"), text(1, "a"), text(3, "c")],
      running: false,
    });
    expect(state.events.map((event) => event.seq)).toEqual([1, 3]);
    expect(state.lastSeq).toBe(3);
  });

  it("resets to empty when the snapshot has no events", () => {
    const state = eventsReducer(
      { events: [text(1, "a")], lastSeq: 1, gap: true, running: true },
      { type: "reset", events: null, running: false },
    );
    expect(state).toEqual({ events: [], lastSeq: 0, gap: false, running: false });
  });

  it("ingests the next frame and ignores replays", () => {
    const first = eventsReducer(emptyEvents, { type: "ingest", event: text(1, "a") });
    const second = eventsReducer(first, { type: "ingest", event: text(2, "b") });
    const replay = eventsReducer(second, { type: "ingest", event: text(2, "b") });
    expect(replay).toBe(second);
    expect(replay.lastSeq).toBe(2);
    expect(replay.events).toHaveLength(2);
  });

  it("treats a thread's first global seq as the baseline, not a hole", () => {
    const state = eventsReducer({ ...emptyEvents }, { type: "ingest", event: text(163, "ping", "user") });
    expect(state.events).toHaveLength(1);
    expect(state.lastSeq).toBe(163);
    expect(state.gap).toBe(false);
    expect(state.running).toBe(true);
  });

  it("holds an out-of-order frame and fills the gap after resume", () => {
    let state = eventsReducer(emptyEvents, { type: "ingest", event: text(1, "a") });
    state = eventsReducer(state, { type: "ingest", event: text(2, "b") });
    state = eventsReducer(state, { type: "ingest", event: text(4, "d") });
    expect(state.gap).toBe(true);
    expect(state.events.map((event) => event.seq)).toEqual([1, 2]);
    expect(state.lastSeq).toBe(2);

    state = eventsReducer(state, { type: "ingest", event: text(3, "c") });
    expect(state.gap).toBe(false);
    state = eventsReducer(state, { type: "ingest", event: text(4, "d") });
    expect(state.events.map((event) => event.seq)).toEqual([1, 2, 3, 4]);
  });

  it("inserts a late frame that arrived behind the stream", () => {
    let state = eventsReducer(emptyEvents, { type: "reset", events: [text(1, "a"), text(3, "c")], running: false });
    state = eventsReducer(state, { type: "ingest", event: text(2, "b") });
    expect(state.events.map((event) => event.seq)).toEqual([1, 2, 3]);
    expect(eventsReducer(state, { type: "ingest", event: text(2, "b") })).toBe(state);
  });

  it("tracks running through send, user text and done", () => {
    let state = eventsReducer(emptyEvents, { type: "sent" });
    expect(state.running).toBe(true);
    state = eventsReducer(state, { type: "ingest", event: text(1, "go", "user") });
    state = eventsReducer(state, { type: "ingest", event: done(2) });
    expect(state.running).toBe(false);
  });
});

describe("blocksOf", () => {
  it("coalesces adjacent assistant text and merges tool updates", () => {
    const blocks = blocksOf([text(1, "Hel"), text(2, "lo"), tool(3, "in_progress"), tool(4, "ok")]);
    expect(blocks).toHaveLength(2);
    expect(blocks[0]).toMatchObject({ kind: "text", text: "Hello" });
    expect(blocks[1]).toMatchObject({ kind: "tool", status: "ok" });
  });

  it("keeps user and assistant bubbles apart", () => {
    const blocks = blocksOf([text(1, "hi", "user"), text(2, "hello")]);
    expect(blocks).toHaveLength(2);
  });
});
