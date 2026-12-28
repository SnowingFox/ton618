/**
 * Who opened a terminal or desktop (TON-583): only a click wakes a sleeping sandbox and counts as input. A page that is
 * loaded again opens its saved tabs by itself, and that is neither.
 */
type Screen = "shell" | "desktop";

/** A click opens its tab at once. */
const ASK_COUNTS_MS = 3_000;
const asks = new Map<string, number>();
const keyOf = (threadId: string, screen: Screen, sandboxId: string) => `${threadId}:${screen}:${sandboxId}`;

export function askForScreen(threadId: string, screen: Screen, sandboxId: string | null | undefined, now = Date.now()): void {
  for (const [key, at] of asks) if (now - at >= ASK_COUNTS_MS) asks.delete(key);
  if (sandboxId) asks.set(keyOf(threadId, screen, sandboxId), now);
}

/** Can be asked twice, as React does in development. */
export function wasScreenAskedFor(threadId: string, screen: Screen, sandboxId: string | null | undefined, now = Date.now()): boolean {
  if (!sandboxId) return false;
  const at = asks.get(keyOf(threadId, screen, sandboxId));
  return at !== undefined && now - at < ASK_COUNTS_MS;
}
