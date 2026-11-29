import { memo } from "react";
import { clsx } from "../clsx";
import { CheckIcon, ChevronIcon, WrenchIcon } from "../icons";
import { humanizeStatus } from "../text";

type Props = {
  name: string;
  input?: string;
  status: string;
  options?: string[];
  answered?: boolean;
  onReply?: (text: string) => void;
};

export const ToolCard = memo(function ToolCard({ name, input, status, options, answered, onReply }: Props) {
  const active = status === "in_progress" || status === "pending";
  const lead = input?.split("\n")[0]?.slice(0, 80) ?? "";
  return (
    <>
      <details className={clsx("tool-card", active && "active", status === "error" && "failed")}>
        <summary>
          <span className="tool-icon">
            {status === "ok" ? <CheckIcon size={15} /> : <WrenchIcon size={15} />}
          </span>
          <span className="tool-summary">
            <span className="tool-title">
              Ran <strong>{name}</strong>
            </span>
            {lead && <span className="tool-lead">{lead}</span>}
          </span>
          {active ? (
            <span className="spinner" aria-label={humanizeStatus(status)} />
          ) : (
            <span className="tool-status">{humanizeStatus(status)}</span>
          )}
          <ChevronIcon size={16} className="tool-chevron" />
        </summary>
        <div className="tool-detail">
          {input ? <pre>{input}</pre> : <p className="hint">No input recorded.</p>}
        </div>
      </details>
      {active && !!options?.length && onReply && (
        <div className="tool-approvals">
          {options.map((option) => (
            <button key={option} className="btn small" disabled={answered} onClick={() => onReply(option)}>
              {option}
            </button>
          ))}
        </div>
      )}
    </>
  );
});
