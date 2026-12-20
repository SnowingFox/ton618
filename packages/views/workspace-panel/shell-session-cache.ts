import { registerClientStateResetListener } from "@ton618/core";
import type { ShellTabId } from "./shell-tab-ids";

const MAX_REPLAY_BYTES = 64 * 1024;

export interface CachedShellState {
  /** Cloud sandbox id or device node id that this scrollback belongs to. */
  scopeId: string;
  pid: number | null;
  cwd: string;
  oscTitle: string | null;
  chunks: Uint8Array[];
  totalBytes: number;
}

/**
 * In-memory per-tab session cache so collapsing/reopening the right panel or switching between
 * docked and mobile fullscreen layouts preserves terminal scrollback and reattaches to the same
 * remote PTY pid instead of spawning duplicate shells.
 */
export const shellSessionCache = new Map<string, CachedShellState>();

export function clearShellSessionCache(): void {
  shellSessionCache.clear();
}

registerClientStateResetListener(() => {
  clearShellSessionCache();
});

export function shellCacheKey(threadId: string, tabId: ShellTabId): string {
  return `${threadId}:${tabId}`;
}

export function appendCachedShellBytes(
  key: string,
  scopeId: string,
  bytes: Uint8Array,
  defaultCwd: string,
): void {
  let entry = shellSessionCache.get(key);
  if (!entry || entry.scopeId !== scopeId) {
    entry = { scopeId, pid: null, cwd: defaultCwd, oscTitle: null, chunks: [], totalBytes: 0 };
    shellSessionCache.set(key, entry);
  }
  const copy = new Uint8Array(bytes);
  entry.chunks.push(copy);
  entry.totalBytes += copy.byteLength;
  while (entry.totalBytes > MAX_REPLAY_BYTES && entry.chunks.length > 1) {
    const dropped = entry.chunks.shift()!;
    entry.totalBytes -= dropped.byteLength;
  }
}
