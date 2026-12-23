/**
 * Sends made in this tab (TON-335): which optimistic turn became which real turn, and which
 * steers this tab just sent, kept only in memory. Nothing here is stored on a turn, persisted
 * to a disk snapshot or shared across tabs, so a reload, another tab or a restored snapshot
 * never sees a "fresh" send.
 *
 * - `registerLocalSend` records an optimistic turn when it is added (the moment of sending).
 * - `confirmLocalSend` maps it to its real turn when the HTTP reply names the pair, but only
 *   while its optimistic row is still on screen and the real turn has not rendered on its own.
 * - `claimLocalSendByMatch` lets a `turn_started` or detail refetch that arrives first take a
 *   pending send only on a unique match on both sides: exactly one of this tab's sends pending
 *   on screen, exactly one new real turn compatible with it, from this user, with the same
 *   (non-empty) text. Anything else transfers nothing; the HTTP pair can still link it later.
 * - `localSendIdFor(turnId)` is a turn's row identity (its optimistic id), none for history.
 * - `registerLocalSteer` / `confirmLocalSteer` / `claimLocalSteerByText` do the same for steers:
 *   queued here, linked to their server steerId by the HTTP reply or a unique text match.
 * - `sendAgeMs(id)` tells how long ago this tab sent an optimistic turn or a steer.
 *
 * Row keys that are on screen never change because of bookkeeping limits: a mounted row reads
 * its key once (see the transcript), so evicting an old mapping here cannot remount it.
 */

interface LocalSend {
  threadId: string;
  tempId: string;
  userMessage: string;
  senderUserId?: string;
  sentAt: number;
}

/** How long an unconfirmed send may be claimed by a real turn. */
const PENDING_TTL_MS = 60_000;
/** Confirmed sends kept for row identity of rows that mount later (oldest dropped first). */
const MAX_CONFIRMED = 500;
/** Steers kept for their entrance timing (oldest dropped first). */
const MAX_STEERS = 200;

const pending = new Map<string, LocalSend>();
/** real turn id → the send it confirms. */
const confirmed = new Map<string, LocalSend>();
/** optimistic id → send time (confirmed sends), for the entrance. */
const sentAt = new Map<string, number>();
/** steer key (local queue id, server steerId) → send time. */
const steerSentAt = new Map<string, number>();
/** temporary id → submission time of a send whose placeholder another turn replaced. */
const parked = new Map<string, number>();
/** An age past every entrance window: a steer with no known submission time stays settled. */
const SETTLED_AGE_MS = 60_000;

interface LocalSteer {
  threadId: string;
  text: string;
  sentAt: number;
  steerId?: string;
}

/** local queue id → a steer this tab sent. */
const localSteers = new Map<string, LocalSteer>();

function prunePending(now: number): void {
  for (const [id, send] of pending) if (now - send.sentAt > PENDING_TTL_MS) pending.delete(id);
}

function capMap<K, V>(map: Map<K, V>, max: number): void {
  while (map.size > max) map.delete(map.keys().next().value as K);
}

function link(realTurnId: string, send: LocalSend): void {
  for (const [real, s] of confirmed) if (s.tempId === send.tempId && real !== realTurnId) confirmed.delete(real);
  confirmed.delete(realTurnId);
  confirmed.set(realTurnId, send);
  sentAt.set(send.tempId, send.sentAt);
  capMap(confirmed, MAX_CONFIRMED);
  capMap(sentAt, MAX_CONFIRMED);
}

export function registerLocalSend(
  threadId: string,
  tempId: string,
  userMessage: string,
  senderUserId?: string,
  now = Date.now(),
): void {
  prunePending(now);
  pending.set(tempId, { threadId, tempId, userMessage, senderUserId, sentAt: now });
}

/** The HTTP reply names the pair. Links them unless the real turn already rendered on its own. */
export function confirmLocalSend(tempId: string, realTurnId: string, optimisticOnScreen: boolean, realOnScreen: boolean): void {
  const send = pending.get(tempId);
  pending.delete(tempId);
  if (!send || confirmed.get(realTurnId)?.tempId === tempId) return;
  if (!optimisticOnScreen || (realOnScreen && !confirmed.has(realTurnId))) return;
  link(realTurnId, send);
}

/** A real turn that might confirm one of this tab's sends. */
export interface RealTurnCandidate {
  id: string;
  userMessage?: string;
  senderUserId?: string;
  /** Set when an agent, integration, timer or automation sent it (never a person's send). */
  source?: unknown;
}

function compatible(send: LocalSend, turn: RealTurnCandidate): boolean {
  if (!send.userMessage.trim() || turn.userMessage === undefined) return false;
  if (turn.userMessage !== send.userMessage) return false;
  // A crew update, wake-up, timer, automation or connector message is never my send.
  if (turn.source) return false;
  // Positive sender agreement only: both sides must name the same person. A missing stamp on
  // either side (an unknown viewer, a former member, a system turn) or another person never
  // matches; the explicit HTTP pair still links those sends.
  return Boolean(send.senderUserId) && turn.senderUserId === send.senderUserId;
}

/**
 * Real turns arrived before the HTTP reply (a `turn_started`, a detail refetch). A pending send
 * is linked only when exactly one of this tab's sends is pending on screen in the thread and
 * exactly one of the new real turns is compatible with it (same non-empty text, same sender).
 * Text-less events, attachment-only sends and any second candidate on either side link nothing.
 */
export function claimLocalSendByMatch(
  threadId: string,
  realTurns: readonly RealTurnCandidate[],
  onScreen: readonly string[],
  now = Date.now(),
): void {
  prunePending(now);
  const shown = new Set(onScreen);
  const sends = [...pending.values()].filter((p) => p.threadId === threadId && shown.has(p.tempId));
  if (sends.length !== 1) return;
  const send = sends[0]!;
  const fresh = realTurns.filter((t) => !confirmed.has(t.id));
  const matches = fresh.filter((t) => compatible(send, t));
  if (matches.length !== 1) return;
  pending.delete(send.tempId);
  link(matches[0]!.id, send);
}

/** queued message id → the optimistic id of the send it is (TON-433). */
const queuedSends = new Map<string, string>();

/**
 * The server queued a send of this tab: the waiting message keeps the row the send already has, and
 * the time it was sent, so an entrance that still plays goes on.
 */
export function linkQueuedSend(tempId: string, queuedId: string): void {
  queuedSends.set(queuedId, tempId);
  capMap(queuedSends, MAX_STEERS);
  const send = pending.get(tempId);
  if (send) sentAt.set(tempId, send.sentAt);
  capMap(sentAt, MAX_CONFIRMED);
}

/** Row identity of a waiting message: the optimistic id of this tab's send, else none. */
export function queuedSendIdFor(queuedId: string): string | undefined {
  return queuedSends.get(queuedId);
}

/** The send an optimistic id stands for was withdrawn (queued, failed, or turned into a steer). */
export function dropLocalSend(tempId: string): void {
  pending.delete(tempId);
}

/**
 * Another turn started while this send was pending, so its placeholder goes away. The server
 * will likely turn the send into a steer of that turn. Its submission time stays keyed by its
 * temporary id (for the HTTP receipt, whatever its text), and a send with text also becomes a
 * candidate for an event-first steer text match. Settled by `settleParkedSend`.
 */
export function parkLocalSendAsSteer(tempId: string): void {
  const send = pending.get(tempId);
  pending.delete(tempId);
  if (!send) return;
  parked.set(tempId, send.sentAt);
  capMap(parked, MAX_STEERS);
  if (!send.userMessage.trim()) return;
  const localId = `send:${tempId}`;
  if (!localSteers.has(localId)) localSteers.set(localId, { threadId: send.threadId, text: send.userMessage.trim(), sentAt: send.sentAt });
  capMap(localSteers, MAX_STEERS);
}

/**
 * The send behind a temporary id resolved without becoming a steer (it failed, was queued, or
 * became its own turn): forget its parked time and any unacknowledged steer candidate, so a
 * retry of the same text is not ambiguous with it. A steer it already became is kept.
 */
export function settleParkedSend(tempId: string): void {
  parked.delete(tempId);
  const localId = `send:${tempId}`;
  if (!localSteers.get(localId)?.steerId) localSteers.delete(localId);
}

/**
 * Settle a send unless something already turned it into a steer (the view's 409 fallback did, if
 * it was still mounted). Safe to call late: a converted send is left alone.
 */
export function settleUnconvertedSend(tempId: string): void {
  if (!parked.has(tempId) && !pending.has(tempId)) return;
  pending.delete(tempId);
  settleParkedSend(tempId);
}

/** Row identity of a turn: the optimistic id for a local send (pending or confirmed), else none. */
export function localSendIdFor(turnId: string): string | undefined {
  if (pending.has(turnId)) return turnId;
  return confirmed.get(turnId)?.tempId;
}


/** The entrance key of an acknowledged steer (its server steerId). */
export function steerEnterKey(steerId: string | undefined): string | undefined {
  return steerId ? `steer:${steerId}` : undefined;
}

function setSteerId(steer: LocalSteer, steerId: string): void {
  if (steer.steerId) steerSentAt.delete(steerEnterKey(steer.steerId)!);
  steer.steerId = steerId;
  steerSentAt.set(steerEnterKey(steerId)!, steer.sentAt);
  capMap(steerSentAt, MAX_STEERS);
}

/** A steer this tab just sent (the moment it is queued), by its local queue id. */
export function registerLocalSteer(threadId: string, localId: string, text: string, now = Date.now()): void {
  localSteers.set(localId, { threadId, text, sentAt: now });
  capMap(localSteers, MAX_STEERS);
}

/**
 * A /turns send the server turned into a steer: the steer keeps the send's original submission
 * time (its optimistic id), so it never gets a second entrance window after the first one ended.
 * Returns the local steer id to queue it under.
 */
export function convertLocalSendToSteer(threadId: string, tempId: string, text: string, steerId?: string, now = Date.now()): string {
  // The original submission time; if it is unknown the steer stays settled (no fresh window).
  const at =
    pending.get(tempId)?.sentAt ?? parked.get(tempId) ?? sentAt.get(tempId) ?? localSteers.get(`send:${tempId}`)?.sentAt ?? now - SETTLED_AGE_MS;
  pending.delete(tempId);
  parked.delete(tempId);
  const localId = `send:${tempId}`;
  const steer: LocalSteer = localSteers.get(localId) ?? { threadId, text, sentAt: at };
  localSteers.set(localId, steer);
  capMap(localSteers, MAX_STEERS);
  if (steerId && steer.steerId !== steerId) setSteerId(steer, steerId);
  return localId;
}

/**
 * A local steer that never reached the server (its request failed): forget it, unless it already
 * has a server id (then the message exists and keeps its timing).
 */
export function releaseLocalSteer(localId: string): void {
  if (!localSteers.get(localId)?.steerId) localSteers.delete(localId);
}

/** The HTTP reply names the steer's server id: always wins over an earlier text match. */
export function confirmLocalSteer(localId: string, steerId: string): void {
  const steer = localSteers.get(localId);
  if (steer && steer.steerId !== steerId) setSteerId(steer, steerId);
}

/**
 * The `turn_steered` event arrived before the HTTP reply: it takes this tab's steer only when
 * exactly one unacknowledged local message in the thread has the same non-empty text: a queued
 * steer, or a /turns send still waiting for its reply (the server may turn it into a steer). The
 * entrance keeps the original submission time either way.
 */
export function claimLocalSteerByText(threadId: string, steerId: string, text: string, now = Date.now()): void {
  if (!text.trim() || steerSentAt.has(steerEnterKey(steerId)!)) return;
  const steers = [...localSteers.values()].filter(
    (s) => s.threadId === threadId && !s.steerId && s.text === text && now - s.sentAt < PENDING_TTL_MS,
  );
  const sends = [...pending.values()].filter(
    (p) => p.threadId === threadId && p.userMessage.trim() === text && now - p.sentAt < PENDING_TTL_MS,
  );
  if (steers.length + sends.length !== 1) return;
  if (steers[0]) {
    setSteerId(steers[0], steerId);
    return;
  }
  const send = sends[0]!;
  const steer: LocalSteer = { threadId, text, sentAt: send.sentAt };
  localSteers.set(`send:${send.tempId}`, steer);
  capMap(localSteers, MAX_STEERS);
  setSteerId(steer, steerId);
}

/** Milliseconds since this tab sent `id` (an optimistic turn id or a steer entrance key). */
export function sendAgeMs(id: string, now = Date.now()): number | undefined {
  const at = pending.get(id)?.sentAt ?? sentAt.get(id) ?? steerSentAt.get(id);
  return at === undefined ? undefined : now - at;
}

/** Test hook: forget every local send and steer. */
export function resetLocalSends(): void {
  pending.clear();
  confirmed.clear();
  sentAt.clear();
  steerSentAt.clear();
  localSteers.clear();
  parked.clear();
  queuedSends.clear();
}
