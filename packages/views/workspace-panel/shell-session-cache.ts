import { registerClientStateResetListener } from "@ton618/core";
import type { ShellTabId } from "./shell-tab-ids";

export const MAX_SHELL_SESSION_CACHE_ENTRIES = 20;
const MAX_REPLAY_BYTES = 64 * 1024;

export interface CachedShellState {
  /** Cloud sandbox id or device node id that this scrollback belongs to. */
  scopeId: string;
  pid: number | null;
  cwd: string;
  oscTitle: string | null;
  /** The shell goes on after its sandbox slept. */
  keepsShell?: boolean;
  chunks: Uint8Array[];
  totalBytes: number;
}

class BoundedLruMap<K, V> extends Map<K, V> {
  private readonly maxEntries: number;

  constructor(maxEntries: number) {
    super();
    this.maxEntries = maxEntries;
  }

  override get(key: K): V | undefined {
    const value = super.get(key);
    if (value === undefined) return undefined;
    super.delete(key);
    super.set(key, value);
    return value;
  }

  override set(key: K, value: V): this {
    if (super.has(key)) {
      super.delete(key);
    }
    super.set(key, value);
    while (this.size > this.maxEntries) {
      const oldest = this.keys().next().value;
      if (oldest === undefined) break;
      super.delete(oldest);
    }
    return this;
  }
}

/**
 * Bounded LRU in-memory per-tab session cache so collapsing/reopening the right panel or
 * switching between docked and mobile fullscreen layouts preserves terminal scrollback and
 * reattaches to the same remote PTY pid instead of spawning duplicate shells, without retaining
 * scrollback buffers unboundedly across many threads.
 */
export const shellSessionCache: Map<string, CachedShellState> = new BoundedLruMap<
  string,
  CachedShellState
>(MAX_SHELL_SESSION_CACHE_ENTRIES);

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
  const sliced =
    bytes.byteLength > MAX_REPLAY_BYTES
      ? bytes.subarray(bytes.byteLength - MAX_REPLAY_BYTES)
      : bytes;
  const copy = new Uint8Array(sliced);
  entry.chunks.push(copy);
  entry.totalBytes += copy.byteLength;
  while (entry.totalBytes > MAX_REPLAY_BYTES && entry.chunks.length > 1) {
    const dropped = entry.chunks.shift()!;
    entry.totalBytes -= dropped.byteLength;
  }
}
