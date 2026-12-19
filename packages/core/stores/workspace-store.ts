import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";

export const ACTIVE_WORKSPACE_STORAGE_KEY = "galaxia.activeWorkspaceId";

export interface WorkspaceState {
  /** Active workspace ID sent in X-Workspace-ID and ?workspaceId= (persisted). */
  activeWorkspaceId: string | null;
  /** Session-bound CSRF token sent in X-Galaxia-CSRF on mutations (memory only, never persisted). */
  csrfToken: string | null;
}

export interface WorkspaceActions {
  setActiveWorkspaceId: (workspaceId: string | null) => void;
  setCsrfToken: (token: string | null) => void;
  clear: () => void;
}

export type WorkspaceStore = WorkspaceState & WorkspaceActions;

export const useWorkspaceStore = create<WorkspaceStore>()(
  persist(
    (set, get) => ({
      activeWorkspaceId: null,
      csrfToken: null,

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

      clear: () => set({ activeWorkspaceId: null, csrfToken: null }),
    }),
    {
      name: ACTIVE_WORKSPACE_STORAGE_KEY,
      storage: createJSONStorage(() => createCoreZustandStorage()),
      // Strictly keep csrfToken in memory only; never persist it to localStorage.
      partialize: (state) => ({
        activeWorkspaceId: state.activeWorkspaceId,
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
