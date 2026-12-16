import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "@ton618/core";

export interface DesktopTab {
  id: string;
  title: string;
  path: string;
  history: string[];
  historyIndex: number;
}

export interface OpenTabOptions {
  /** If true, focus an existing tab with the same path instead of opening a duplicate. */
  dedupe?: boolean;
  /** Whether to activate the opened tab immediately (defaults to true). */
  activate?: boolean;
}

export interface TabStoreState {
  tabs: DesktopTab[];
  activeTabId: string;
  openTab: (path?: string, title?: string, opts?: OpenTabOptions) => string;
  closeTab: (id: string) => void;
  selectTab: (id: string) => void;
  selectTabByIndex: (oneBasedIndex: number) => void;
  updateActivePath: (path: string, title?: string) => void;
  syncTabNavigation: (
    id: string,
    path: string,
    kind: "PUSH" | "REPLACE" | "POP",
    popDelta?: number,
    title?: string,
  ) => void;
}

const DEFAULT_TAB_PATH = "/new";
const MAX_TAB_HISTORY = 50;

function createTabId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `tab-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}

export function normalizeTabPath(rawPath?: string): string {
  const trimmed = rawPath?.trim();
  if (!trimmed) return DEFAULT_TAB_PATH;
  if (trimmed === "/") return DEFAULT_TAB_PATH;
  return trimmed.startsWith("/") ? trimmed : `/${trimmed}`;
}

export function deriveTabTitle(path: string, explicitTitle?: string): string {
  const custom = explicitTitle?.trim();
  if (custom) return custom;

  const pathname = path.split(/[?#]/, 1)[0] || DEFAULT_TAB_PATH;
  if (pathname === "/" || pathname === "/new") return "New Thread";
  if (pathname === "/threads") return "Threads";
  if (pathname.startsWith("/threads/")) return "Thread";
  if (pathname === "/captains" || pathname.startsWith("/captains/outcomes") || pathname.startsWith("/captains/automations")) {
    return "Captains";
  }
  if (pathname.startsWith("/bots/") || pathname.startsWith("/captains/")) return "Bot";
  if (pathname === "/fleet") return "Fleet";
  if (pathname.startsWith("/devices") || pathname.startsWith("/machines") || pathname.startsWith("/devboxes")) return "Devices";
  if (pathname.startsWith("/admin")) return "Admin";
  if (pathname.startsWith("/projects")) return "Projects";
  if (pathname.startsWith("/settings/appearance")) return "Appearance";
  if (pathname.startsWith("/settings/providers")) return "Providers";
  if (pathname.startsWith("/settings/harnesses")) return "Harnesses";
  if (pathname.startsWith("/settings/mcp")) return "MCP Servers";
  if (pathname.startsWith("/settings/nodes") || pathname.startsWith("/settings/daemon")) {
    return "Nodes";
  }
  if (pathname.startsWith("/settings")) return "Settings";
  return "TON 618";
}

function createTab(path = DEFAULT_TAB_PATH, title?: string): DesktopTab {
  const cleanPath = normalizeTabPath(path);
  return {
    id: createTabId(),
    title: deriveTabTitle(cleanPath, title),
    path: cleanPath,
    history: [cleanPath],
    historyIndex: 0,
  };
}

const initialTab = createTab(DEFAULT_TAB_PATH);

export const useTabStore = create<TabStoreState>()(
  persist(
    (set, get) => ({
      tabs: [initialTab],
      activeTabId: initialTab.id,

      openTab: (path = DEFAULT_TAB_PATH, title, opts) => {
        const cleanPath = normalizeTabPath(path);
        const activate = opts?.activate ?? true;
        const dedupe = opts?.dedupe ?? false;
        const state = get();

        if (dedupe) {
          const existing = state.tabs.find((tab) => tab.path === cleanPath);
          if (existing) {
            if (activate && state.activeTabId !== existing.id) {
              set({ activeTabId: existing.id });
            }
            return existing.id;
          }
        }

        const nextTab = createTab(cleanPath, title);
        set({
          tabs: [...state.tabs, nextTab],
          activeTabId: activate ? nextTab.id : state.activeTabId,
        });
        return nextTab.id;
      },

      closeTab: (id) => {
        const state = get();
        const index = state.tabs.findIndex((tab) => tab.id === id);
        if (index === -1) return;

        if (state.tabs.length <= 1) {
          const fresh = createTab(DEFAULT_TAB_PATH);
          set({ tabs: [fresh], activeTabId: fresh.id });
          return;
        }

        const nextTabs = state.tabs.filter((tab) => tab.id !== id);
        const nextActiveId =
          state.activeTabId === id
            ? (nextTabs[Math.min(index, nextTabs.length - 1)]?.id ??
              nextTabs[0]!.id)
            : state.activeTabId;

        set({ tabs: nextTabs, activeTabId: nextActiveId });
      },

      selectTab: (id) => {
        const state = get();
        if (state.activeTabId === id) return;
        if (!state.tabs.some((tab) => tab.id === id)) return;
        set({ activeTabId: id });
      },

      selectTabByIndex: (oneBasedIndex) => {
        const state = get();
        if (state.tabs.length === 0 || oneBasedIndex < 1) return;
        // Browser convention: Cmd+9 jumps to the last tab regardless of count.
        const target =
          oneBasedIndex === 9
            ? state.tabs[state.tabs.length - 1]
            : state.tabs[oneBasedIndex - 1];
        if (target && target.id !== state.activeTabId) {
          set({ activeTabId: target.id });
        }
      },

      updateActivePath: (path, title) => {
        const { activeTabId, syncTabNavigation } = get();
        syncTabNavigation(activeTabId, path, "REPLACE", undefined, title);
      },

      syncTabNavigation: (id, path, kind, popDelta, title) => {
        const cleanPath = normalizeTabPath(path);
        set((state) => {
          const index = state.tabs.findIndex((tab) => tab.id === id);
          if (index === -1) return state;

          const current = state.tabs[index]!;
          let nextHistory = current.history.length > 0 ? current.history : [current.path];
          let nextIndex = Math.max(
            0,
            Math.min(current.historyIndex, nextHistory.length - 1),
          );

          if (kind === "PUSH") {
            if (nextHistory[nextIndex] !== cleanPath) {
              const truncated = nextHistory.slice(0, nextIndex + 1);
              truncated.push(cleanPath);
              nextHistory =
                truncated.length > MAX_TAB_HISTORY
                  ? truncated.slice(truncated.length - MAX_TAB_HISTORY)
                  : truncated;
              nextIndex = nextHistory.length - 1;
            }
          } else if (kind === "REPLACE") {
            if (nextHistory[nextIndex] !== cleanPath) {
              nextHistory = [...nextHistory];
              nextHistory[nextIndex] = cleanPath;
            }
          } else if (kind === "POP") {
            if (typeof popDelta === "number" && popDelta !== 0) {
              const candidateIndex = Math.max(
                0,
                Math.min(nextHistory.length - 1, nextIndex + popDelta),
              );
              nextIndex = candidateIndex;
              if (nextHistory[nextIndex] !== cleanPath) {
                nextHistory = [...nextHistory];
                nextHistory[nextIndex] = cleanPath;
              }
            } else {
              const found = nextHistory.lastIndexOf(cleanPath);
              if (found >= 0) {
                nextIndex = found;
              } else {
                nextHistory = [...nextHistory];
                nextHistory[nextIndex] = cleanPath;
              }
            }
          }

          const nextTitle = deriveTabTitle(cleanPath, title);
          if (
            current.path === cleanPath &&
            current.title === nextTitle &&
            current.history === nextHistory &&
            current.historyIndex === nextIndex
          ) {
            return state;
          }

          const nextTabs = [...state.tabs];
          nextTabs[index] = {
            ...current,
            path: cleanPath,
            title: nextTitle,
            history: nextHistory,
            historyIndex: nextIndex,
          };
          return { tabs: nextTabs };
        });
      },
    }),
    {
      name: "ton618.desktop.tabs",
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state) => ({
        tabs: state.tabs,
        activeTabId: state.activeTabId,
      }),
      onRehydrateStorage: () => (rehydrated) => {
        if (!rehydrated) return;
        if (!Array.isArray(rehydrated.tabs) || rehydrated.tabs.length === 0) {
          const fresh = createTab(DEFAULT_TAB_PATH);
          rehydrated.tabs = [fresh];
          rehydrated.activeTabId = fresh.id;
          return;
        }
        rehydrated.tabs = rehydrated.tabs.map((tab) => {
          const cleanPath = normalizeTabPath(tab.path);
          const history =
            Array.isArray(tab.history) && tab.history.length > 0
              ? tab.history.map((entry) => normalizeTabPath(entry))
              : [cleanPath];
          const historyIndex =
            typeof tab.historyIndex === "number" &&
            tab.historyIndex >= 0 &&
            tab.historyIndex < history.length
              ? tab.historyIndex
              : history.length - 1;
          return {
            id: tab.id || createTabId(),
            title: deriveTabTitle(cleanPath, tab.title),
            path: cleanPath,
            history,
            historyIndex,
          };
        });
        if (!rehydrated.tabs.some((tab) => tab.id === rehydrated.activeTabId)) {
          rehydrated.activeTabId = rehydrated.tabs[0]!.id;
        }
      },
    },
  ),
);

export function getActiveTab(state: TabStoreState): DesktopTab {
  return (
    state.tabs.find((tab) => tab.id === state.activeTabId) ??
    state.tabs[0] ??
    initialTab
  );
}
