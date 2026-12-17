import type { StateStorage } from "zustand/middleware";
import type { StorageAdapter } from "./types";

export function createMemoryStorage(): StorageAdapter {
  const store = new Map<string, string>();
  return {
    getItem(key: string): string | null {
      return store.get(key) ?? null;
    },
    setItem(key: string, value: string): void {
      store.set(key, value);
    },
    removeItem(key: string): void {
      store.delete(key);
    },
  };
}

/** TON-187: browser storage keys were renamed from `ton618.*` to `galaxia.*`. */
export const LEGACY_STORAGE_KEY_PREFIX = "ton618.";
export const STORAGE_KEY_PREFIX = "galaxia.";

/** The pre-rename (`ton618.*`) twin of a `galaxia.*` key; null for any other key. */
export const legacyStorageKey = (key: string): string | null =>
  key.startsWith(STORAGE_KEY_PREFIX)
    ? LEGACY_STORAGE_KEY_PREFIX + key.slice(STORAGE_KEY_PREFIX.length)
    : null;

export type KeyValueStorage = Pick<Storage, "length" | "key" | "getItem" | "setItem">;

/** localStorage in a browser, null elsewhere (never touches the global outside a browser). */
const browserLocalStorage = (): Storage | null => {
  try {
    if (typeof window === "undefined" || !("localStorage" in globalThis)) {
      return null;
    }
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
};

/**
 * TON-187: copy every `ton618.*` localStorage key to its `galaxia.*` name when the new key is
 * unset. The old key is left in place so a tab still running the previous build keeps its
 * state. Returns the number of keys copied. Call once at app start (web and desktop renderer).
 */
export function migrateLegacyLocalStorage(
  ls: KeyValueStorage | null | undefined = browserLocalStorage()
): number {
  if (!ls) {
    return 0;
  }
  const legacyKeys: string[] = [];
  try {
    for (let i = 0; i < ls.length; i += 1) {
      const key = ls.key(i);
      if (key && key.startsWith(LEGACY_STORAGE_KEY_PREFIX)) {
        legacyKeys.push(key);
      }
    }
  } catch {
    return 0;
  }
  let copied = 0;
  for (const oldKey of legacyKeys) {
    const newKey = STORAGE_KEY_PREFIX + oldKey.slice(LEGACY_STORAGE_KEY_PREFIX.length);
    try {
      if (ls.getItem(newKey) !== null) continue;
      const value = ls.getItem(oldKey);
      if (value === null) continue;
      ls.setItem(newKey, value);
      copied += 1;
    } catch {
      // Ignore quota/security errors: the next key may still migrate.
    }
  }
  return copied;
}

export function createBrowserStorage(prefix = ""): StorageAdapter {
  const fallback = new Map<string, string>();

  const prefixed = (key: string): string => (prefix ? `${prefix}${key}` : key);

  const getLocalStorage = (): Storage | null => {
    try {
      // Outside a browser (the galaxia CLI on Node 25+), merely reading
      // globalThis.localStorage prints an ExperimentalWarning, so don't touch it.
      if (typeof window === "undefined" || !("localStorage" in globalThis)) {
        return null;
      }
      const ls = globalThis.localStorage;
      if (!ls || typeof ls.getItem !== "function") {
        return null;
      }
      return ls;
    } catch {
      return null;
    }
  };

  return {
    getItem(key: string): string | null {
      const k = prefixed(key);
      const ls = getLocalStorage();
      if (ls) {
        try {
          const value = ls.getItem(k);
          if (value !== null) {
            return value;
          }
          // TON-187: migrate on read — a pre-rename `ton618.*` value answers for `galaxia.*`
          // and is copied under the new key.
          const legacy = legacyStorageKey(k);
          if (legacy) {
            const old = ls.getItem(legacy);
            if (old !== null) {
              try {
                ls.setItem(k, old);
              } catch {
                // Quota/security errors: still return the migrated value.
              }
              return old;
            }
          }
        } catch {
          // Fall through to in-memory fallback.
        }
      }
      return fallback.get(k) ?? null;
    },

    setItem(key: string, value: string): void {
      const k = prefixed(key);
      fallback.set(k, value);
      const ls = getLocalStorage();
      if (ls) {
        try {
          ls.setItem(k, value);
        } catch {
          // Ignore quota/security errors; in-memory fallback already updated.
        }
      }
    },

    removeItem(key: string): void {
      const k = prefixed(key);
      fallback.delete(k);
      const ls = getLocalStorage();
      if (ls) {
        try {
          ls.removeItem(k);
        } catch {
          // Ignore security errors; in-memory fallback already updated.
        }
      }
    },
  };
}

let activeCoreStorage: StorageAdapter = createBrowserStorage();

export function setCoreStorageAdapter(adapter: StorageAdapter): void {
  activeCoreStorage = adapter;
}

export function getCoreStorageAdapter(): StorageAdapter {
  return activeCoreStorage;
}

export function toZustandStorage(adapter: StorageAdapter): StateStorage {
  return {
    getItem: (name: string) => adapter.getItem(name),
    setItem: (name: string, value: string) => adapter.setItem(name, value),
    removeItem: (name: string) => adapter.removeItem(name),
  };
}

export function createCoreZustandStorage(): StateStorage {
  return {
    getItem: (name: string) => activeCoreStorage.getItem(name),
    setItem: (name: string, value: string) =>
      activeCoreStorage.setItem(name, value),
    removeItem: (name: string) => activeCoreStorage.removeItem(name),
  };
}
