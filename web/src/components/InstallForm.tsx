import type { FormEvent } from "react";
import { useState } from "react";
import type { AppEntry } from "../api";
import { api } from "../api";
import { clsx } from "../clsx";
import { formatError, humanizePerm } from "../text";

export function InstallForm({
  app,
  perms,
  onTogglePerm,
  onInstalled,
  onChanged,
  onError,
}: {
  app: AppEntry;
  perms: string[];
  onTogglePerm: (name: string) => void;
  onInstalled: () => void;
  onChanged: () => void;
  onError: (message: string) => void;
}) {
  const [values, setValues] = useState<Record<string, string>>(() => {
    const initial: Record<string, string> = {};
    for (const field of app.fields) initial[field.key] = field.default ?? "";
    return initial;
  });
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const missing: Record<string, string> = {};
    for (const field of app.fields) {
      if (field.required && !values[field.key]?.trim()) missing[field.key] = `${field.label} is required.`;
    }
    setFieldErrors(missing);
    if (Object.keys(missing).length) {
      setError("Fill the required fields below.");
      return;
    }
    setError("");
    setBusy(true);
    try {
      const result = await api.install(app.id, values, perms);
      onChanged();
      if (result.ok) {
        onInstalled();
      } else {
        const detail = result.error ? ` ${result.error}` : "";
        setError(`Installed, but the app failed to start.${detail} Check the container logs, then re-install.`);
        onError("The app was installed but did not start.");
      }
    } catch (err) {
      // Keep every value so a retry costs nothing.
      setError(formatError(err));
      onError(formatError(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="stack" onSubmit={submit} noValidate>
      {app.perms.length > 0 && (
        <fieldset className="perm-group" disabled={busy}>
          <legend className="section-label">Permissions</legend>
          {app.perms.map((perm) => {
            const checked = perms.includes(perm.name);
            return (
              <label key={perm.name} className={clsx("perm", checked && "on")}>
                <input type="checkbox" checked={checked} onChange={() => onTogglePerm(perm.name)} />
                <span className="perm-text">
                  <span className="perm-name" title={perm.name}>{humanizePerm(perm.name)}</span>
                  <span className="perm-why">{perm.why}</span>
                </span>
              </label>
            );
          })}
          {app.perms.some((perm) => perm.name === "docker.socket") && (
            <p className="hint">Docker socket access is optional: it lets this app manage containers directly.</p>
          )}
        </fieldset>
      )}

      {app.fields.length > 0 && (
        <fieldset className="field-group" disabled={busy}>
          <legend className="section-label">Settings</legend>
          {app.fields.map((field) => {
            const id = `field-${field.key}`;
            return (
              <div className="field" key={field.key}>
                <label htmlFor={id}>
                  {field.label}
                  {field.required && <span className="req"> required</span>}
                </label>
                <input
                  id={id}
                  type={field.type ?? (field.secret ? "password" : "text")}
                  value={values[field.key] ?? ""}
                  placeholder={field.placeholder ?? field.default ?? ""}
                  autoComplete={field.secret ? "new-password" : "off"}
                  aria-invalid={!!fieldErrors[field.key]}
                  aria-describedby={fieldErrors[field.key] ? `${id}-error` : undefined}
                  onChange={(event) => setValues((current) => ({ ...current, [field.key]: event.target.value }))}
                />
                {field.help && <p className="hint">{field.help}</p>}
                {fieldErrors[field.key] && (
                  <p className="field-error" id={`${id}-error`}>
                    {fieldErrors[field.key]}
                  </p>
                )}
              </div>
            );
          })}
        </fieldset>
      )}

      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}

      <button className="btn primary block" type="submit" disabled={busy}>
        {busy ? "Installing…" : app.installed ? "Re-install" : "Install app"}
      </button>
      <p className="hint center">
        {app.installed ? "Re-installing keeps the existing data volume." : "The app runs on a private loopback port."}
      </p>
    </form>
  );
}
