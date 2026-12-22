import { getCoreStorageAdapter, registerClientStateResetListener } from "@ton618/core";
import { questionFlowStore, type QuestionDraft } from "./question-model";

/**
 * Half-written answers of the captain chats (TON-387): one storage key per ask, written only when the
 * person at this tab changes that question. A tab that merely receives new questions writes nothing.
 * Signing out removes them all (session-isolation.ts).
 */
export const REQUEST_DRAFT_PREFIX = "needs-you:";
const FORGOTTEN_MS = 24 * 60 * 60 * 1000;

interface StoredDraft extends QuestionDraft {
  captainId: string;
  at: number;
}

const hasContent = (d: QuestionDraft) => d.selected.length > 0 || d.otherText.trim() !== "" || Boolean(d.skipped);

function read(key: string): StoredDraft | null {
  try {
    const d = JSON.parse(getCoreStorageAdapter().getItem(key) ?? "null") as Partial<StoredDraft> | null;
    if (!d || typeof d !== "object") return null;
    return {
      captainId: String(d.captainId),
      at: Number(d.at) || 0,
      selected: Array.isArray(d.selected) ? d.selected.filter((s): s is string => typeof s === "string") : [],
      otherOpen: d.otherOpen === true,
      otherText: typeof d.otherText === "string" ? d.otherText : "",
      ...(d.skipped === true ? { skipped: true } : {}),
    };
  } catch {
    return null;
  }
}

export function readRequestDraft(askId: string): QuestionDraft | null {
  const stored = read(REQUEST_DRAFT_PREFIX + askId);
  if (!stored) return null;
  const { captainId: _captain, at: _at, ...draft } = stored;
  return hasContent(draft) ? draft : null;
}

/** The person changed this question. Only clearing what they had here removes the stored text. */
export function saveRequestDraft(captainId: string, askId: string, draft: QuestionDraft, before: QuestionDraft): void {
  if (hasContent(draft)) {
    const { held: _held, ...rest } = draft;
    getCoreStorageAdapter().setItem(REQUEST_DRAFT_PREFIX + askId, JSON.stringify({ ...rest, captainId, at: Date.now() } satisfies StoredDraft));
  } else if (hasContent(before)) {
    dropRequestDraft(askId);
  }
}

export function dropRequestDraft(askId: string): void {
  getCoreStorageAdapter().removeItem(REQUEST_DRAFT_PREFIX + askId);
}

/** Drafts of this captain's asks that closed while no tab was looking. Fresh ones may be another tab's. */
export function dropForgottenDrafts(captainId: string, openAskIds: ReadonlySet<string>): void {
  for (const key of getCoreStorageAdapter().keys()) {
    if (!key.startsWith(REQUEST_DRAFT_PREFIX) || openAskIds.has(key.slice(REQUEST_DRAFT_PREFIX.length))) continue;
    const draft = read(key);
    if (draft?.captainId === captainId && draft.at < Date.now() - FORGOTTEN_MS) getCoreStorageAdapter().removeItem(key);
  }
}

registerClientStateResetListener((scope) => {
  if (scope === "auth") questionFlowStore.clearAll();
});
