import { getCoreStorageAdapter, registerClientStateResetListener } from "@ton618/core";
import { CAPTAIN_REQUESTS_BLOCK_PREFIX, captainRequestsBlockId } from "./captain-requests-model";
import { INITIAL_FLOW, questionFlowStore, type QuestionDraft } from "./question-model";

/** Half-written answers of the captain chats, by captain and question (TON-387). */
export const CAPTAIN_REQUEST_DRAFTS_KEY = "ton618.captain-request-drafts";
const MAX_CAPTAINS = 50;

type DraftsByCaptain = Record<string, Record<string, QuestionDraft>>;

function readAll(): DraftsByCaptain {
  try {
    const parsed: unknown = JSON.parse(getCoreStorageAdapter().getItem(CAPTAIN_REQUEST_DRAFTS_KEY) ?? "{}");
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? (parsed as DraftsByCaptain) : {};
  } catch {
    return {};
  }
}

function writeAll(all: DraftsByCaptain): void {
  try {
    const storage = getCoreStorageAdapter();
    if (Object.keys(all).length === 0) storage.removeItem(CAPTAIN_REQUEST_DRAFTS_KEY);
    else storage.setItem(CAPTAIN_REQUEST_DRAFTS_KEY, JSON.stringify(all));
  } catch {
    // Storage is full or off: the drafts still live in this tab.
  }
}

function sanitize(value: unknown): QuestionDraft | null {
  if (!value || typeof value !== "object") return null;
  const d = value as Partial<QuestionDraft>;
  const selected = Array.isArray(d.selected) ? d.selected.filter((s): s is string => typeof s === "string") : [];
  const draft: QuestionDraft = {
    selected,
    otherOpen: d.otherOpen === true,
    otherText: typeof d.otherText === "string" ? d.otherText : "",
    ...(d.skipped === true ? { skipped: true } : {}),
    ...(d.held === true ? { held: true } : {}),
  };
  return hasContent(draft) ? draft : null;
}

function hasContent(d: QuestionDraft): boolean {
  return d.selected.length > 0 || d.otherText.trim() !== "" || Boolean(d.skipped);
}

export function readRequestDrafts(captainId: string): Record<string, QuestionDraft> {
  const out: Record<string, QuestionDraft> = {};
  const stored: unknown = readAll()[captainId];
  if (!stored || typeof stored !== "object") return out;
  for (const [key, value] of Object.entries(stored)) {
    const draft = sanitize(value);
    if (draft) out[key] = draft;
  }
  return out;
}

export function writeRequestDrafts(captainId: string, drafts: Readonly<Record<string, QuestionDraft>>): void {
  const { [captainId]: _old, ...rest } = readAll();
  const kept = Object.entries(drafts).filter(([, d]) => hasContent(d));
  // The captain written last goes to the end, so the cap drops the one left alone the longest.
  const all: DraftsByCaptain = kept.length > 0 ? { ...rest, [captainId]: Object.fromEntries(kept) } : rest;
  const ids = Object.keys(all);
  for (const id of ids.slice(0, Math.max(0, ids.length - MAX_CAPTAINS))) delete all[id];
  writeAll(all);
}

/** The tray's state for a captain, with the drafts of an earlier visit when this tab has none yet. */
export function restoreRequestFlow(captainId: string): void {
  const id = captainRequestsBlockId(captainId);
  if (questionFlowStore.get(id) !== INITIAL_FLOW) return;
  const drafts = readRequestDrafts(captainId);
  if (Object.keys(drafts).length > 0) questionFlowStore.set(id, { ...INITIAL_FLOW, drafts });
}

questionFlowStore.subscribe((id) => {
  if (!id.startsWith(CAPTAIN_REQUESTS_BLOCK_PREFIX)) return;
  const flow = questionFlowStore.get(id);
  // A cleared flow (sign-out) has nothing to say; the reset below removes what is stored.
  if (flow !== INITIAL_FLOW) writeRequestDrafts(id.slice(CAPTAIN_REQUESTS_BLOCK_PREFIX.length), flow.drafts);
});

registerClientStateResetListener((scope) => {
  if (scope !== "auth") return;
  questionFlowStore.clearAll();
  try {
    getCoreStorageAdapter().removeItem(CAPTAIN_REQUEST_DRAFTS_KEY);
  } catch {
    // Storage unavailable; the open tab was already cleared.
  }
});
