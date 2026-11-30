export function humanizePerm(name: string): string {
  const words = name.replace(/[._-]+/g, " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// The hub stores seconds; values in milliseconds go through unchanged.
// Anything below 1e12 is a seconds stamp (~2001 onward).
const MS_THRESHOLD = 1e12;

export function toMillis(value: number): number {
  return value < MS_THRESHOLD ? value * 1000 : value;
}

export function relativeTime(value: number): string {
  const ms = toMillis(value);
  const delta = Date.now() - ms;
  if (delta < 60_000) return "just now";
  if (delta < 3_600_000) return `${Math.floor(delta / 60_000)}m ago`;
  if (delta < 86_400_000) return `${Math.floor(delta / 3_600_000)}h ago`;
  if (delta < 7 * 86_400_000) return `${Math.floor(delta / 86_400_000)}d ago`;
  return new Date(ms).toLocaleDateString();
}

export function humanizeStatus(status: string): string {
  switch (status) {
    case "running":
      return "Running";
    case "in_progress":
      return "Running";
    case "pending":
      return "Waiting";
    case "ok":
      return "Done";
    case "error":
      return "Failed";
    case "cancelled":
      return "Stopped";
    case "done":
      return "Finished";
    default:
      return status.replace(/_/g, " ");
  }
}

export function initials(name: string): string {
  const parts = name.trim().split(/\s+/).slice(0, 2);
  return parts.map((part) => part.charAt(0).toUpperCase()).join("") || "?";
}

export function formatError(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
