import type { FormEvent } from "react";
import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { copyText } from "../copy";
import { LockIcon } from "../icons";
import { navigate } from "../router";
import { formatError } from "../text";
import { toast } from "../toast";

export function Pairing({ onPaired }: { onPaired: () => void }) {
  const [code, setCode] = useState("");
  const [input, setInput] = useState("");
  const [name, setName] = useState(() => localStorage.getItem("yuntun:name") ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const loadCode = useCallback(async () => {
    try {
      setCode((await api.pairing()).code);
    } catch (err) {
      setError(formatError(err));
    }
  }, []);

  useEffect(() => {
    void loadCode();
  }, [loadCode]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const clean = input.toUpperCase().replace(/[^A-Z0-9]/g, "");
    if (clean.length !== 8) {
      setError("Enter the full 8-character code, like K7QM-3ZPA.");
      return;
    }
    setError("");
    setBusy(true);
    try {
      await api.pair(`${clean.slice(0, 4)}-${clean.slice(4)}`, name.trim() || "admin");
      localStorage.setItem("yuntun:name", name.trim());
      toast("This device is paired.", "success");
      onPaired();
    } catch (err) {
      setError(formatError(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="pair screen">
      <div className="pair-inner">
        <div className="brand-mark" aria-hidden>
          <LockIcon size={26} />
        </div>
        <p className="eyebrow">Yuntun</p>
        <h1>Pair this device</h1>
        <p className="muted pair-lead">
          Your hub prints an 8-character pairing code in its log. Enter it once; this device stays signed in for 30
          days.
        </p>

        <div className="code-card">
          <span className="code-label">Code from the hub log</span>
          <div className="code-line">
            <code className={code ? "pair-code" : "pair-code waiting"}>{code || "— — — —"}</code>
            {code && (
              <button
                type="button"
                className="icon-btn"
                aria-label="Copy pairing code"
                onClick={() => {
                  void copyText(code);
                  toast("Code copied", "success");
                }}
              >
                <span className="copy-glyph">⧉</span>
              </button>
            )}
          </div>
          <span className="hint">The code rotates when the hub restarts while unpaired.</span>
        </div>

        <form className="stack pair-form" onSubmit={submit} noValidate>
          <div className="field">
            <label htmlFor="pair-code">Pairing code</label>
            <input
              id="pair-code"
              value={input}
              onChange={(event) => {
                const clean = event.target.value.toUpperCase().replace(/[^A-Z0-9]/g, "").slice(0, 8);
                setInput(clean.length > 4 ? `${clean.slice(0, 4)}-${clean.slice(4)}` : clean);
              }}
              placeholder="XXXX-XXXX"
              autoComplete="one-time-code"
              autoCapitalize="characters"
              spellCheck={false}
              inputMode="text"
              aria-invalid={!!error}
              aria-describedby="pair-error"
              aria-label="Pairing code"
              autoFocus
            />
          </div>
          <div className="field">
            <label htmlFor="pair-name">Your name</label>
            <input
              id="pair-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="admin"
              autoComplete="nickname"
              maxLength={40}
            />
          </div>
          {error && (
            <p className="form-error" id="pair-error" role="alert">
              {error}
            </p>
          )}
          <button className="btn primary block" type="submit" disabled={busy}>
            {busy ? "Pairing…" : "Pair this device"}
          </button>
        </form>

        <button className="link-btn" onClick={() => navigate("/settings")}>
          Hub settings
        </button>
      </div>
    </main>
  );
}
