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

/**
 * Draft key of the home ("new thread") composer. Each workspace keeps its own, so text typed
 * in one workspace never follows you into another (F8). Without a workspace it is the legacy
 * global key.
 */
export function newThreadDraftKey(workspaceId: string | null | undefined): string {
  const ws = workspaceId?.trim();
  return ws ? `${NEW_THREAD_DRAFT_KEY}:${ws}` : NEW_THREAD_DRAFT_KEY;
}

/**
 * Text to put back in the composer: `text` first, then whatever was already there (never
 * dropped). Restoring the same text twice does not duplicate it.
 */
export function mergeRestoredDraft(text: string, current: string | undefined): string {
  const restored = text.trim();
  const existing = (current ?? "").trim();
  if (!existing) return text;
  if (!restored || existing === restored || existing.startsWith(`${restored}\n\n`)) {
    return current ?? "";
  }
  return `${text}\n\n${existing}`;
}

export const EMPTY_ATTACHMENTS: TurnAttachment[] = [];

/** A collapsed large plain-text paste stored as a compact chip in the composer (TON-220). */
export interface ClipboardPaste {
  id: string;
  /** Full normalized pasted text (CRLF → LF), preserved verbatim for serialization. */
  text: string;
  /** Number of content lines (at least 1; a single trailing newline does not add an extra line). */
  lineCount: number;
  /** Character length of `text`. */
  charCount: number;
  /** UTF-8 byte size of `text`. */
  byteSize: number;
}

export const EMPTY_CLIPBOARD_PASTES: ClipboardPaste[] = [];

const MAX_PERSISTED_CLIPBOARD_PASTE_BYTES = 128 * 1024;
const MAX_PERSISTED_CLIPBOARD_TOTAL_BYTES = 512 * 1024;

function isValidClipboardPaste(item: unknown): item is ClipboardPaste {
  if (!item || typeof item !== "object") return false;
  const p = item as Partial<ClipboardPaste>;
  return (
    typeof p.id === "string" &&
    p.id.length > 0 &&
    typeof p.text === "string" &&
    typeof p.lineCount === "number" &&
    Number.isFinite(p.lineCount) &&
    p.lineCount >= 1 &&
    typeof p.charCount === "number" &&
    Number.isFinite(p.charCount) &&
    p.charCount >= 0 &&
    typeof p.byteSize === "number" &&
    Number.isFinite(p.byteSize) &&
    p.byteSize >= 0
  );
}

function normalizeClipboardPastesMap(
  byThread: unknown,
): Record<string, ClipboardPaste[]> {
  if (!byThread || typeof byThread !== "object" || Array.isArray(byThread)) {
    return {};
  }
  const out: Record<string, ClipboardPaste[]> = {};
  for (const [key, value] of Object.entries(byThread as Record<string, unknown>)) {
    if (!Array.isArray(value)) continue;
    const valid = value.filter(isValidClipboardPaste);
    if (valid.length > 0) out[key] = valid;
  }
  return out;
}

function pruneClipboardPastesForStorage(
  byThread: Record<string, ClipboardPaste[]> | null | undefined,
): Record<string, ClipboardPaste[]> {
  const safeMap = normalizeClipboardPastesMap(byThread);
  // Prioritize the most recently updated threads and their newest pastes first; once the total
  // localStorage budget is full, stop admitting older threads so stale pastes never displace
  // newer active ones.
  const keptEntries: Array<[string, ClipboardPaste[]]> = [];
  let totalBytes = 0;
  let budgetExhausted = false;
  for (const [key, list] of Object.entries(safeMap).reverse()) {
    if (budgetExhausted) break;
    const keptReversed: ClipboardPaste[] = [];
    for (let i = list.length - 1; i >= 0; i -= 1) {
      const item = list[i]!;
      const bytes = item.byteSize > 0 ? item.byteSize : item.text.length;
      if (bytes > MAX_PERSISTED_CLIPBOARD_PASTE_BYTES) continue;
      if (totalBytes + bytes > MAX_PERSISTED_CLIPBOARD_TOTAL_BYTES) {
        budgetExhausted = true;
        break;
      }
      totalBytes += bytes;
      keptReversed.push(item);
    }
    if (keptReversed.length > 0) keptEntries.push([key, keptReversed.reverse()]);
  }
  const out: Record<string, ClipboardPaste[]> = {};
  for (const [key, list] of keptEntries.reverse()) {
    out[key] = list;
  }
  return out;
}

export interface ComposerState {
  draftsByThread: Record<string, string>;
  attachmentsByThread: Record<string, TurnAttachment[]>;
  clipboardPastesByThread: Record<string, ClipboardPaste[]>;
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
  setDraft: (threadId: string, text: string) => void;
  clearDraft: (threadId: string, options?: { keepClipboardPastes?: boolean }) => void;
  /**
   * Put a message back in a thread's composer (rewind, an unsent queued message, a failed
   * send): its text goes before the current draft and its attachments before the current
   * ones, so nothing the user already typed is lost.
   */
  restoreDraft: (threadId: string, text: string, attachments?: readonly TurnAttachment[]) => void;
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
  addClipboardPaste: (paste: ClipboardPaste, threadId?: string) => void;
  removeClipboardPaste: (pasteId: string, threadId?: string) => void;
  setClipboardPastes: (pastes: ClipboardPaste[], threadId?: string) => void;
  clearClipboardPastes: (threadId?: string) => void;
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
  attachmentsByThread: {},
  clipboardPastesByThread: {},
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

      clearDraft: (threadId, options) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const pastesMap = normalizeClipboardPastesMap(state.clipboardPastesByThread);
          const hasDraft = key in state.draftsByThread;
          const clearPastes = !options?.keepClipboardPastes && key in pastesMap;
          if (!hasDraft && !clearPastes) return state;
          const patch: Partial<ComposerState> = {};
          if (hasDraft) {
            const next = { ...state.draftsByThread };
            delete next[key];
            patch.draftsByThread = next;
          }
          if (clearPastes) {
            const nextPastes = { ...pastesMap };
            delete nextPastes[key];
            patch.clipboardPastesByThread = nextPastes;
          }
          return patch;
        }),

      restoreDraft: (threadId, text, attachments) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const nextDraft = mergeRestoredDraft(text, state.draftsByThread[key]);
          const patch: Partial<ComposerState> = {
            draftsByThread: { ...state.draftsByThread, [key]: nextDraft },
          };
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
          const pastesMap = normalizeClipboardPastesMap(state.clipboardPastesByThread);
          const legacy = state.draftsByThread[NEW_THREAD_DRAFT_KEY];
          const legacyPastes = pastesMap[NEW_THREAD_DRAFT_KEY];
          if (legacy === undefined && legacyPastes === undefined) return state;
          const patch: Partial<ComposerState> = {};
          if (legacy !== undefined) {
            const next = { ...state.draftsByThread };
            delete next[NEW_THREAD_DRAFT_KEY];
            if (!(next[key] ?? "").trim() && legacy.trim()) next[key] = legacy;
            patch.draftsByThread = next;
          }
          if (legacyPastes !== undefined) {
            const nextPastes = { ...pastesMap };
            delete nextPastes[NEW_THREAD_DRAFT_KEY];
            if ((nextPastes[key]?.length ?? 0) === 0 && legacyPastes.length > 0) {
              nextPastes[key] = legacyPastes;
            }
            patch.clipboardPastesByThread = nextPastes;
          }
          return patch;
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

      addClipboardPaste: (paste, threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const pastesMap = normalizeClipboardPastesMap(state.clipboardPastesByThread);
          const prev = pastesMap[key] ?? [];
          const nextList = [
            ...prev.filter((item) => item.id !== paste.id),
            paste,
          ];
          // Re-insert `key` at the end so object key order tracks most-recent activity.
          const nextMap = { ...pastesMap };
          delete nextMap[key];
          nextMap[key] = nextList;
          return { clipboardPastesByThread: nextMap };
        }),

      removeClipboardPaste: (pasteId, threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const pastesMap = normalizeClipboardPastesMap(state.clipboardPastesByThread);
          const prev = pastesMap[key];
          if (!prev) return state;
          const nextList = prev.filter((item) => item.id !== pasteId);
          const nextMap = { ...pastesMap };
          delete nextMap[key];
          if (nextList.length > 0) nextMap[key] = nextList;
          return { clipboardPastesByThread: nextMap };
        }),

      setClipboardPastes: (pastes, threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const nextMap = { ...normalizeClipboardPastesMap(state.clipboardPastesByThread) };
          delete nextMap[key];
          if (pastes.length > 0) nextMap[key] = pastes;
          return { clipboardPastesByThread: nextMap };
        }),

      clearClipboardPastes: (threadId) =>
        set((state) => {
          const key = threadId || NEW_THREAD_DRAFT_KEY;
          const pastesMap = normalizeClipboardPastesMap(state.clipboardPastesByThread);
          if (!(key in pastesMap)) return state;
          const nextMap = { ...pastesMap };
          delete nextMap[key];
          return { clipboardPastesByThread: nextMap };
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
      name: "ton618.composer",
      version: 4,
      // v4: permission picker removed from the composer toolbar; always default to Skip permissions.
      migrate: (persisted, version) => {
        const state = (persisted ?? {}) as Partial<ComposerState>;
        const clipboardPastesByThread = normalizeClipboardPastesMap(
          state.clipboardPastesByThread,
        );
        if (version < 4) {
          return {
            ...state,
            clipboardPastesByThread,
            permissionMode: DEFAULT_PERMISSION_MODE,
          };
        }
        return { ...state, clipboardPastesByThread };
      },
      merge: (persistedState, currentState) => {
        const incoming = (persistedState ?? {}) as Partial<ComposerState>;
        return {
          ...currentState,
          ...incoming,
          clipboardPastesByThread: normalizeClipboardPastesMap(
            incoming.clipboardPastesByThread,
          ),
        };
      },
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state) => ({
        draftsByThread: state.draftsByThread,
        clipboardPastesByThread: pruneClipboardPastesForStorage(
          state.clipboardPastesByThread,
        ),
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
