import { afterEach, describe, expect, test } from "bun:test";
import {
  createDefaultQueryClient,
  resetClientStateForAuthChange,
  resetClientStateForWorkspaceSwitch,
} from "@ton618/core";
import {
  MAX_SHELL_SESSION_CACHE_ENTRIES,
  appendCachedShellBytes,
  clearShellSessionCache,
  shellCacheKey,
  shellSessionCache,
} from "./shell-session-cache";

describe("shellSessionCache LRU & reset hygiene", () => {
  afterEach(() => {
    clearShellSessionCache();
  });

  test("caps cached sessions at MAX_SHELL_SESSION_CACHE_ENTRIES and evicts least recently used", () => {
    expect(MAX_SHELL_SESSION_CACHE_ENTRIES).toBe(20);
    for (let i = 0; i < MAX_SHELL_SESSION_CACHE_ENTRIES + 5; i += 1) {
      const key = shellCacheKey(`thr-${i}`, "shell:1");
      appendCachedShellBytes(key, `scope-${i}`, new Uint8Array([i]), "/workspace");
    }

    expect(shellSessionCache.size).toBe(MAX_SHELL_SESSION_CACHE_ENTRIES);
    for (let i = 0; i < 5; i += 1) {
      expect(shellSessionCache.has(shellCacheKey(`thr-${i}`, "shell:1"))).toBe(false);
    }
    for (let i = 5; i < MAX_SHELL_SESSION_CACHE_ENTRIES + 5; i += 1) {
      expect(shellSessionCache.has(shellCacheKey(`thr-${i}`, "shell:1"))).toBe(true);
    }
  });

  test("get() and set() refresh LRU recency so hot entries are preserved", () => {
    for (let i = 0; i < MAX_SHELL_SESSION_CACHE_ENTRIES; i += 1) {
      const key = shellCacheKey(`thr-${i}`, "shell:1");
      appendCachedShellBytes(key, `scope-${i}`, new Uint8Array([i]), "/workspace");
    }

    const touchedKey = shellCacheKey("thr-0", "shell:1");
    expect(shellSessionCache.get(touchedKey)?.scopeId).toBe("scope-0");

    const updatedKey = shellCacheKey("thr-1", "shell:1");
    shellSessionCache.set(updatedKey, {
      scopeId: "scope-1",
      pid: 42,
      cwd: "/workspace/updated",
      oscTitle: null,
      chunks: [],
      totalBytes: 0,
    });

    appendCachedShellBytes(shellCacheKey("thr-new-1", "shell:1"), "s-new-1", new Uint8Array([1]), "/w");
    appendCachedShellBytes(shellCacheKey("thr-new-2", "shell:1"), "s-new-2", new Uint8Array([2]), "/w");

    expect(shellSessionCache.size).toBe(MAX_SHELL_SESSION_CACHE_ENTRIES);
    expect(shellSessionCache.has(touchedKey)).toBe(true);
    expect(shellSessionCache.has(updatedKey)).toBe(true);
    // thr-2 and thr-3 became the oldest untouched entries and were evicted.
    expect(shellSessionCache.has(shellCacheKey("thr-2", "shell:1"))).toBe(false);
    expect(shellSessionCache.has(shellCacheKey("thr-3", "shell:1"))).toBe(false);
  });

  test("bounds replay bytes to 64 KiB even on a single oversized binary chunk", () => {
    const key = shellCacheKey("thr-big", "shell:1");
    const huge = new Uint8Array(80 * 1024);
    huge.fill(65);
    huge[huge.length - 1] = 90;

    appendCachedShellBytes(key, "scope-big", huge, "/workspace");
    const entry = shellSessionCache.get(key);
    expect(entry).toBeDefined();
    expect(entry!.totalBytes).toBe(64 * 1024);
    expect(entry!.chunks[0]![entry!.chunks[0]!.length - 1]).toBe(90);
  });

  test("clears cache on auth reset and workspace switch", () => {
    const qc = createDefaultQueryClient();
    appendCachedShellBytes(shellCacheKey("thr-a", "shell:1"), "sbx-1", new Uint8Array([1, 2]), "/w");
    expect(shellSessionCache.size).toBe(1);
    resetClientStateForAuthChange({ queryClient: qc });
    expect(shellSessionCache.size).toBe(0);

    appendCachedShellBytes(shellCacheKey("thr-b", "shell:1"), "sbx-2", new Uint8Array([3, 4]), "/w");
    expect(shellSessionCache.size).toBe(1);
    resetClientStateForWorkspaceSwitch({ queryClient: qc, nextWorkspaceId: "ws-next" });
    expect(shellSessionCache.size).toBe(0);
  });
});
