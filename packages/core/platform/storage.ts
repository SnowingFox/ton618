import type { StateStorage } from "zustand/middleware";
import type { StorageAdapter } from "./types";

export function createMemoryStorage(): StorageAdapter {
  const store = new Map<string, string>();
  return {
    getItem(key: string): string | null {
      return store.get(key) ?? null;
    },
    setItem(key: string, value: string): boolean {
      store.set(key, value);
      return true;
    },
    removeItem(key: string): void {
      store.delete(key);
    },
    keys(): string[] {
      return [...store.keys()];
    },
  };
}

export function createBrowserStorage(prefix = ""): StorageAdapter {
  const fallback = new Map<string, string>();

  const prefixed = (key: string): string => (prefix ? `${prefix}${key}` : key);

  const getLocalStorage = (): Storage | null => {
    try {
      if (typeof globalThis === "undefined" || !("localStorage" in globalThis)) {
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
        } catch {
          // Fall through to in-memory fallback.
        }
      }
      return fallback.get(k) ?? null;
    },

    setItem(key: string, value: string): boolean {
      const k = prefixed(key);
      fallback.set(k, value);
      const ls = getLocalStorage();
      if (ls) {
        try {
          ls.setItem(k, value);
        } catch {
          return false; // quota or security error; this tab still has it in memory
        }
      }
      return true;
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

    keys(): string[] {
      const all = new Set(fallback.keys());
      try {
        const ls = getLocalStorage();
        for (let i = 0; ls && i < ls.length; i++) all.add(ls.key(i) ?? "");
      } catch {
        // Ignore security errors; the in-memory fallback has this tab's keys.
      }
      return [...all].filter((key) => key !== "" && key.startsWith(prefix)).map((key) => key.slice(prefix.length));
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
