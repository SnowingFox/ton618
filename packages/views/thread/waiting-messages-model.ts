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
  /** It left the queue with this change of it, and no turn shows yet that took it. */
  missing?: number;
  /** It has only files, and stands right behind the messages of a turn: the queue still has to say whether it was one of them. */
  behind?: { turnId: string; ids: readonly string[] };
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
  /** The messages it is made of, as far as the page can tell. */
  messages: readonly QueuedMessage[];
  /** The rows of the other messages in the turn, which are gone now. */
  joined: readonly string[];
  attachments?: TurnAttachment[];
}

export interface WaitingState {
  entries: readonly WaitingEntry[];
  /** Turn id → the messages it took. */
  taken: ReadonlyMap<string, TakenRun>;
  /** Messages that started or were withdrawn here. An older answer of the server may still list them. */
  done: ReadonlyMap<string, "started" | "withdrawn">;
  /** The queue as last seen, and how often it changed. */
  queue?: readonly QueuedMessage[];
  change: number;
  /** The transcript has settled, so what comes now is new to the viewer. */
  live: boolean;
}

export const NOTHING_WAITS: WaitingState = { entries: [], taken: new Map(), done: new Map(), change: 0, live: false };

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
      planMode: queued.planMode,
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

const isCommand = (q: QueuedMessage) => q.message.trimStart().startsWith("/");

/**
 * Whether the server may put `next` into the turn of `head` (db.QueuedRun). A command and a reply to another
 * message keep a turn of their own, and a plan never joins what was sent before it. Different settings do too,
 * but only the server knows those.
 */
function mayJoin(head: QueuedMessage, next: QueuedMessage): boolean {
  return (
    sameSender(head, next) &&
    !head.intent && !next.intent && !isCommand(head) && !isCommand(next) &&
    (!next.planMode || Boolean(head.planMode)) &&
    (head.replyTo?.turnId ?? "") === (next.replyTo?.turnId ?? "") &&
    (head.replyTo?.messageKey ?? "") === (next.replyTo?.messageKey ?? "")
  );
}

/** The turn came after the message: later in the list, or by the server's clock. */
function cameAfter(turn: TurnRecord, turns: readonly TurnRecord[], entry: WaitingEntry): boolean {
  if (Date.parse(turn.startedAt) >= Date.parse(entry.queued.createdAt)) return true;
  const last = turns.findIndex((t) => t.id === entry.after);
  return last >= 0 && turns.indexOf(turn) > last;
}

/** What can become a turn by itself. One that could not start, or waits behind a cut run, needs a person. */
function startable(entries: readonly WaitingEntry[]): WaitingEntry[] {
  return entries.filter((e) => !e.leaving && !e.queued.startError && (!e.queued.afterCut || e.released || e.missing !== undefined));
}

/**
 * The messages `turn` is made of. The server puts one sender's messages in a row into one turn, with an
 * empty line between them, so the text says which ones they are. It says nothing about messages with only
 * files behind the last text: `filesBehind`.
 */
export function messagesOfTurn(turn: TurnRecord, turns: readonly TurnRecord[], entries: readonly WaitingEntry[]): WaitingEntry[] {
  const next = startable(entries);
  for (let from = 0; from < next.length; from += 1) {
    const head = next[from]!;
    if (!sameSender(head.queued, turn) || !cameAfter(turn, turns, head)) continue;
    let text = "";
    for (let to = from; to < next.length; to += 1) {
      const { queued } = next[to]!;
      if (to > from && !mayJoin(head.queued, queued)) break;
      if (queued.message.trim()) text = text ? `${text}\n\n${queued.message}` : queued.message;
      if (text === turn.userMessage) return next.slice(from, to + 1);
      if (text.length >= turn.userMessage.length) break;
    }
  }
  return [];
}

/** Messages with only files right behind `run` that may be part of its turn. */
function filesBehind(run: readonly WaitingEntry[], entries: readonly WaitingEntry[]): WaitingEntry[] {
  const next = startable(entries);
  next.splice(0, next.indexOf(run.at(-1)!) + 1);
  const end = next.findIndex((e) => e.queued.message.trim() !== "" || !mayJoin(run[0]!.queued, e.queued));
  return end < 0 ? next : next.slice(0, end);
}

function takenRun(key: string | undefined, messages: readonly QueuedMessage[]): TakenRun {
  const attachments = messages.flatMap((q) => waitingTurn(q).attachments ?? []);
  return { key, messages, joined: messages.slice(1).map((q) => waitingTurnId(q.id)), attachments: attachments.length > 0 ? attachments : undefined };
}

/** The server still has these messages waiting: a turn that seemed to be made of them gives them back, with their files. */
function giveBack(taken: ReadonlyMap<string, TakenRun>, ids: ReadonlySet<string>): ReadonlyMap<string, TakenRun> {
  if (![...taken.values()].some((run) => run.messages.some((q) => ids.has(q.id)))) return taken;
  return new Map([...taken].map(([turnId, run]) => [turnId, run.messages.some((q) => ids.has(q.id)) ? takenRun(run.key, run.messages.filter((q) => !ids.has(q.id))) : run]));
}

/** Puts `entry` where the queue has it. */
function inOrder(entries: readonly WaitingEntry[], entry: WaitingEntry, place: ReadonlyMap<string, number>): WaitingEntry[] {
  const own = place.get(entry.queued.id)!;
  const at = entries.findIndex((e) => (place.get(e.queued.id) ?? -1) > own);
  return at < 0 ? [...entries, entry] : [...entries.slice(0, at), entry, ...entries.slice(at)];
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
  // One that could not start has not started, whatever its text looked like.
  const listed = queue?.length ? peopleQueue(queue).filter((q) => !prev.done.has(q.id) || (prev.done.get(q.id) === "started" && q.startError)) : [];
  if (listed.length === 0 && prev.entries.length === 0) return prev.live === settled ? prev : { ...prev, live: settled };

  const change = queue === prev.queue ? prev.change : prev.change + 1;
  const inQueue = new Map(listed.map((q) => [q.id, q]));
  let entries: WaitingEntry[] = prev.entries.map((entry) => {
    if (entry.leaving) return entry;
    const queued = inQueue.get(entry.queued.id);
    if (!queued) return entry.missing !== undefined ? entry : { ...entry, missing: change };
    return queued === entry.queued && entry.missing === undefined ? entry : { ...entry, queued, missing: undefined };
  });
  const known = new Set(entries.filter((e) => !e.leaving).map((e) => e.queued.id));
  // A send of this tab shows already; its row becomes the waiting message once the server has answered.
  const sending = turns.filter((t) => isOptimisticTurnId(t.id));
  const isSending = (q: QueuedMessage) => !q.source && sending.some((t) => t.userMessage === q.message && sameSender(t, q));
  const added = listed.filter((q) => !known.has(q.id) && !isSending(q));
  const origin: RowOrigin = prev.live && settled && added.length === 1 ? "arrived" : "history";
  let taken = prev.taken;
  if (added.length > 0) {
    const back = new Set(added.map((q) => q.id));
    const place = new Map(listed.map((q, i) => [q.id, i]));
    const rows = new Set([...taken.values()].map((run) => run.key));
    taken = giveBack(taken, back);
    entries = entries.filter((e) => !back.has(e.queued.id));
    for (const queued of added) {
      const key = queuedSendIdFor(queued.id) ?? waitingTurnId(queued.id);
      // A turn that took its row by mistake keeps that row.
      const entry = { queued, key: rows.has(key) ? `${key}-again` : key, origin, after: turns.findLast((t) => !isOptimisticTurnId(t.id))?.id };
      entries = inOrder(entries, entry, place);
    }
  }

  let done = prev.done;
  const start = (started: readonly WaitingEntry[]) => {
    done = new Map([...done, ...started.map((e) => [e.queued.id, "started"] as const)]);
  };

  // The server takes the messages of a turn out of the queue all at once. So files that go together with the
  // messages before them were part of that turn, and files that go before or after them were not.
  const said = new Set((queue ?? []).map((q) => q.id));
  for (const entry of entries.filter((e) => e.behind)) {
    const { turnId, ids } = entry.behind!;
    const gone = entry.missing !== undefined;
    if (ids.some((id) => said.has(id)) && !gone) continue;
    const run = taken.get(turnId);
    if (run && entry.missing === change && !ids.some((id) => said.has(id))) {
      taken = new Map(taken).set(turnId, takenRun(run.key, [...run.messages, entry.queued]));
      start([entry]);
      entries = entries.filter((e) => e !== entry);
    } else {
      entries = entries.map((e) => (e === entry ? { ...e, behind: undefined } : e));
    }
  }
  for (const turn of entries.length > 0 ? turns.slice(-NEWEST_TURNS) : []) {
    if (taken.has(turn.id) || isOptimisticTurnId(turn.id)) continue;
    const run = messagesOfTurn(turn, turns, entries);
    const head = run[0];
    if (!head) continue;
    start(run);
    const last = run.at(-1)!;
    const behind = filesBehind(run, entries);
    const went = last.missing === undefined ? [] : behind.filter((e) => e.missing === last.missing);
    const open = last.missing === undefined ? behind.filter((e) => e.missing === undefined) : [];
    if (open.length > 0) {
      const ids = run.map((e) => e.queued.id);
      entries = entries.map((e) => (open.includes(e) ? { ...e, behind: { turnId: turn.id, ids } } : e));
    }
    if (inChat && went.length === 0 && run.every(({ queued: q }) => leavesOnceStarted(q.source))) {
      entries = entries.map((e) => (run.includes(e) ? { ...e, leaving: true, startedTurn: turn.id } : e));
      // Remembered, or a second message with the same words would go with it.
      taken = new Map([...taken].slice(1 - MAX_TAKEN)).set(turn.id, takenRun(undefined, run.map((e) => e.queued)));
      continue;
    }
    start(went);
    taken = new Map([...taken].slice(1 - MAX_TAKEN)).set(turn.id, takenRun(head.key, [...run, ...went].map((e) => e.queued)));
    entries = entries.filter((e) => !run.includes(e) && !went.includes(e));
  }

  const same = entries.length === prev.entries.length && entries.every((e, i) => e === prev.entries[i]);
  if (same && taken === prev.taken && done === prev.done && queue === prev.queue && prev.live === settled) return prev;
  return { entries: same ? prev.entries : entries, taken, done, queue, change, live: settled };
}

/** Messages that fade out now. `withdrawn`: by this person, so the queue may go on listing them for a moment. */
export function leaveWaiting(prev: WaitingState, ids: readonly string[], withdrawn: boolean): WaitingState {
  return {
    ...prev,
    entries: prev.entries.map((e) => (ids.includes(e.queued.id) && (withdrawn || e.missing !== undefined) ? { ...e, leaving: true } : e)),
    done: withdrawn ? new Map([...prev.done, ...ids.map((id) => [id, "withdrawn"] as const)]) : prev.done,
  };
}

/** A person sent on what waited behind `cutTurnId`. */
export function releaseWaiting(prev: WaitingState, cutTurnId: string): WaitingState {
  return { ...prev, entries: prev.entries.map((e) => (e.queued.afterCut === cutTurnId ? { ...e, released: true } : e)) };
}

/** The server didn't withdraw it: it waits on. */
export function keepWaiting(prev: WaitingState, id: string): WaitingState {
  return { ...prev, done: new Map([...prev.done].filter(([x]) => x !== id)) };
}

/** Messages that a turn took here, and that the queue still lists. */
export function disputed(state: WaitingState, queue: readonly QueuedMessage[] | undefined): string[] {
  return (queue ?? []).filter((q) => state.done.get(q.id) === "started").map((q) => q.id);
}

/** A message has faded out. */
export function goneWaiting(prev: WaitingState, id: string): WaitingState {
  return { ...prev, entries: prev.entries.filter((e) => !(e.leaving && e.queued.id === id)) };
}
