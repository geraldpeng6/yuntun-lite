// A 401 during boot is expected noise: the first data calls race the status
// probe and the pair redirect. Only a 401 deeper into a paired session is news.
export const BOOT_QUIET_MS = 5_000;

export type UnauthorizedGate = {
  paired: boolean;
  routeName: string;
  bootedAt: number;
  now?: number;
};

export function shouldAnnounceUnauthorized({
  paired,
  routeName,
  bootedAt,
  now = Date.now(),
}: UnauthorizedGate): boolean {
  if (!paired) return false;
  if (routeName === "pair") return false;
  return now - bootedAt >= BOOT_QUIET_MS;
}
