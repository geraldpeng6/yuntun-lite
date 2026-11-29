import { memo, useRef, useState } from "react";
import { clsx } from "../clsx";
import { CopyIcon } from "../icons";
import { toast } from "../toast";
import { Markdown } from "./Markdown";

type Props = { role: "user" | "assistant"; text: string; streaming?: boolean };

export const MessageBubble = memo(function MessageBubble({ role, text, streaming }: Props) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<number>(0);
  const longPressed = useRef(false);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      const area = document.createElement("textarea");
      area.value = text;
      area.style.position = "fixed";
      area.style.opacity = "0";
      document.body.appendChild(area);
      area.select();
      document.execCommand("copy");
      area.remove();
    }
    setCopied(true);
    toast("Copied to clipboard", "success");
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setCopied(false), 1600);
  };

  const startPress = () => {
    longPressed.current = false;
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      longPressed.current = true;
      void copy();
    }, 520);
  };

  const endPress = () => window.clearTimeout(timer.current);

  const mine = role === "user";
  return (
    <div className={clsx("msg", mine ? "mine" : "theirs")}>
      <div
        className={clsx("bubble", mine ? "me" : "bot")}
        onPointerDown={startPress}
        onPointerUp={endPress}
        onPointerCancel={endPress}
        onPointerLeave={endPress}
        onContextMenu={(event) => {
          event.preventDefault();
          if (!longPressed.current) void copy();
        }}
      >
        {mine ? <p className="plain">{text}</p> : <Markdown text={text} />}
        {streaming && <span className="cursor" aria-hidden />}
      </div>
      <button className="bubble-copy" onClick={copy} aria-label={copied ? "Copied" : "Copy message"}>
        {copied ? <span className="copied">Copied</span> : <CopyIcon size={15} />}
      </button>
    </div>
  );
});
