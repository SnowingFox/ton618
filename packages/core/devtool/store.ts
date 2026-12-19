// The developer devtool's own UI preferences: whether the panel is open, where the DEV pill
// sits on the right edge, and which folders are collapsed. Durable layout only; no server data.
// Persisted to localStorage under `galaxia.devtool` (the core storage adapter).

import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";

export const DEVTOOL_STORAGE_KEY = "galaxia.devtool";

/** Default pill position, as a fraction of the window height. */
export const DEVTOOL_DEFAULT_TOP = 0.62;

/** Keep the pill off the very top and bottom edges. */
export function clampDevToolTop(top: number): number {
  if (!Number.isFinite(top)) return DEVTOOL_DEFAULT_TOP;
  return Math.min(0.92, Math.max(0.08, top));
}

export interface DevToolPrefs {
  open: boolean;
  top: number;
  closedFolders: string[];
}

export interface DevToolState extends DevToolPrefs {
  setOpen: (open: boolean) => void;
  toggleOpen: () => void;
  setTop: (top: number) => void;
  toggleFolder: (title: string) => void;
  reset: () => void;
}

export const DEVTOOL_DEFAULT_PREFS: DevToolPrefs = {
  open: false,
  top: DEVTOOL_DEFAULT_TOP,
  closedFolders: [],
};

/** Coerces whatever storage held into valid prefs (old or hand-edited values never crash). */
export function sanitizeDevToolPrefs(raw: unknown): DevToolPrefs {
  if (!raw || typeof raw !== "object") return { ...DEVTOOL_DEFAULT_PREFS };
  const value = raw as Partial<Record<keyof DevToolPrefs, unknown>>;
  return {
    open: value.open === true,
    top: typeof value.top === "number" ? clampDevToolTop(value.top) : DEVTOOL_DEFAULT_TOP,
    closedFolders: Array.isArray(value.closedFolders)
      ? [...new Set(value.closedFolders.filter((t): t is string => typeof t === "string"))]
      : [],
  };
}

export const useDevToolStore = create<DevToolState>()(
  persist(
    (set, get) => ({
      ...DEVTOOL_DEFAULT_PREFS,
      setOpen: (open) => set({ open }),
      toggleOpen: () => set({ open: !get().open }),
      setTop: (top) => set({ top: clampDevToolTop(top) }),
      toggleFolder: (title) => {
        const closed = get().closedFolders;
        set({
          closedFolders: closed.includes(title)
            ? closed.filter((entry) => entry !== title)
            : [...closed, title],
        });
      },
      reset: () => set({ ...DEVTOOL_DEFAULT_PREFS }),
    }),
    {
      name: DEVTOOL_STORAGE_KEY,
      version: 1,
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state): DevToolPrefs => ({
        open: state.open,
        top: state.top,
        closedFolders: state.closedFolders,
      }),
      merge: (persisted, current) => ({ ...current, ...sanitizeDevToolPrefs(persisted) }),
    },
  ),
);
