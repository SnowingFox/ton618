import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";

export const ACTIVE_WORKSPACE_STORAGE_KEY = "ton618.activeWorkspaceId";

export interface WorkspaceState {
  /** Active workspace ID sent in X-Workspace-ID and ?workspaceId= (persisted). */
  activeWorkspaceId: string | null;
  /** Session-bound CSRF token sent in X-Ton618-CSRF on mutations (memory only, never persisted). */
  csrfToken: string | null;
  /** Last authenticated user ID seen in this browser (persisted to detect cross-user swaps). */
  lastUserId: string | null;
}

export interface WorkspaceActions {
  setActiveWorkspaceId: (workspaceId: string | null) => void;
  setCsrfToken: (token: string | null) => void;
  setLastUserId: (userId: string | null) => void;
  clear: () => void;
}

export type WorkspaceStore = WorkspaceState & WorkspaceActions;

export const useWorkspaceStore = create<WorkspaceStore>()(
  persist(
    (set, get) => ({
      activeWorkspaceId: null,
      csrfToken: null,
      lastUserId: null,

      setActiveWorkspaceId: (workspaceId) => {
        const normalized = workspaceId?.trim() || null;
        if (get().activeWorkspaceId === normalized) return;
        set({ activeWorkspaceId: normalized });
      },

      setCsrfToken: (token) => {
        const normalized = token?.trim() || null;
        if (get().csrfToken === normalized) return;
        set({ csrfToken: normalized });
      },

      setLastUserId: (userId) => {
        const normalized = userId?.trim() || null;
        if (get().lastUserId === normalized) return;
        set({ lastUserId: normalized });
      },

      clear: () => set({ activeWorkspaceId: null, csrfToken: null, lastUserId: null }),
    }),
    {
      name: ACTIVE_WORKSPACE_STORAGE_KEY,
      storage: createJSONStorage(() => createCoreZustandStorage()),
      // Strictly keep csrfToken in memory only; never persist it to localStorage.
      partialize: (state) => ({
        activeWorkspaceId: state.activeWorkspaceId,
        lastUserId: state.lastUserId,
      }),
    },
  ),
);

export function getActiveWorkspaceId(): string | null {
  return useWorkspaceStore.getState().activeWorkspaceId;
}

export function getCsrfToken(): string | null {
  return useWorkspaceStore.getState().csrfToken;
}
