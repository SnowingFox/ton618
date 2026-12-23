import { isOptimisticTurnId, queuedSendIdFor, type QueuedMessage, type TurnAttachment, type TurnRecord } from "@ton618/core";
import type { RowOrigin } from "@ton618/ui";
import { peopleQueue } from "../workstreams/workstream-model";
import { leavesOnceStarted } from "./crew-update-visibility";

/**
 * Messages that wait for their turn stand at the end of the transcript as the message they will be
 * (TON-433): each is a turn that exists only here, drawn by the same components as a sent one. When its
 * turn starts, that turn takes over the row, so nothing moves and no message shows twice.
 *
 * The queue and the turns come over two sockets, in any order. A turn takes the messages it is made of
 * as soon as it shows, also while the queue still lists them; a message that left the queue before its
 * turn shows stays for a moment (`HOLD_MS`).
 */

/** How long a message that left the queue waits for its turn to show. */
export const HOLD_MS = 1000;
/** Turns remembered with the messages they took: enough for what starts while a page is open. */
const MAX_TAKEN = 200;
/** A waiting message starts one of the newest turns. */
const NEWEST_TURNS = 20;

export interface WaitingEntry {
  queued: QueuedMessage;
  /** React key of the row. The turn made of this message keeps it. */
  key: string;
  origin: RowOrigin;
  /** The last turn on screen when the message came: its own turn comes later. */
  after?: string;
  /** It left the queue, and no turn shows yet that took it. */
  missing?: boolean;
  /** Sent on from here after a cut: its turn may show before the queue says so. */
  released?: boolean;
  /** It fades out: withdrawn, or its turn started and the chat doesn't keep it. */
  leaving?: boolean;
  /** The turn it started. It fades out where it stands, above that turn. */
  startedTurn?: string;
}

export interface TakenRun {
  /** The row the turn keeps. None when its message fades out instead. */
  key?: string;
  /** The rows of the other messages in the turn, which are gone now. */
  joined: readonly string[];
  attachments?: TurnAttachment[];
}

export interface WaitingState {
  entries: readonly WaitingEntry[];
  /** Turn id → the messages it took. */
  taken: ReadonlyMap<string, TakenRun>;
  /** Messages that started or were withdrawn here. An older answer of the server may still list them. */
  done: ReadonlySet<string>;
  /** The transcript has settled, so what comes now is new to the viewer. */
  live: boolean;
}

export const NOTHING_WAITS: WaitingState = { entries: [], taken: new Map(), done: new Set(), live: false };

/** The id of the turn a waiting message is drawn as. It isn't on the server, like a send that has no answer yet. */
export function waitingTurnId(queuedId: string): string {
  return `optimistic-queued-${queuedId}`;
}

/** An uploaded image comes without its address, which a sent turn gets from the server. */
function shownAttachments(queued: QueuedMessage): TurnAttachment[] | undefined {
  return queued.attachments?.map((a) =>
    a.kind === "image" && !a.dataUrl && a.blobId
      ? { ...a, dataUrl: `/api/threads/${encodeURIComponent(queued.threadId)}/attachments/${encodeURIComponent(a.id)}` }
      : a,
  );
}

const drawnAs = new WeakMap<QueuedMessage, TurnRecord>();

/** The turn a waiting message will be. The same object for the same message, so its row doesn't render again. */
export function waitingTurn(queued: QueuedMessage): TurnRecord {
  let turn = drawnAs.get(queued);
  if (!turn) {
    turn = {
      id: waitingTurnId(queued.id),
      threadId: queued.threadId,
      userMessage: queued.message,
      attachments: shownAttachments(queued),
      source: queued.source,
      intent: queued.intent,
      replyTo: queued.replyTo,
      senderUserId: queued.senderUserId || undefined,
      harness: "claude-code",
      modelKey: "",
      routeId: "",
      status: "completed", // nothing runs in it yet
      startedAt: queued.createdAt,
    };
    drawnAs.set(queued, turn);
  }
  return turn;
}

type Sent = Pick<QueuedMessage, "source"> & { senderUserId?: string };

/** Written by the same person or agent. A turn outside a chat doesn't say which person. */
function sameSender(a: Sent, b: Sent): boolean {
  return (
    (!a.senderUserId || !b.senderUserId || a.senderUserId === b.senderUserId) &&
    (a.source?.kind ?? "") === (b.source?.kind ?? "") &&
    (a.source?.via ?? "") === (b.source?.via ?? "") &&
    (a.source?.conversationId ?? "") === (b.source?.conversationId ?? "") &&
    (a.source?.threadId ?? "") === (b.source?.threadId ?? "")
  );
}

/** The turn came after the message: later in the list, or by the server's clock. */
function cameAfter(turn: TurnRecord, turns: readonly TurnRecord[], entry: WaitingEntry): boolean {
  if (Date.parse(turn.startedAt) >= Date.parse(entry.queued.createdAt)) return true;
  const last = turns.findIndex((t) => t.id === entry.after);
  return last >= 0 && turns.indexOf(turn) > last;
}

/**
 * The messages `turn` is made of. The server puts one sender's messages in a row into one turn, with an
 * empty line between them, so the text says which ones they are.
 */
export function messagesOfTurn(turn: TurnRecord, turns: readonly TurnRecord[], entries: readonly WaitingEntry[]): WaitingEntry[] {
  // One that could not start, or waits behind a cut run, starts only when a person sends it.
  const startable = entries.filter((e) => !e.leaving && !e.queued.startError && (!e.queued.afterCut || e.released || e.missing));
  for (let from = 0; from < startable.length; from += 1) {
    const head = startable[from]!;
    if (!sameSender(head.queued, turn) || !cameAfter(turn, turns, head)) continue;
    let text = "";
    for (let to = from; to < startable.length; to += 1) {
      const { queued } = startable[to]!;
      if (!sameSender(queued, head.queued)) break;
      if (queued.message.trim()) text = text ? `${text}\n\n${queued.message}` : queued.message;
      if (text === turn.userMessage) {
        // Messages with only attachments add no text.
        while (startable[to + 1] && !startable[to + 1]!.queued.message.trim() && sameSender(startable[to + 1]!.queued, head.queued)) to += 1;
        return startable.slice(from, to + 1);
      }
      if (text.length >= turn.userMessage.length) break;
    }
  }
  return [];
}

export interface WaitingInput {
  queue: readonly QueuedMessage[] | undefined;
  turns: readonly TurnRecord[];
  /** The thread is drawn as a chat. */
  inChat: boolean;
  /** The transcript has settled at its end. */
  settled: boolean;
}

/** The waiting messages on screen after the queue or the turns changed. Returns `prev` when nothing did. */
export function nextWaiting(prev: WaitingState, { queue, turns, inChat, settled }: WaitingInput): WaitingState {
  const listed = queue?.length ? peopleQueue(queue).filter((q) => !prev.done.has(q.id)) : [];
  if (listed.length === 0 && prev.entries.length === 0) return prev.live === settled ? prev : { ...prev, live: settled };

  const inQueue = new Map(listed.map((q) => [q.id, q]));
  let entries: WaitingEntry[] = prev.entries.map((entry) => {
    if (entry.leaving) return entry;
    const queued = inQueue.get(entry.queued.id);
    if (!queued) return entry.missing ? entry : { ...entry, missing: true };
    return queued === entry.queued && !entry.missing ? entry : { ...entry, queued, missing: undefined };
  });
  const known = new Set(entries.filter((e) => !e.leaving).map((e) => e.queued.id));
  // A send of this tab shows already; its row becomes the waiting message once the server has answered.
  const sending = turns.filter((t) => isOptimisticTurnId(t.id));
  const isSending = (q: QueuedMessage) => !q.source && sending.some((t) => t.userMessage === q.message && sameSender(t, q));
  const added = listed.filter((q) => !known.has(q.id) && !isSending(q));
  const origin: RowOrigin = prev.live && settled && added.length === 1 ? "arrived" : "history";
  if (added.length > 0) {
    const back = new Set(added.map((q) => q.id));
    entries = [
      ...entries.filter((e) => !back.has(e.queued.id)),
      ...added.map((queued) => ({ queued, key: queuedSendIdFor(queued.id) ?? waitingTurnId(queued.id), origin, after: turns.findLast((t) => !isOptimisticTurnId(t.id))?.id })),
    ];
  }

  let taken = prev.taken;
  let done = prev.done;
  for (const turn of entries.length > 0 ? turns.slice(-NEWEST_TURNS) : []) {
    if (taken.has(turn.id) || isOptimisticTurnId(turn.id)) continue;
    const run = messagesOfTurn(turn, turns, entries);
    const head = run[0];
    if (!head) continue;
    done = new Set([...done, ...run.map((e) => e.queued.id)]);
    if (inChat && run.every(({ queued: q }) => leavesOnceStarted(q.source, q.message, q.attachments))) {
      entries = entries.map((e) => (run.includes(e) ? { ...e, leaving: true, startedTurn: turn.id } : e));
      // Remembered, or a second message with the same words would go with it.
      taken = new Map([...taken].slice(1 - MAX_TAKEN)).set(turn.id, { joined: [] });
      continue;
    }
    const attachments = run.flatMap((e) => waitingTurn(e.queued).attachments ?? []);
    const next = new Map([...taken].slice(1 - MAX_TAKEN));
    next.set(turn.id, {
      key: head.key,
      joined: run.slice(1).map((e) => waitingTurnId(e.queued.id)),
      attachments: attachments.length > 0 ? attachments : undefined,
    });
    taken = next;
    entries = entries.filter((e) => !run.includes(e));
  }

  const same = entries.length === prev.entries.length && entries.every((e, i) => e === prev.entries[i]);
  if (same && taken === prev.taken && done === prev.done && prev.live === settled) return prev;
  return { entries: same ? prev.entries : entries, taken, done, live: settled };
}

/** Messages that fade out now. `withdrawn`: by this person, so the queue may go on listing them for a moment. */
export function leaveWaiting(prev: WaitingState, ids: readonly string[], withdrawn: boolean): WaitingState {
  return {
    ...prev,
    entries: prev.entries.map((e) => (ids.includes(e.queued.id) && (withdrawn || e.missing) ? { ...e, leaving: true } : e)),
    done: withdrawn ? new Set([...prev.done, ...ids]) : prev.done,
  };
}

/** A person sent on what waited behind `cutTurnId`. */
export function releaseWaiting(prev: WaitingState, cutTurnId: string): WaitingState {
  return { ...prev, entries: prev.entries.map((e) => (e.queued.afterCut === cutTurnId ? { ...e, released: true } : e)) };
}

/** The server didn't withdraw it: it waits on. */
export function keepWaiting(prev: WaitingState, id: string): WaitingState {
  return { ...prev, done: new Set([...prev.done].filter((x) => x !== id)) };
}

/** A message has faded out. */
export function goneWaiting(prev: WaitingState, id: string): WaitingState {
  return { ...prev, entries: prev.entries.filter((e) => !(e.leaving && e.queued.id === id)) };
}
