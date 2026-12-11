/**
 * Pure `/btw` side-question model: which entries the activity pill counts and
 * which answers start expanded. No React; unit tested in `btw-model.test.ts`.
 */

export interface BtwEntry {
  id: string;
  question: string;
  answer?: string;
  model?: string;
  durationMs?: number;
  status: "pending" | "done" | "error";
  error?: string;
  createdAt: string;
}

/** How long an answer that landed while the panel was closed keeps the pill up. */
export const BTW_FRESH_ANSWER_MS = 2 * 60_000;

export interface BtwPillState {
  /** Questions still waiting for an answer. */
  pending: number;
  /** Answers (or failures) the user hasn't opened yet. */
  unseen: number;
  /** Show the `/btw` part of the activity pill at all. */
  visible: boolean;
}

/**
 * The `/btw` pill only matters while a question is pending or a new answer
 * hasn't been looked at. Answers the user has seen (or old ones loaded from
 * history) leave the pill alone; history stays in the activity panel.
 */
export function getBtwPillState(
  entries: readonly BtwEntry[],
  seenIds: ReadonlySet<string>,
  nowMs: number,
  freshMs: number = BTW_FRESH_ANSWER_MS,
): BtwPillState {
  let pending = 0;
  let unseen = 0;
  for (const entry of entries) {
    if (entry.status === "pending") {
      pending += 1;
      continue;
    }
    if (seenIds.has(entry.id)) continue;
    const ageMs = nowMs - Date.parse(entry.createdAt);
    // Failures stay until opened; answers only while fresh
    if (entry.status === "error" || (Number.isFinite(ageMs) && ageMs < freshMs)) {
      unseen += 1;
    }
  }
  return { pending, unseen, visible: pending + unseen > 0 };
}

/**
 * Whether a /btw entry shows its answer (pure; unit-tested). The newest question and any
 * question still being answered stay open; older ones fold to a single line. A tap on an
 * entry is stored in `toggled` and wins over the default.
 */
export function isBtwEntryExpanded(
  entry: BtwEntry,
  toggled: ReadonlyMap<string, boolean>,
  newestId: string | undefined,
): boolean {
  const explicit = toggled.get(entry.id);
  if (explicit !== undefined) return explicit;
  return entry.status === "pending" || entry.id === newestId;
}

// Questions asked from this browser session (local ids and the server ids they
// resolve to). Their answer opens once when it lands; see `isBtwEntryExpanded`.
const justAskedBtwIds = new Set<string>();

export function markBtwJustAsked(...ids: string[]): void {
  for (const id of ids) if (id) justAskedBtwIds.add(id);
}

/** Read and forget: the auto-expand happens once per question. */
export function consumeBtwJustAsked(id: string): boolean {
  return justAskedBtwIds.delete(id);
}

export function getBtwJustAskedIds(): ReadonlySet<string> {
  return justAskedBtwIds;
}
