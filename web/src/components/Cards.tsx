import { memo } from "react";
import { SparkIcon } from "../icons";

type Props = { text: string; options?: string[]; answered?: boolean; onReply?: (text: string) => void };

export const QuestionCard = memo(function QuestionCard({ text, options, answered, onReply }: Props) {
  return (
    <div className="question-card">
      <div className="question-head">
        <SparkIcon size={16} />
        <span>Agent asks</span>
      </div>
      <p className="question-text">{text}</p>
      {options?.length ? (
        <div className="question-options">
          {options.map((option) => (
            <button key={option} className="btn" disabled={answered} onClick={() => onReply?.(option)}>
              {option}
            </button>
          ))}
        </div>
      ) : (
        !answered && <p className="hint">Reply from the composer below.</p>
      )}
      {answered && <p className="hint">Answered</p>}
    </div>
  );
});

export const DiffCard = memo(function DiffCard({ summary, patch }: { summary: string; patch?: string }) {
  return (
    <details className="tool-card diff-card">
      <summary>
        <span className="tool-icon">±</span>
        <span className="tool-summary">
          <span className="tool-title">{summary}</span>
        </span>
        <span className="tool-status">diff</span>
      </summary>
      {patch && (
        <div className="tool-detail">
          <pre className="patch">{patch}</pre>
        </div>
      )}
    </details>
  );
});
