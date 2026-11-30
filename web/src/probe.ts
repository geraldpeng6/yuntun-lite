// Probing a ticket URL before framing it: the ticket becomes a cookie and the
// redirect lands on the clean URL, so only a 2xx means the app really answered.

export type ProbeResult = { ok: true; url: string } | { ok: false; detail: string };

export async function probeTicket(url: string, timeout = 8000): Promise<ProbeResult> {
  const control = new AbortController();
  const timer = window.setTimeout(() => control.abort(), timeout);
  try {
    const res = await fetch(url, {credentials: "include", signal: control.signal, cache: "no-store" });
    if (!res.ok) return { ok: false, detail: `The app answered ${res.status}.` };
    // res.url is the address after the ticket redirect; frame that one.
    return { ok: true, url: res.url || url };
  } catch {
    const detail = control.signal.aborted
      ? "The app didn't answer within 8 seconds."
      : "The app's port refused the connection.";
    return { ok: false, detail };
  } finally {
    window.clearTimeout(timer);
  }
}
