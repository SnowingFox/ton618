/**
 * Sends made in this tab (TON-335): which optimistic turn became which real turn, kept only in
 * memory. Nothing here is stored on a turn, persisted to a disk snapshot or shared across tabs,
 * so a reload, another tab or a restored snapshot never sees a "fresh" send.
 *
 * - `registerLocalSend` records an optimistic turn when it is added (the moment of sending).
 * - `confirmLocalSend` maps it to its real turn when the HTTP reply names the pair, but only
 *   while its optimistic row is still on screen and the real turn has not rendered on its own.
 * - `claimLocalSendByMatch` lets a `turn_started` or detail refetch that arrives first take a
 *   pending send only when it is the one and only pending send in the thread and its text
 *   matches. Otherwise nothing is transferred (no turn ever reuses another turn's row).
 * - `localSendIdFor(turnId)` is a turn's row identity (its optimistic id), none for history.
 * - `sendAgeMs(sendId)` tells how long ago this tab sent it, for the entrance animation.
 */

interface LocalSend {
  threadId: string;
  tempId: string;
  userMessage: string;
  sentAt: number;
}

/** How long an unconfirmed send may be claimed by a real turn. */
const PENDING_TTL_MS = 60_000;
/** Confirmed sends kept for row identity (oldest dropped first). */
const MAX_CONFIRMED = 500;

const pending = new Map<string, LocalSend>();
/** real turn id → the send it confirms. */
const confirmed = new Map<string, LocalSend>();

function prunePending(now: number): void {
  for (const [id, send] of pending) if (now - send.sentAt > PENDING_TTL_MS) pending.delete(id);
}

function link(realTurnId: string, send: LocalSend): void {
  for (const [real, s] of confirmed) if (s.tempId === send.tempId && real !== realTurnId) confirmed.delete(real);
  confirmed.delete(realTurnId);
  confirmed.set(realTurnId, send);
  while (confirmed.size > MAX_CONFIRMED) confirmed.delete(confirmed.keys().next().value!);
}

export function registerLocalSend(threadId: string, tempId: string, userMessage: string, now = Date.now()): void {
  prunePending(now);
  pending.set(tempId, { threadId, tempId, userMessage, sentAt: now });
}

/** The HTTP reply names the pair. Links them unless the real turn already rendered on its own. */
export function confirmLocalSend(tempId: string, realTurnId: string, optimisticOnScreen: boolean, realOnScreen: boolean): void {
  const send = pending.get(tempId);
  pending.delete(tempId);
  if (!send || confirmed.get(realTurnId)?.tempId === tempId) return;
  if (!optimisticOnScreen || (realOnScreen && !confirmed.has(realTurnId))) return;
  link(realTurnId, send);
}

/**
 * A real turn arrived before the HTTP reply (turn_started, detail refetch). It takes a pending
 * send only when exactly one of this tab's sends is still on screen in the thread (its
 * optimistic row, `onScreen`) and its text matches.
 */
export function claimLocalSendByMatch(
  threadId: string,
  realTurnId: string,
  userMessage: string | undefined,
  onScreen: readonly string[],
  now = Date.now(),
): void {
  if (confirmed.has(realTurnId)) return;
  prunePending(now);
  const shown = new Set(onScreen);
  const candidates = [...pending.values()].filter((p) => p.threadId === threadId && shown.has(p.tempId));
  if (candidates.length !== 1) return;
  const only = candidates[0]!;
  if (userMessage !== undefined && only.userMessage !== userMessage) return;
  pending.delete(only.tempId);
  link(realTurnId, only);
}

/** The send an optimistic id stands for was withdrawn (queued, steered, failed). */
export function dropLocalSend(tempId: string): void {
  pending.delete(tempId);
}

/** Row identity of a turn: the optimistic id for a local send (pending or confirmed), else none. */
export function localSendIdFor(turnId: string): string | undefined {
  if (pending.has(turnId)) return turnId;
  return confirmed.get(turnId)?.tempId;
}

/** Milliseconds since this tab sent `sendId` (an optimistic id), or undefined if it never did. */
export function sendAgeMs(sendId: string, now = Date.now()): number | undefined {
  const send = pending.get(sendId) ?? [...confirmed.values()].find((s) => s.tempId === sendId);
  return send ? now - send.sentAt : undefined;
}

/** Test hook: forget every local send. */
export function resetLocalSends(): void {
  pending.clear();
  confirmed.clear();
}
