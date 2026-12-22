import { getCoreStorageAdapter, registerClientStateResetListener } from "@ton618/core";
import { CAPTAIN_REQUESTS_BLOCK_PREFIX, captainRequestsBlockId } from "./captain-requests-model";
import { INITIAL_FLOW, questionFlowStore, type QuestionDraft } from "./question-model";

/**
 * Half-written answers of the captain chats (TON-387), one entry per captain and ask. A tab changes
 * only the entries its own user changed, so it never drops what another tab wrote.
 */
export const CAPTAIN_REQUEST_DRAFTS_KEY = "ton618.captain-request-drafts";
const MAX_DRAFTS = 500;

type Drafts = Readonly<Record<string, QuestionDraft>>;

const entryPrefix = (captainId: string) => `${captainId}|`;

function readAll(): Record<string, unknown> {
  try {
    const parsed: unknown = JSON.parse(getCoreStorageAdapter().getItem(CAPTAIN_REQUEST_DRAFTS_KEY) ?? "{}");
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};
  } catch {
    return {};
  }
}

function writeAll(all: Record<string, unknown>): void {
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
  const prefix = entryPrefix(captainId);
  const out: Record<string, QuestionDraft> = {};
  for (const [key, value] of Object.entries(readAll())) {
    const draft = key.startsWith(prefix) ? sanitize(value) : null;
    if (draft) out[key.slice(prefix.length)] = draft;
  }
  return out;
}

/** Store what differs between two states of this tab, on top of what is stored now. */
export function saveChangedDrafts(captainId: string, before: Drafts, after: Drafts): void {
  const changed = [...new Set([...Object.keys(before), ...Object.keys(after)])].filter((ask) => before[ask] !== after[ask]);
  if (changed.length === 0) return;
  const all = readAll();
  for (const ask of changed) {
    const key = entryPrefix(captainId) + ask;
    const draft = after[ask];
    // The one written last goes to the end, so the cap drops the one left alone the longest.
    delete all[key];
    if (draft && hasContent(draft)) all[key] = draft;
  }
  const keys = Object.keys(all);
  for (const key of keys.slice(0, Math.max(0, keys.length - MAX_DRAFTS))) delete all[key];
  writeAll(all);
}

/** What this tab read or wrote last, by tray. */
const saved = new Map<string, Drafts>();

/** The tray's state for a captain, with the drafts of an earlier visit when this tab has none yet. */
export function restoreRequestFlow(captainId: string): void {
  const id = captainRequestsBlockId(captainId);
  if (questionFlowStore.get(id) !== INITIAL_FLOW) return;
  const drafts = readRequestDrafts(captainId);
  saved.set(id, drafts);
  if (Object.keys(drafts).length > 0) questionFlowStore.set(id, { ...INITIAL_FLOW, drafts });
}

questionFlowStore.subscribe((id) => {
  if (!id.startsWith(CAPTAIN_REQUESTS_BLOCK_PREFIX)) return;
  const flow = questionFlowStore.get(id);
  if (flow === INITIAL_FLOW) {
    saved.delete(id); // cleared on sign-out; the reset below removes what is stored
    return;
  }
  const before = saved.get(id) ?? {};
  saved.set(id, flow.drafts);
  saveChangedDrafts(id.slice(CAPTAIN_REQUESTS_BLOCK_PREFIX.length), before, flow.drafts);
});

registerClientStateResetListener((scope) => {
  if (scope !== "auth") return;
  questionFlowStore.clearAll();
  writeAll({});
});
