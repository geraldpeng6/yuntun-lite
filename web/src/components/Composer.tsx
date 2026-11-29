import { useEffect, useRef, useState } from "react";
import { AttachIcon, CloseIcon, SendIcon, StopIcon } from "../icons";

export type Attachment = { name: string; size: number };

type Props = {
  value: string;
  onChange: (value: string) => void;
  onSend: (text: string, attachments: Attachment[]) => Promise<boolean>;
  onStop: () => void;
  running: boolean;
  disabled?: boolean;
};

export function Composer({ value, onChange, onSend, onStop, running, disabled }: Props) {
  const area = useRef<HTMLTextAreaElement | null>(null);
  const files = useRef<HTMLInputElement | null>(null);
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [sending, setSending] = useState(false);

  useEffect(() => {
    const el = area.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 132)}px`;
  }, [value]);

  const submit = async () => {
    if (disabled || sending) return;
    const trimmed = value.trim();
    if (!trimmed && !attachments.length) return;
    setSending(true);
    const ok = await onSend(trimmed, attachments);
    if (ok) {
      onChange("");
      setAttachments([]);
    }
    setSending(false);
    area.current?.focus();
  };

  return (
    <div className="composer">
      {attachments.length > 0 && (
        <div className="attach-list">
          {attachments.map((file) => (
            <span className="attach" key={file.name}>
              {file.name}
              <button
                aria-label={`Remove ${file.name}`}
                onClick={() => setAttachments((current) => current.filter((item) => item.name !== file.name))}
              >
                <CloseIcon size={12} />
              </button>
            </span>
          ))}
        </div>
      )}
      <div className="composer-row">
        <button
          type="button"
          className="icon-btn"
          aria-label="Attach files"
          onClick={() => files.current?.click()}
          disabled={disabled}
        >
          <AttachIcon />
        </button>
        <input
          ref={files}
          type="file"
          hidden
          multiple
          onChange={(event) => {
            const picked = Array.from(event.target.files ?? []).map((file) => ({ name: file.name, size: file.size }));
            setAttachments((current) => [...current, ...picked.filter((file) => !current.some((item) => item.name === file.name))]);
            event.target.value = "";
          }}
        />
        <textarea
          ref={area}
          rows={1}
          value={value}
          placeholder={disabled ? "Pick a chat to start…" : "Message the agent…"}
          aria-label="Message"
          disabled={disabled}
          enterKeyHint="send"
          onChange={(event) => onChange(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
              event.preventDefault();
              void submit();
            }
          }}
        />
        {running ? (
          <button type="button" className="send-btn stop" aria-label="Stop run" onClick={onStop}>
            <StopIcon />
          </button>
        ) : (
          <button
            type="button"
            className="send-btn"
            aria-label="Send message"
            disabled={disabled || sending || (!value.trim() && !attachments.length)}
            onClick={() => void submit()}
          >
            <SendIcon />
          </button>
        )}
      </div>
      <p className="composer-hint">
        {running ? "Working… press stop to cancel." : "Enter sends · Shift+Enter adds a line"}
      </p>
    </div>
  );
}
