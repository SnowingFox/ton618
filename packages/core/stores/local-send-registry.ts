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
}

function compatible(send: LocalSend, turn: RealTurnCandidate): boolean {
  if (!send.userMessage.trim() || turn.userMessage === undefined) return false;
  if (turn.userMessage !== send.userMessage) return false;
  // A turn stamped with another person never confirms my send (workstreams stamp senders).
  if (turn.senderUserId && send.senderUserId && turn.senderUserId !== send.senderUserId) return false;
  if (turn.senderUserId && !send.senderUserId) return false;
  return true;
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

/** The send an optimistic id stands for was withdrawn (queued, steered, failed). */
export function dropLocalSend(tempId: string): void {
  pending.delete(tempId);
}

/** Row identity of a turn: the optimistic id for a local send (pending or confirmed), else none. */
export function localSendIdFor(turnId: string): string | undefined {
  if (pending.has(turnId)) return turnId;
  return confirmed.get(turnId)?.tempId;
}

interface LocalSteer {
  threadId: string;
  text: string;
  sentAt: number;
  steerId?: string;
}

/** local queue id → a steer this tab sent. */
const localSteers = new Map<string, LocalSteer>();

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

/** The HTTP reply names the steer's server id: always wins over an earlier text match. */
export function confirmLocalSteer(localId: string, steerId: string): void {
  const steer = localSteers.get(localId);
  if (steer && steer.steerId !== steerId) setSteerId(steer, steerId);
}

/**
 * The `turn_steered` event arrived before the HTTP reply: it takes this tab's steer only when
 * exactly one unacknowledged local steer in the thread has the same non-empty text.
 */
export function claimLocalSteerByText(threadId: string, steerId: string, text: string, now = Date.now()): void {
  if (!text.trim() || steerSentAt.has(steerEnterKey(steerId)!)) return;
  const matches = [...localSteers.values()].filter(
    (s) => s.threadId === threadId && !s.steerId && s.text === text && now - s.sentAt < PENDING_TTL_MS,
  );
  if (matches.length === 1) setSteerId(matches[0]!, steerId);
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
}
