import type { Toast } from "../toast";
import { clsx } from "../clsx";

export function ToastHost({ toasts, onDismiss }: { toasts: Toast[]; onDismiss: (id: number) => void }) {
  return (
    <div className="toast-host" aria-live="polite" aria-atomic="false">
      {toasts.map((toast) => (
        <div key={toast.id} className={clsx("toast", toast.tone)} role={toast.tone === "error" ? "alert" : "status"}>
          <span>{toast.message}</span>
          <button className="toast-close" aria-label="Dismiss" onClick={() => onDismiss(toast.id)}>
            ×
          </button>
        </div>
      ))}
    </div>
  );
}
