import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";

export const SIDEBAR_WIDTH_MIN = 224;
export const SIDEBAR_WIDTH_MAX = 330;
export const SIDEBAR_WIDTH_DEFAULT = 240;

export const DIFF_DRAWER_WIDTH_MIN = 280;
export const DIFF_DRAWER_WIDTH_MAX = 900;
export const DIFF_DRAWER_WIDTH_DEFAULT = 420;

export const WORKSPACE_PANEL_WIDTH_MIN = 320;
export const WORKSPACE_PANEL_WIDTH_MAX = 760;
export const WORKSPACE_PANEL_WIDTH_DEFAULT = 400;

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

export function clampWorkspacePanelWidth(width: number): number {
  if (!Number.isFinite(width)) return WORKSPACE_PANEL_WIDTH_DEFAULT;
  return Math.min(
    WORKSPACE_PANEL_WIDTH_MAX,
    Math.max(WORKSPACE_PANEL_WIDTH_MIN, Math.round(width)),
  );
}

export type WorkspacePanelKind = "bot" | "thread";

/** Bot pages show the workspace panel unless the user closed it. */
const DEFAULT_BOT_WORKSPACE_PANEL_OPEN = true;

/** Most bots whose workspace panel open state is remembered (oldest dropped first). */
export const BOT_WORKSPACE_PANEL_MAX_ENTRIES = 200;

/**
 * A bot's panel open state: the choice made on that bot, else the bot-wide preference
 * (`workspacePanelOpenByKind.bot`, itself open by default) so a user who closed the bot
 * panel before per-bot memory existed keeps it closed on bots they haven't touched.
 */
export function resolveBotWorkspacePanelOpen(
  map: Readonly<Record<string, boolean>> | undefined,
  botId: string | null | undefined,
  fallback: boolean = DEFAULT_BOT_WORKSPACE_PANEL_OPEN,
): boolean {
  if (!botId || !map) return fallback;
  const value = map[botId];
  return typeof value === "boolean" ? value : fallback;
}

function capBotWorkspacePanelOpen(
  map: Record<string, boolean>,
): Record<string, boolean> {
  const keys = Object.keys(map);
  if (keys.length <= BOT_WORKSPACE_PANEL_MAX_ENTRIES) return map;
  const out: Record<string, boolean> = {};
  for (const key of keys.slice(keys.length - BOT_WORKSPACE_PANEL_MAX_ENTRIES)) {
    out[key] = map[key]!;
  }
  return out;
}

/** Keeps only boolean entries with non-empty keys, capped to the newest 200. */
export function sanitizeBotWorkspacePanelOpen(
  value: unknown,
): Record<string, boolean> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const out: Record<string, boolean> = {};
  for (const [key, open] of Object.entries(value as Record<string, unknown>)) {
    if (key && typeof open === "boolean") out[key] = open;
  }
  return capBotWorkspacePanelOpen(out);
}

/** Writes `botId` as the newest entry, then drops the oldest beyond the cap. */
function writeBotWorkspacePanelOpen(
  map: Readonly<Record<string, boolean>>,
  botId: string,
  open: boolean,
): Record<string, boolean> {
  const { [botId]: _previous, ...rest } = map;
  return capBotWorkspacePanelOpen({ ...rest, [botId]: open });
}

export interface WorkspacePanelOpenByKind {
  bot: boolean;
  thread: boolean;
}

/**
 * Right-hand side view inside the thread page.
 * - subagent: inspect one subagent task's transcript
 * - tasks: list of background work (subagents / shells / monitors)
 */
export type RightPanelState =
  | { kind: "subagent"; threadId: string; taskId: string }
  | { kind: "tasks"; threadId: string; tab: "all" | "working" | "shell" }
  | null;

export interface ShellState {
  rightPanel: RightPanelState;
  sidebarOpen: boolean;
  sidebarWidth: number;
  diffDrawerOpen: boolean;
  diffDrawerWidth: number;
  workspacePanelOpenByKind: WorkspacePanelOpenByKind;
  /** Per-bot workspace panel open state (absent = `workspacePanelOpenByKind.bot`). */
  workspacePanelOpenByBot: Record<string, boolean>;
  workspacePanelWidth: number;
  /** Whether the right workspace panel is temporarily expanded to a wider split. */
  workspacePanelExpanded: boolean;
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
  setWorkspacePanelOpen: (kind: WorkspacePanelKind, open: boolean) => void;
  toggleWorkspacePanel: (kind: WorkspacePanelKind) => void;
  setBotWorkspacePanelOpen: (botId: string, open: boolean) => void;
  toggleBotWorkspacePanel: (botId: string) => void;
  setWorkspacePanelWidth: (width: number) => void;
  setWorkspacePanelExpanded: (expanded: boolean) => void;
  toggleWorkspacePanelExpanded: () => void;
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
  workspacePanelOpenByKind: { bot: DEFAULT_BOT_WORKSPACE_PANEL_OPEN, thread: false },
  workspacePanelOpenByBot: {},
  workspacePanelWidth: WORKSPACE_PANEL_WIDTH_DEFAULT,
  workspacePanelExpanded: false,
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

      setWorkspacePanelOpen: (kind, open) =>
        set((state) => ({
          workspacePanelOpenByKind: {
            ...state.workspacePanelOpenByKind,
            [kind]: open,
          },
        })),

      toggleWorkspacePanel: (kind) =>
        set((state) => ({
          workspacePanelOpenByKind: {
            ...state.workspacePanelOpenByKind,
            [kind]: !state.workspacePanelOpenByKind[kind],
          },
        })),

      setBotWorkspacePanelOpen: (botId, open) => {
        if (!botId) return;
        set((state) => ({
          workspacePanelOpenByBot: writeBotWorkspacePanelOpen(
            state.workspacePanelOpenByBot,
            botId,
            open,
          ),
        }));
      },

      toggleBotWorkspacePanel: (botId) => {
        if (!botId) return;
        set((state) => ({
          workspacePanelOpenByBot: writeBotWorkspacePanelOpen(
            state.workspacePanelOpenByBot,
            botId,
            !resolveBotWorkspacePanelOpen(
              state.workspacePanelOpenByBot,
              botId,
              state.workspacePanelOpenByKind.bot,
            ),
          ),
        }));
      },

      setWorkspacePanelWidth: (width) =>
        set({ workspacePanelWidth: clampWorkspacePanelWidth(width) }),

      setWorkspacePanelExpanded: (workspacePanelExpanded) =>
        set({ workspacePanelExpanded }),

      toggleWorkspacePanelExpanded: () =>
        set((state) => ({
          workspacePanelExpanded: !state.workspacePanelExpanded,
        })),

      setCommandMenuOpen: (commandMenuOpen) => set({ commandMenuOpen }),

      toggleCommandMenu: () =>
        set((state) => ({ commandMenuOpen: !state.commandMenuOpen })),

      setWelcomeDismissed: (welcomeDismissed) => set({ welcomeDismissed }),

      reset: () =>
        set({
          ...DEFAULT_SHELL_STATE,
          workspacePanelOpenByKind: {
            ...DEFAULT_SHELL_STATE.workspacePanelOpenByKind,
          },
          workspacePanelOpenByBot: {},
        }),
    }),
    {
      name: "ton618.shell",
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state) => ({
        sidebarOpen: state.sidebarOpen,
        sidebarWidth: state.sidebarWidth,
        diffDrawerWidth: state.diffDrawerWidth,
        workspacePanelOpenByKind: state.workspacePanelOpenByKind,
        workspacePanelOpenByBot: state.workspacePanelOpenByBot,
        workspacePanelWidth: state.workspacePanelWidth,
        welcomeDismissed: state.welcomeDismissed,
      }),
      merge: (persisted, current) => {
        const p = (persisted ?? {}) as Partial<ShellState>;
        return {
          ...current,
          ...p,
          sidebarWidth:
            typeof p.sidebarWidth === "number"
              ? clampSidebarWidth(p.sidebarWidth)
              : current.sidebarWidth,
          diffDrawerWidth:
            typeof p.diffDrawerWidth === "number"
              ? clampDiffDrawerWidth(p.diffDrawerWidth)
              : current.diffDrawerWidth,
          workspacePanelWidth:
            typeof p.workspacePanelWidth === "number"
              ? clampWorkspacePanelWidth(p.workspacePanelWidth)
              : current.workspacePanelWidth,
          workspacePanelOpenByBot: sanitizeBotWorkspacePanelOpen(
            p.workspacePanelOpenByBot,
          ),
          workspacePanelOpenByKind: {
            ...current.workspacePanelOpenByKind,
            ...(p.workspacePanelOpenByKind &&
            typeof p.workspacePanelOpenByKind === "object"
              ? {
                  ...(typeof p.workspacePanelOpenByKind.bot === "boolean"
                    ? { bot: p.workspacePanelOpenByKind.bot }
                    : {}),
                  ...(typeof p.workspacePanelOpenByKind.thread === "boolean"
                    ? { thread: p.workspacePanelOpenByKind.thread }
                    : {}),
                }
              : {}),
          },
        };
      },
    },
  ),
);
