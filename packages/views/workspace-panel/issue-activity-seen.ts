import { registerClientStateResetListener } from "@ton618/core";

export const ISSUE_ACTIVITY_SEEN_KEY = "ton618.issue-activity-seen";
const ISSUE_ACTIVITY_SEEN_MAX = 500;

function timeMs(iso: string | undefined): number {
  if (!iso) return 0;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? 0 : ms;
}

function getActivitySeenStorage(): Storage | null {
  try {
    if (typeof window === "undefined" || !window.localStorage) return null;
    return window.localStorage;
  } catch {
    return null;
  }
}

function readSeenMap(storage: Storage): Record<string, string> {
  try {
    const raw = storage.getItem(ISSUE_ACTIVITY_SEEN_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === "string") out[k] = v;
    }
    return out;
  } catch {
    return {};
  }
}

/** Last ISO timestamp the owner saw activity for `issueId` in this browser, or null. */
export function readIssueActivitySeen(issueId: string): string | null {
  if (!issueId) return null;
  const storage = getActivitySeenStorage();
  if (!storage) return null;
  return readSeenMap(storage)[issueId] ?? null;
}

/** Persist the latest seen activity timestamp for `issueId` (monotonic, LRU-capped). */
export function writeIssueActivitySeen(issueId: string, iso: string): void {
  if (!issueId || !iso) return;
  const nextMs = timeMs(iso);
  if (nextMs <= 0) return;
  const storage = getActivitySeenStorage();
  if (!storage) return;
  try {
    const map = readSeenMap(storage);
    const prevMs = timeMs(map[issueId]);
    if (prevMs >= nextMs) return;
    map[issueId] = iso;
    const keys = Object.keys(map);
    if (keys.length > ISSUE_ACTIVITY_SEEN_MAX) {
      keys.sort((a, b) => timeMs(map[b]) - timeMs(map[a]));
      const trimmed: Record<string, string> = {};
      for (const k of keys.slice(0, ISSUE_ACTIVITY_SEEN_MAX)) {
        trimmed[k] = map[k]!;
      }
      storage.setItem(ISSUE_ACTIVITY_SEEN_KEY, JSON.stringify(trimmed));
    } else {
      storage.setItem(ISSUE_ACTIVITY_SEEN_KEY, JSON.stringify(map));
    }
  } catch {
    // Storage quota or private mode; ignore silently.
  }
}

export function clearIssueActivitySeen(): void {
  const storage = getActivitySeenStorage();
  if (!storage) return;
  try {
    storage.removeItem(ISSUE_ACTIVITY_SEEN_KEY);
  } catch {
    // Storage quota or private mode; ignore silently.
  }
}

registerClientStateResetListener((scope) => {
  if (scope === "auth") clearIssueActivitySeen();
});
