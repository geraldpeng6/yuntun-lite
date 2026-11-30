import { afterEach, describe, expect, it, vi } from "vitest";
import { probeTicket } from "./probe";

function respond(init: { ok: boolean; status: number; url: string }) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({ ok: init.ok, status: init.status, url: init.url }) as unknown as Response),
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("probeTicket", () => {
  it("passes the redirect target on a 2xx", async () => {
    respond({ ok: true, status: 200, url: "http://127.0.0.1:9501/clean" });
    const probe = await probeTicket("http://127.0.0.1:9501/?ticket=abc");
    expect(probe).toEqual({ ok: true, url: "http://127.0.0.1:9501/clean" });
  });

  it("asks for the ticket cookie to be sent", async () => {
    const fetchMock = vi.fn(async () => ({ ok: true, status: 200, url: "" }) as unknown as Response);
    vi.stubGlobal("fetch", fetchMock);
    await probeTicket("http://127.0.0.1:9501/?ticket=abc");
    expect(fetchMock).toHaveBeenCalledWith(
      "http://127.0.0.1:9501/?ticket=abc",
      expect.objectContaining({ credentials: "include" }),
    );
  });

  it("reports a non-2xx answer as down", async () => {
    respond({ ok: false, status: 502, url: "http://127.0.0.1:9501/" });
    const probe = await probeTicket("http://127.0.0.1:9501/?ticket=abc");
    expect(probe.ok).toBe(false);
  });

  it("reports a refused connection as down", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => {
        throw new TypeError("Failed to fetch");
      }),
    );
    const probe = await probeTicket("http://127.0.0.1:9501/?ticket=abc");
    expect(probe.ok).toBe(false);
  });

  it("gives up after the timeout", async () => {
    vi.useFakeTimers();
    try {
      vi.stubGlobal(
        "fetch",
        vi.fn(
          (_url: string, init: { signal: AbortSignal }) =>
            new Promise((_resolve, reject) => {
              init.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
            }),
        ),
      );
      const pending = probeTicket("http://127.0.0.1:9501/?ticket=abc", 50);
      await vi.advanceTimersByTimeAsync(60);
      expect((await pending).ok).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });
});
