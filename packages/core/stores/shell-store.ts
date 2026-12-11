import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";

export const SIDEBAR_WIDTH_MIN = 224;
export const SIDEBAR_WIDTH_MAX = 330;
export const SIDEBAR_WIDTH_DEFAULT = 240;

export const DIFF_DRAWER_WIDTH_MIN = 280;
export const DIFF_DRAWER_WIDTH_MAX = 900;
export const DIFF_DRAWER_WIDTH_DEFAULT = 420;

export function clampSidebarWidth(width: number): number {
  if (!Number.isFinite(width)) return SIDEBAR_WIDTH_DEFAULT;
  return Math.min(
    SIDEBAR_WIDTH_MAX,
    Math.max(SIDEBAR_WIDTH_MIN, Math.round(width)),
  );
}

export function clampDiffDrawerWidth(width: number): number {
  if (!Number.isFinite(width)) return DIFF_DRAWER_WIDTH_DEFAULT;
  return Math.min(
    DIFF_DRAWER_WIDTH_MAX,
    Math.max(DIFF_DRAWER_WIDTH_MIN, Math.round(width)),
  );
}

/**
 * Right-hand side view inside the thread page.
 * - subagent: inspect one subagent task's transcript
 * - tasks: list of background work (subagents / shells / monitors)
 */
export type RightPanelState =
  | { kind: "subagent"; threadId: string; taskId: string }
  | { kind: "tasks"; threadId: string; tab: "all" | "working" | "shell" | "btw" }
  | null;

export interface ShellState {
  rightPanel: RightPanelState;
  sidebarOpen: boolean;
  sidebarWidth: number;
  diffDrawerOpen: boolean;
  diffDrawerWidth: number;
  commandMenuOpen: boolean;
  welcomeDismissed: boolean;
}

export interface ShellActions {
  openRightPanel: (panel: Exclude<RightPanelState, null>) => void;
  closeRightPanel: () => void;
  setSidebarOpen: (open: boolean) => void;
  toggleSidebar: () => void;
  setSidebarWidth: (width: number) => void;
  setDiffDrawerOpen: (open: boolean) => void;
  toggleDiffDrawer: () => void;
  setDiffDrawerWidth: (width: number) => void;
  setCommandMenuOpen: (open: boolean) => void;
  toggleCommandMenu: () => void;
  setWelcomeDismissed: (dismissed: boolean) => void;
  reset: () => void;
}

export type ShellStore = ShellState & ShellActions;

export const DEFAULT_SHELL_STATE: ShellState = {
  rightPanel: null,
  sidebarOpen: true,
  sidebarWidth: SIDEBAR_WIDTH_DEFAULT,
  diffDrawerOpen: false,
  diffDrawerWidth: DIFF_DRAWER_WIDTH_DEFAULT,
  commandMenuOpen: false,
  welcomeDismissed: false,
};

export const useShellStore = create<ShellStore>()(
  persist(
    (set) => ({
      ...DEFAULT_SHELL_STATE,

      openRightPanel: (rightPanel) => set({ rightPanel }),

      closeRightPanel: () => set({ rightPanel: null }),

      setSidebarOpen: (sidebarOpen) => set({ sidebarOpen }),

      toggleSidebar: () =>
        set((state) => ({ sidebarOpen: !state.sidebarOpen })),

      setSidebarWidth: (width) =>
        set({ sidebarWidth: clampSidebarWidth(width) }),

      setDiffDrawerOpen: (diffDrawerOpen) => set({ diffDrawerOpen }),

      toggleDiffDrawer: () =>
        set((state) => ({ diffDrawerOpen: !state.diffDrawerOpen })),

      setDiffDrawerWidth: (width) =>
        set({ diffDrawerWidth: clampDiffDrawerWidth(width) }),

      setCommandMenuOpen: (commandMenuOpen) => set({ commandMenuOpen }),

      toggleCommandMenu: () =>
        set((state) => ({ commandMenuOpen: !state.commandMenuOpen })),

      setWelcomeDismissed: (welcomeDismissed) => set({ welcomeDismissed }),

      reset: () => set({ ...DEFAULT_SHELL_STATE }),
    }),
    {
      name: "ton618.shell",
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state) => ({
        sidebarOpen: state.sidebarOpen,
        sidebarWidth: state.sidebarWidth,
        diffDrawerWidth: state.diffDrawerWidth,
        welcomeDismissed: state.welcomeDismissed,
      }),
    },
  ),
);
