import type { QueryClient } from "@tanstack/react-query";
import type { CloudSandbox, CloudSandboxDetail, CloudSandboxPage } from "../protocol/cloud";
import { queryKeys } from "./keys";

const STORAGE_KEY = "ton618:cloud:manually-slept";

/**
 * How long an explicit user Pause/Kill suppresses automatic Cloud wake on thread open.
 * Short enough that returning later in a long-lived desktop window resumes auto-wake, while
 * keeping same-session switches and reloads from immediately undoing an explicit Pause/Kill.
 */
export const CLOUD_MANUAL_SLEEP_TTL_MS = 30 * 60_000;

const sleptAtByThread = new Map<string, number>();
let hydrated = false;

function readStorage(): Storage | null {
  try {
    return typeof sessionStorage !== "undefined" ? sessionStorage : null;
  } catch {
    return null;
  }
}

function hydrateFromStorage(now: number): void {
  if (hydrated) return;
  hydrated = true;
  const storage = readStorage();
  if (!storage) return;
  try {
    const raw = storage.getItem(STORAGE_KEY);
    if (!raw) return;
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== "object") return;
    for (const [threadId, value] of Object.entries(parsed)) {
      if (typeof value === "number" && Number.isFinite(value) && now - value < CLOUD_MANUAL_SLEEP_TTL_MS) {
        sleptAtByThread.set(threadId, value);
      }
    }
  } catch {
    // Ignore corrupted or inaccessible sessionStorage.
  }
}

function persistToStorage(now: number): void {
  const storage = readStorage();
  if (!storage) return;
  try {
    const payload: Record<string, number> = {};
    for (const [threadId, ts] of sleptAtByThread.entries()) {
      if (now - ts < CLOUD_MANUAL_SLEEP_TTL_MS) {
        payload[threadId] = ts;
      } else {
        sleptAtByThread.delete(threadId);
      }
    }
    if (Object.keys(payload).length === 0) {
      storage.removeItem(STORAGE_KEY);
    } else {
      storage.setItem(STORAGE_KEY, JSON.stringify(payload));
    }
  } catch {
    // Ignore storage quota or privacy-mode errors.
  }
}

/** Remember that the user explicitly paused or ended this Cloud thread's sandbox. */
export function markCloudThreadManuallySlept(threadId: string | null | undefined, now = Date.now()): void {
  const key = threadId?.trim();
  if (!key) return;
  hydrateFromStorage(now);
  sleptAtByThread.set(key, now);
  persistToStorage(now);
}

/** Clear manual-sleep suppression when the user explicitly wakes, chats, or opens Shell/Desktop. */
export function clearCloudThreadManuallySlept(threadId: string | null | undefined, now = Date.now()): void {
  const key = threadId?.trim();
  if (!key) return;
  hydrateFromStorage(now);
  if (!sleptAtByThread.delete(key)) return;
  persistToStorage(now);
}

/** True when the user recently paused or killed this Cloud thread's sandbox in this session. */
export function isCloudThreadManuallySlept(
  threadId: string | null | undefined,
  now = Date.now(),
  ttlMs = CLOUD_MANUAL_SLEEP_TTL_MS,
): boolean {
  const key = threadId?.trim();
  if (!key) return false;
  hydrateFromStorage(now);
  const ts = sleptAtByThread.get(key);
  if (ts === undefined) return false;
  if (now - ts >= ttlMs) {
    sleptAtByThread.delete(key);
    persistToStorage(now);
    return false;
  }
  return true;
}

/** Reset manual-sleep state (used in unit tests). */
export function resetCloudManualSleepState(): void {
  sleptAtByThread.clear();
  hydrated = true;
  const storage = readStorage();
  if (storage) {
    try {
      storage.removeItem(STORAGE_KEY);
    } catch {
      // Ignore storage errors.
    }
  }
}

/** Resolve the owning threadId for a sandboxId from any populated React Query Cloud cache entry. */
export function findCachedSandboxThreadId(queryClient: QueryClient, sandboxId: string): string | undefined {
  const id = sandboxId.trim();
  if (!id) return undefined;
  const detail = queryClient.getQueryData<CloudSandboxDetail>(queryKeys.cloud.detail(id));
  if (detail?.sandbox?.threadId) return detail.sandbox.threadId;

  for (const [, sb] of queryClient.getQueriesData<CloudSandbox | null>({ queryKey: ["cloud", "thread"] })) {
    if (sb && sb.id === id && sb.threadId) return sb.threadId;
  }
  for (const [, page] of queryClient.getQueriesData<CloudSandboxPage>({ queryKey: ["cloud", "sandboxes"] })) {
    const match = page?.sandboxes?.find((item) => item.id === id);
    if (match?.threadId) return match.threadId;
  }
  return undefined;
}
