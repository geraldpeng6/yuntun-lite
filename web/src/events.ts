import type { ChatEvent } from "./api";

export type EventState = {
  events: ChatEvent[];
  lastSeq: number;
  gap: boolean;
  running: boolean;
};

export type EventAction =
  | { type: "reset"; events: ChatEvent[] | null | undefined; running: boolean }
  | { type: "ingest"; event: ChatEvent }
  | { type: "sent" }
  | { type: "running"; running: boolean }
  | { type: "gap"; gap: boolean };

export const emptyEvents: EventState = { events: [], lastSeq: 0, gap: false, running: false };

function bySeq(events: ChatEvent[] | null | undefined): ChatEvent[] {
  const all = events ?? [];
  const ordered: ChatEvent[] = [];
  const seen = new Set<number>();
  for (const event of all) {
    if (!seen.has(event.seq)) {
      seen.add(event.seq);
      ordered.push(event);
    }
  }
  return ordered.sort((a, b) => a.seq - b.seq);
}

const OPEN_TOOL: Record<string, true> = { pending: true, in_progress: true };

export function eventsReducer(state: EventState, action: EventAction): EventState {
  switch (action.type) {
    case "reset": {
      const events = bySeq(action.events);
      return {
        events,
        lastSeq: events.length ? events[events.length - 1].seq : 0,
        gap: false,
        running: action.running,
      };
    }
    case "ingest": {
      const event = action.event;
      if (state.events.some((existing) => existing.seq === event.seq)) return state;
      if (event.seq <= state.lastSeq) {
        // A POST response can land after a newer streamed frame; keep it in order.
        const running = event.type === "text" && event.data.role === "user" ? true : state.running;
        return { ...state, events: bySeq([...state.events, event]), running };
      }
      // Sequence numbers are global, so a thread's first event rarely starts
      // at 1: with no local events the first frame is the baseline, not a hole.
      if (!state.events.length) {
        const running = event.type === "text" && event.data.role === "user" ? true : state.running;
        return { events: [event], lastSeq: event.seq, gap: false, running };
      }
      if (event.seq > state.lastSeq + 1) {
        // A hole: hold the out-of-order frame until the stream is resumed from lastSeq.
        return state.gap ? state : { ...state, gap: true };
      }
      const events = [...state.events, event];
      const running =
        event.type === "done" || event.type === "error"
          ? false
          : event.type === "text" && event.data.role === "user"
            ? true
            : state.running;
      return { events, lastSeq: event.seq, gap: false, running };
    }
    case "sent":
      return state.running ? state : { ...state, running: true };
    case "running":
      return state.running === action.running ? state : { ...state, running: action.running };
    case "gap":
      return state.gap === action.gap ? state : { ...state, gap: action.gap };
    default:
      return state;
  }
}

export type Block =
  | { kind: "text"; seq: number; role: "user" | "assistant"; text: string }
  | { kind: "tool"; seq: number; name: string; input?: string; status: string; options?: string[] }
  | { kind: "question"; seq: number; text: string; options?: string[] }
  | { kind: "diff"; seq: number; summary: string; patch?: string }
  | { kind: "done"; seq: number; status: "ok" | "cancelled" }
  | { kind: "error"; seq: number; message: string };

/** Groups raw envelopes into render blocks: adjacent assistant text is one bubble,
 *  and successive updates to the same running tool land on one card. */
export function blocksOf(events: ChatEvent[]): Block[] {
  const blocks: Block[] = [];
  for (const event of events) {
    const previous = blocks[blocks.length - 1];
    switch (event.type) {
      case "text": {
        if (
          previous?.kind === "text" &&
          previous.role === "assistant" &&
          event.data.role === "assistant"
        ) {
          previous.text += event.data.text;
        } else {
          blocks.push({ kind: "text", seq: event.seq, role: event.data.role, text: event.data.text });
        }
        break;
      }
      case "tool": {
        if (
          previous?.kind === "tool" &&
          previous.name === event.data.name &&
          previous.input === event.data.input &&
          OPEN_TOOL[previous.status]
        ) {
          previous.status = event.data.status;
          if (event.data.options) previous.options = event.data.options;
        } else {
          blocks.push({
            kind: "tool",
            seq: event.seq,
            name: event.data.name,
            input: event.data.input,
            status: event.data.status,
            options: event.data.options,
          });
        }
        break;
      }
      case "question":
        blocks.push({ kind: "question", seq: event.seq, text: event.data.text, options: event.data.options });
        break;
      case "diff":
        blocks.push({ kind: "diff", seq: event.seq, summary: event.data.summary, patch: event.data.patch });
        break;
      case "done":
        blocks.push({ kind: "done", seq: event.seq, status: event.data.status });
        break;
      case "error":
        blocks.push({ kind: "error", seq: event.seq, message: event.data.message });
        break;
    }
  }
  return blocks;
}
