import { create } from "zustand";
import { persist } from "zustand/middleware";
import { registerPersonStore } from "../platform/person-storage";
import type { EffortLevel, HarnessId } from "../protocol/blocks";
import type { FavoriteModelSlot } from "../protocol/models";
import type { ModelGroupingMode, UserPreferences } from "../protocol/providers";
import {
  DEFAULT_PERMISSION_MODE,
  type PermissionMode,
  type Thread,
  type TurnAttachment,
  type TurnReplyRef,
} from "../protocol/targets";
import { createDraftStorage } from "./draft-saving";
import { isThreadLost } from "./thread-stream-store";
import {
  NO_PASTED,
  joinMessages,
  movePasted,
  putInFront,
  type Draft,
  type PastedPart,
} from "./pasted-parts";

export const COMPOSER_STORAGE_KEY = "ton618.composer";
export const NEW_THREAD_DRAFT_KEY = "__new__";

/**
 * Draft key of the home ("new thread") composer. Each workspace keeps its own, so text typed
 * in one workspace never follows you into another (F8). Without a workspace it is the legacy
 * global key.
 */
export function newThreadDraftKey(workspaceId: string | null | undefined): string {
  const ws = workspaceId?.trim();
  return ws ? `${NEW_THREAD_DRAFT_KEY}:${ws}` : NEW_THREAD_DRAFT_KEY;
}

export const EMPTY_ATTACHMENTS: TurnAttachment[] = [];

export interface ComposerState {
  /** The full text of every draft, pasted texts included. */
  draftsByThread: Record<string, string>;
  /** Which parts of a draft are shown as cards (TON-220). */
  pastedByThread: Record<string, readonly PastedPart[]>;
  attachmentsByThread: Record<string, TurnAttachment[]>;
  replyToByThread: Record<string, TurnReplyRef | null>;
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  planMode: boolean;
  permissionMode: PermissionMode;
  modelGrouping: ModelGroupingMode;
  favorites: FavoriteModelSlot[];
  /** @deprecated Prefer `attachmentsByThread[threadKey]` so attachments stay scoped per thread. */
  attachments: TurnAttachment[];
  selectedProjectId: string | null;
  selectedTargetId: string | null;
  selectedBranch: string | null;
}

export interface ComposerActions {
  /** Sets the full text. Cards whose text is still in it stay cards. */
  setDraft: (threadId: string, text: string) => void;
  editDraft: (threadId: string, change: (draft: Draft) => Draft) => void;
  clearDraft: (threadId: string) => void;
  setReplyTo: (threadId: string, replyTo: TurnReplyRef | null) => void;
  clearReplyTo: (threadId: string) => void;
  /**
   * Put a message back in a thread's composer (rewind, an unsent queued message, a failed
   * send): its text goes before the current draft and its attachments before the current
   * ones, so nothing the user already typed is lost.
   */
  restoreDraft: (
    threadId: string,
    text: string,
    attachments?: readonly TurnAttachment[],
    pasted?: readonly PastedPart[],
  ) => void;
  /**
   * Move a draft left under the old global new-thread key into `key` (the per-workspace
   * key) when that one is still empty.
   */
  claimLegacyNewThreadDraft: (key: string) => void;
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
  addAttachment: (attachment: TurnAttachment, threadId?: string) => void;
  removeAttachment: (attachmentId: string, threadId?: string) => void;
  setAttachments: (attachments: TurnAttachment[], threadId?: string) => void;
  clearAttachments: (threadId?: string) => void;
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
  pastedByThread: {},
  attachmentsByThread: {},
  replyToByThread: {},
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

type Drafts = Pick<ComposerState, "draftsByThread" | "pastedByThread">;
/** Only the fields needed to resolve written @mentions survive. Uploads and quotes stay in memory. */
type SavedComposer = Omit<
  ComposerState,
  "attachmentsByThread" | "replyToByThread" | "attachments" | "planMode" | "selectedBranch"
> & { mentionsByThread?: Record<string, TurnAttachment[]> };

function draftMentions(state: ComposerState): Record<string, TurnAttachment[]> {
  const kept: Record<string, TurnAttachment[]> = {};
  for (const [key, items] of Object.entries(state.attachmentsByThread)) {
    if (!state.draftsByThread[key]?.includes("@")) continue;
    const mentions = items.filter((a) => a.token && a.kind !== "file" && a.kind !== "image" && a.kind !== "skill" && a.kind !== "clipboard");
    if (mentions.length) kept[key] = mentions.map(({ id, kind, name, token, ref, path }) => ({ id, kind, name, token, ref, path }));
  }
  return kept;
}

export function draftAt(state: Drafts, threadId: string): Draft {
  return {
    text: state.draftsByThread[threadId] ?? "",
    pasted: state.pastedByThread[threadId] ?? NO_PASTED,
  };
}

function withDraft(state: Drafts, key: string, { text, pasted }: Draft): Drafts {
  const pastedByThread = { ...state.pastedByThread };
  if (pasted.length > 0) pastedByThread[key] = pasted;
  else delete pastedByThread[key];
  // The draft written last goes last: of the new pasted texts, its are the first to be kept.
  const { [key]: _before, ...others } = state.draftsByThread;
  return { draftsByThread: { ...others, [key]: text }, pastedByThread };
}

export const useComposerStore = create<ComposerStore>()(
  persist(
    (set, get) => ({
      ...DEFAULT_COMPOSER_STATE,

      setDraft: (threadId, text) =>
        get().editDraft(threadId, (draft) => ({ text, pasted: movePasted(draft, text) })),

      editDraft: (threadId, change) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          return withDraft(state, key, change(draftAt(state, key)));
        }),

      clearDraft: (threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          if (!(key in state.draftsByThread)) return state;
          const { draftsByThread, pastedByThread } = withDraft(state, key, { text: "", pasted: NO_PASTED });
          delete draftsByThread[key];
          return { draftsByThread, pastedByThread };
        }),

      setReplyTo: (threadId, replyTo) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          if (!replyTo) {
            if (!(key in state.replyToByThread)) return state;
            const next = { ...state.replyToByThread };
            delete next[key];
            return { replyToByThread: next };
          }
          // A send or rewind that comes back late: the quote is not theirs to see any more.
          if (isThreadLost(key)) return state;
          return {
            replyToByThread: {
              ...state.replyToByThread,
              [key]: replyTo,
            },
          };
        }),

      clearReplyTo: (threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          if (!(key in state.replyToByThread)) return state;
          const next = { ...state.replyToByThread };
          delete next[key];
          return { replyToByThread: next };
        }),

      restoreDraft: (threadId, text, attachments, pasted = NO_PASTED) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const patch: Partial<ComposerState> = withDraft(
            state,
            key,
            putInFront({ text, pasted }, draftAt(state, key)),
          );
          if (attachments && attachments.length > 0) {
            const current = state.attachmentsByThread[key] ?? [];
            const restoredIds = new Set(attachments.map((a) => a.id));
            const nextList = [
              ...attachments,
              ...current.filter((a) => !restoredIds.has(a.id)),
            ];
            patch.attachmentsByThread = { ...state.attachmentsByThread, [key]: nextList };
            if (key === NEW_THREAD_DRAFT_KEY) patch.attachments = nextList;
          }
          return patch;
        }),

      claimLegacyNewThreadDraft: (key) =>
        set((state) => {
          if (key === NEW_THREAD_DRAFT_KEY) return state;
          const legacy = state.draftsByThread[NEW_THREAD_DRAFT_KEY];
          if (legacy === undefined) return state;
          const free = !(state.draftsByThread[key] ?? "").trim() && Boolean(legacy.trim());
          const next = free ? withDraft(state, key, draftAt(state, NEW_THREAD_DRAFT_KEY)) : state;
          const { draftsByThread, pastedByThread } = withDraft(next, NEW_THREAD_DRAFT_KEY, { text: "", pasted: NO_PASTED });
          delete draftsByThread[NEW_THREAD_DRAFT_KEY];
          return { draftsByThread, pastedByThread };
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

      setPermissionMode: () => set({ permissionMode: DEFAULT_PERMISSION_MODE }),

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

      addAttachment: (attachment, threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const prev = state.attachmentsByThread[key] ?? [];
          const nextList = [
            ...prev.filter((item) => item.id !== attachment.id),
            attachment,
          ];
          return {
            attachmentsByThread: {
              ...state.attachmentsByThread,
              [key]: nextList,
            },
            attachments: key === NEW_THREAD_DRAFT_KEY ? nextList : state.attachments,
          };
        }),

      removeAttachment: (attachmentId, threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const prev = state.attachmentsByThread[key];
          if (!prev) return state;
          const nextList = prev.filter((item) => item.id !== attachmentId);
          const nextMap = { ...state.attachmentsByThread };
          if (nextList.length === 0) delete nextMap[key];
          else nextMap[key] = nextList;
          return {
            attachmentsByThread: nextMap,
            attachments: key === NEW_THREAD_DRAFT_KEY ? nextList : state.attachments,
          };
        }),

      setAttachments: (attachments, threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const nextMap = { ...state.attachmentsByThread };
          if (attachments.length === 0) delete nextMap[key];
          else nextMap[key] = attachments;
          return {
            attachmentsByThread: nextMap,
            attachments: key === NEW_THREAD_DRAFT_KEY ? attachments : state.attachments,
          };
        }),

      clearAttachments: (threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          if (
            !(key in state.attachmentsByThread) &&
            (key !== NEW_THREAD_DRAFT_KEY || state.attachments.length === 0)
          ) {
            return state;
          }
          const nextMap = { ...state.attachmentsByThread };
          delete nextMap[key];
          return {
            attachmentsByThread: nextMap,
            attachments: key === NEW_THREAD_DRAFT_KEY ? [] : state.attachments,
          };
        }),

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
          // `/plan` in the composer is a per-message prefix (`hasLeadingPlanToken(draft)`);
          // never auto-inject `/plan ` into an empty draft just by opening a thread.
          planMode: false,
          permissionMode: DEFAULT_PERMISSION_MODE,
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
      name: COMPOSER_STORAGE_KEY,
      version: 4,
      // v4: permission picker removed from the composer toolbar; always default to Skip permissions.
      migrate: (persisted, version) => {
        const state = (persisted ?? {}) as SavedComposer;
        if (version < 4) {
          return { ...state, permissionMode: DEFAULT_PERMISSION_MODE };
        }
        return state;
      },
      storage: createDraftStorage<SavedComposer>(),
      merge: (persisted, current) => {
        const { mentionsByThread, ...saved } = { draftsByThread: {}, pastedByThread: {}, ...(persisted as Partial<SavedComposer> | undefined) };
        const attachmentsByThread = { ...current.attachmentsByThread };
        for (const [key, mentions] of Object.entries(mentionsByThread ?? {})) {
          if (!saved.draftsByThread[key] || !Array.isArray(mentions)) continue;
          const live = attachmentsByThread[key] ?? [];
          attachmentsByThread[key] = [...mentions.filter((a) => !live.some((b) => a.id === b.id)), ...live];
        }
        // Typed while the server could not say yet who this is (it was away): behind the saved draft, as typed.
        const drafts = Object.keys(current.draftsByThread).reduce<Drafts>((out, key) => {
          const before = draftAt(saved, key);
          const typed = draftAt(current, key);
          return withDraft(out, key, before.text === typed.text ? typed : joinMessages([before, typed]));
        }, saved);
        return { ...current, ...saved, draftsByThread: drafts.draftsByThread, pastedByThread: drafts.pastedByThread,
          attachmentsByThread, attachments: attachmentsByThread[NEW_THREAD_DRAFT_KEY] ?? current.attachments };
      },
      partialize: (state) => ({
        draftsByThread: state.draftsByThread,
        pastedByThread: state.pastedByThread,
        mentionsByThread: draftMentions(state),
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

registerPersonStore({
  reset: () => useComposerStore.getState().reset(),
  load: () => {
    const typed = Object.keys(useComposerStore.getState().draftsByThread).length > 0;
    void useComposerStore.persist.rehydrate();
    if (typed) useComposerStore.setState({}); // loading alone saves nothing
  },
});
