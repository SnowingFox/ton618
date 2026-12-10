import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";
import type { EffortLevel, HarnessId } from "../protocol/blocks";
import type { FavoriteModelSlot } from "../protocol/models";
import type { ModelGroupingMode, UserPreferences } from "../protocol/providers";
import {
  DEFAULT_PERMISSION_MODE,
  type PermissionMode,
  type Thread,
  type TurnAttachment,
} from "../protocol/targets";

export const NEW_THREAD_DRAFT_KEY = "__new__";

export interface ComposerState {
  draftsByThread: Record<string, string>;
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  planMode: boolean;
  permissionMode: PermissionMode;
  modelGrouping: ModelGroupingMode;
  favorites: FavoriteModelSlot[];
  attachments: TurnAttachment[];
  selectedProjectId: string | null;
  selectedTargetId: string | null;
  selectedBranch: string | null;
}

export interface ComposerActions {
  setDraft: (threadId: string, text: string) => void;
  clearDraft: (threadId: string) => void;
  setHarness: (harness: HarnessId) => void;
  setModel: (modelKey: string, routeId: string) => void;
  setModelKey: (modelKey: string) => void;
  setRouteId: (routeId: string) => void;
  setEffort: (effort: EffortLevel) => void;
  setFastMode: (fastMode: boolean) => void;
  toggleFastMode: () => void;
  setPlanMode: (planMode: boolean) => void;
  togglePlanMode: () => void;
  setPermissionMode: (permissionMode: PermissionMode) => void;
  setModelGrouping: (modelGrouping: ModelGroupingMode) => void;
  setFavorites: (favorites: FavoriteModelSlot[]) => void;
  toggleFavorite: (slot: FavoriteModelSlot) => void;
  addAttachment: (attachment: TurnAttachment) => void;
  removeAttachment: (attachmentId: string) => void;
  setAttachments: (attachments: TurnAttachment[]) => void;
  clearAttachments: () => void;
  setSelectedProjectId: (projectId: string | null) => void;
  setSelectedTargetId: (targetId: string | null) => void;
  setSelectedBranch: (branch: string | null) => void;
  applyFromThread: (
    thread: Pick<
      Thread,
      | "harness"
      | "modelKey"
      | "routeId"
      | "effort"
      | "fastMode"
      | "planMode"
      | "permissionMode"
      | "projectId"
      | "targetId"
      | "branch"
    >,
  ) => void;
  applyFromPreferences: (prefs: UserPreferences) => void;
  reset: () => void;
}

export type ComposerStore = ComposerState & ComposerActions;

export const DEFAULT_COMPOSER_STATE: ComposerState = {
  draftsByThread: {},
  harness: "claude-code",
  modelKey: "",
  routeId: "",
  effort: "high",
  fastMode: false,
  planMode: false,
  permissionMode: DEFAULT_PERMISSION_MODE,
  modelGrouping: "route",
  favorites: [],
  attachments: [],
  selectedProjectId: null,
  selectedTargetId: null,
  selectedBranch: null,
};

function isSameFavorite(a: FavoriteModelSlot, b: FavoriteModelSlot): boolean {
  return a.modelKey === b.modelKey && a.routeId === b.routeId;
}

export const useComposerStore = create<ComposerStore>()(
  persist(
    (set) => ({
      ...DEFAULT_COMPOSER_STATE,

      setDraft: (threadId, text) =>
        set((state) => ({
          draftsByThread: {
            ...state.draftsByThread,
            [threadId || NEW_THREAD_DRAFT_KEY]: text,
          },
        })),

      clearDraft: (threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          if (!(key in state.draftsByThread)) return state;
          const next = { ...state.draftsByThread };
          delete next[key];
          return { draftsByThread: next };
        }),

      setHarness: (harness) => set({ harness }),

      setModel: (modelKey, routeId) => set({ modelKey, routeId }),

      setModelKey: (modelKey) => set({ modelKey }),

      setRouteId: (routeId) => set({ routeId }),

      setEffort: (effort) => set({ effort }),

      setFastMode: (fastMode) => set({ fastMode }),

      toggleFastMode: () => set((state) => ({ fastMode: !state.fastMode })),

      setPlanMode: (planMode) => set({ planMode }),

      togglePlanMode: () => set((state) => ({ planMode: !state.planMode })),

      setPermissionMode: (permissionMode) => set({ permissionMode }),

      setModelGrouping: (modelGrouping) => set({ modelGrouping }),

      setFavorites: (favorites) => set({ favorites }),

      toggleFavorite: (slot) =>
        set((state) => {
          const exists = state.favorites.some((item) =>
            isSameFavorite(item, slot),
          );
          return {
            favorites: exists
              ? state.favorites.filter((item) => !isSameFavorite(item, slot))
              : [...state.favorites, slot],
          };
        }),

      addAttachment: (attachment) =>
        set((state) => ({
          attachments: [
            ...state.attachments.filter((item) => item.id !== attachment.id),
            attachment,
          ],
        })),

      removeAttachment: (attachmentId) =>
        set((state) => ({
          attachments: state.attachments.filter(
            (item) => item.id !== attachmentId,
          ),
        })),

      setAttachments: (attachments) => set({ attachments }),

      clearAttachments: () => set({ attachments: [] }),

      setSelectedProjectId: (selectedProjectId) => set({ selectedProjectId }),

      setSelectedTargetId: (selectedTargetId) => set({ selectedTargetId }),

      setSelectedBranch: (selectedBranch) => set({ selectedBranch }),

      applyFromThread: (thread) =>
        set({
          harness: thread.harness,
          modelKey: thread.modelKey,
          routeId: thread.routeId,
          effort: thread.effort,
          fastMode: thread.fastMode ?? false,
          planMode: thread.planMode ?? false,
          permissionMode: thread.permissionMode ?? DEFAULT_PERMISSION_MODE,
          selectedProjectId: thread.projectId ?? null,
          selectedTargetId: thread.targetId,
          selectedBranch: thread.branch ?? null,
        }),

      applyFromPreferences: (prefs) =>
        set((state) => ({
          harness: prefs.defaultHarness ?? state.harness,
          modelKey: prefs.defaultModelKey ?? state.modelKey,
          routeId: prefs.defaultRouteId ?? state.routeId,
          effort: prefs.defaultEffort ?? state.effort,
          fastMode: prefs.defaultFastMode ?? state.fastMode,
          modelGrouping: prefs.modelGrouping ?? state.modelGrouping,
          favorites: prefs.favorites ?? state.favorites,
        })),

      reset: () => set({ ...DEFAULT_COMPOSER_STATE }),
    }),
    {
      name: "ton618.composer",
      version: 3,
      // v2/v3: default permission mode became "Skip permissions" (bypassPermissions).
      // v3 re-runs it for state that picked up a legacy "default" from an old thread.
      migrate: (persisted, version) => {
        const state = (persisted ?? {}) as Partial<ComposerState>;
        if (version < 3) {
          return { ...state, permissionMode: DEFAULT_PERMISSION_MODE };
        }
        return state;
      },
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state) => ({
        draftsByThread: state.draftsByThread,
        harness: state.harness,
        modelKey: state.modelKey,
        routeId: state.routeId,
        effort: state.effort,
        fastMode: state.fastMode,
        permissionMode: state.permissionMode,
        modelGrouping: state.modelGrouping,
        favorites: state.favorites,
        selectedProjectId: state.selectedProjectId,
        selectedTargetId: state.selectedTargetId,
      }),
    },
  ),
);
