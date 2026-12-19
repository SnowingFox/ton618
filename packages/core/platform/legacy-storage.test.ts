import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import {
  createBrowserStorage,
  LEGACY_STORAGE_KEY_PREFIX,
  legacyStorageKey,
  migrateLegacyLocalStorage,
  STORAGE_KEY_PREFIX,
  type KeyValueStorage,
} from "./storage";

// TON-187: localStorage keys moved from `ton618.*` to `galaxia.*`; old values are migrated on
// read and copied over on app start, so nobody loses theme, layout or pinned projects.

function fakeStorage(initial: Record<string, string> = {}): KeyValueStorage & { data: Map<string, string> } {
  const data = new Map(Object.entries(initial));
  return {
    data,
    get length() {
      return data.size;
    },
    key(i: number) {
      return [...data.keys()][i] ?? null;
    },
    getItem(k: string) {
      return data.has(k) ? data.get(k)! : null;
    },
    setItem(k: string, v: string) {
      data.set(k, v);
    },
  };
}

describe("legacy storage keys (TON-187)", () => {
  test("legacyStorageKey maps galaxia.* to its ton618.* twin only", () => {
    assert.equal(LEGACY_STORAGE_KEY_PREFIX, "ton618.");
    assert.equal(STORAGE_KEY_PREFIX, "galaxia.");
    assert.equal(legacyStorageKey("galaxia.theme"), "ton618.theme");
    assert.equal(legacyStorageKey("galaxia.flows-order.cap-1"), "ton618.flows-order.cap-1");
    assert.equal(legacyStorageKey("ton618.theme"), null);
    assert.equal(legacyStorageKey("other"), null);
  });

  test("migrateLegacyLocalStorage copies ton618.* to galaxia.* when the new key is unset", () => {
    const ls = fakeStorage({
      "ton618.theme": "dark",
      "ton618.shell": "expanded",
      "ton618.projects.pinned": "p1",
      "galaxia.theme": "light", // already set: never overwritten
      unrelated: "keep",
    });
    assert.equal(migrateLegacyLocalStorage(ls), 2);
    assert.equal(ls.data.get("galaxia.theme"), "light");
    assert.equal(ls.data.get("galaxia.shell"), "expanded");
    assert.equal(ls.data.get("galaxia.projects.pinned"), "p1");
    // The old keys stay, so a tab still running the previous build keeps its state.
    assert.equal(ls.data.get("ton618.theme"), "dark");
    assert.equal(ls.data.get("unrelated"), "keep");
    // Idempotent: a second run copies nothing.
    assert.equal(migrateLegacyLocalStorage(ls), 0);
  });

  test("migrateLegacyLocalStorage tolerates missing or throwing storage", () => {
    assert.equal(migrateLegacyLocalStorage(null), 0);
    const throwing: KeyValueStorage = {
      length: 1,
      key: () => {
        throw new Error("denied");
      },
      getItem: () => null,
      setItem: () => {},
    };
    assert.equal(migrateLegacyLocalStorage(throwing), 0);
  });

  test("createBrowserStorage reads a pre-rename ton618.* value and copies it under the new key", () => {
    const data = new Map<string, string>([["ton618.theme", "dark"]]);
    const ls = {
      get length() {
        return data.size;
      },
      key: (i: number) => [...data.keys()][i] ?? null,
      getItem: (k: string) => (data.has(k) ? data.get(k)! : null),
      setItem: (k: string, v: string) => void data.set(k, v),
      removeItem: (k: string) => void data.delete(k),
      clear: () => data.clear(),
    };
    const g = globalThis as { window?: unknown; localStorage?: unknown };
    const hadWindow = "window" in g;
    const hadLocal = "localStorage" in g;
    const prevWindow = g.window;
    const prevLocal = g.localStorage;
    g.window = {};
    g.localStorage = ls;
    try {
      const adapter = createBrowserStorage();
      assert.equal(adapter.getItem("galaxia.theme"), "dark");
      assert.equal(data.get("galaxia.theme"), "dark");
      // A new value under the new key wins over the legacy one.
      adapter.setItem("galaxia.theme", "light");
      assert.equal(adapter.getItem("galaxia.theme"), "light");
      // Keys without a galaxia.* twin are untouched.
      assert.equal(adapter.getItem("ton618.theme"), "dark");
    } finally {
      if (hadWindow) g.window = prevWindow;
      else delete g.window;
      if (hadLocal) g.localStorage = prevLocal;
      else delete g.localStorage;
    }
  });
});
