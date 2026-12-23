import * as React from "react";
import { queryKeys, queuedSendIdFor, useAuthMe, useCore, useWithdrawQueuedMessage, type QueuedMessage, type ThreadDetail, type TurnRecord } from "@ton618/core";
import { toast, type RowOrigin } from "@ton618/ui";
import { waitingPlaces } from "./chat-row-groups";
import { useThreadReadOnly } from "./thread-read-only";
import {
  HOLD_MS,
  NOTHING_WAITS,
  disputed,
  goneWaiting,
  keepWaiting,
  leaveWaiting,
  nextWaiting,
  releaseWaiting,
  waitingTurn,
  type TakenRun,
  type WaitingState,
} from "./waiting-messages-model";
import { SENT_ROW, type MessageRowState } from "./waiting-row";

/** One waiting message, ready to draw as a row of the transcript. */
export interface WaitingTurn {
  key: string;
  origin: RowOrigin;
  turn: TurnRecord;
  row: MessageRowState;
  leaving: boolean;
  /** It fades out right above this turn, which it started. */
  above?: string;
}

export interface WaitingMessages {
  rows: readonly WaitingTurn[];
  /** The row key a started turn takes over from its message. */
  keyOf: (turnId: string) => string | undefined;
  /** A turn on screen, with what its row keeps from the time its message waited. */
  started: (turn: TurnRecord) => { turn: TurnRecord; row: MessageRowState };
  viewerId: string | undefined;
  withdraw: (queuedId: string) => void;
  /** A person sent on what waited behind this cut turn. */
  release: (cutTurnId: string) => void;
}

/** How long the queue may go on listing a message that a turn took. Its own event follows within moments. */
const ASK_AGAIN_MS = 2000;

const withFiles = new WeakMap<TurnRecord, { run: TakenRun; full: TurnRecord }>();

/** The event that starts a turn doesn't carry the message's files. The messages it was made of have them. */
function startedTurn(turn: TurnRecord, run: TakenRun): TurnRecord {
  if (!run.attachments || turn.attachments?.length) return turn;
  let kept = withFiles.get(turn);
  if (kept?.run !== run) withFiles.set(turn, (kept = { run, full: { ...turn, attachments: run.attachments } }));
  return kept!.full;
}

/** The messages that wait for their turn, kept in step with the turns on screen (TON-433). */
export function useWaitingMessages({ threadId, queue, turns, inChat, settled, canModerate }: {
  threadId: string;
  queue: readonly QueuedMessage[] | undefined;
  turns: readonly TurnRecord[];
  inChat: boolean;
  /** The transcript has settled at its end. */
  settled: boolean;
  canModerate: boolean;
}): WaitingMessages {
  const [state, setState] = React.useState<WaitingState>(NOTHING_WAITS);
  // During render, so a turn takes over the row of its message in the frame in which it shows.
  const next = nextWaiting(state, { queue, turns, inChat, settled });
  if (next !== state) setState(next);
  const { entries, taken } = next;

  const missing = entries.filter((e) => e.missing !== undefined && !e.leaving).map((e) => e.queued.id).join(" ");
  React.useEffect(() => {
    if (!missing) return;
    const timer = window.setTimeout(() => setState((s) => leaveWaiting(s, missing.split(" "), false)), HOLD_MS);
    return () => window.clearTimeout(timer);
  }, [missing]);

  // The text says which messages a turn took. When the queue goes on listing one of them, a fresh answer of the
  // server decides: a message that still waits must be there to withdraw.
  const { queryClient } = useCore();
  const listed = disputed(next, queue).join(" ");
  React.useEffect(() => {
    if (!listed) return;
    const key = queryKeys.threads.detail(threadId);
    const timer = window.setTimeout(async () => {
      await queryClient.refetchQueries({ queryKey: key, exact: true });
      const { status, data } = queryClient.getQueryState<ThreadDetail>(key) ?? {};
      if (status !== "success") return;
      const waits = (data?.queuedMessages ?? []).map((q) => q.id);
      setState((s) => listed.split(" ").filter((id) => waits.includes(id)).reduce(keepWaiting, s));
    }, ASK_AGAIN_MS);
    return () => window.clearTimeout(timer);
    // Asked again after a failed answer, with the next change of the queue.
  }, [listed, queue, queryClient, threadId]);

  const viewerId = useAuthMe({ staleTime: 60_000 }).data?.userId;
  const readOnly = useThreadReadOnly();
  const { mutateAsync } = useWithdrawQueuedMessage();
  const withdraw = React.useCallback((queuedId: string) => {
    setState((s) => leaveWaiting(s, [queuedId], true));
    mutateAsync({ threadId, queuedId }).catch((err: Error & { status?: number }) => {
      // Gone already: it was sent, or withdrawn on another page.
      if (err.status === 404) return;
      setState((s) => keepWaiting(s, queuedId));
      toast.error(`Couldn't withdraw: ${err.message}`);
    });
  }, [mutateAsync, threadId]);

  const rows = React.useMemo(() => {
    // In a chat the rows place themselves, together with the turns above them.
    const staying = inChat ? undefined : waitingPlaces(entries.filter((e) => !e.leaving).map((e) => e.queued));
    // One that goes keeps the look it had.
    const all = inChat ? undefined : waitingPlaces(entries.map((e) => e.queued));
    return entries.map(({ queued, key, origin, leaving = false, startedTurn }): WaitingTurn => {
      const mine = queued.senderUserId ? queued.senderUserId === viewerId : !queued.source;
      return {
        key,
        origin,
        leaving,
        above: startedTurn,
        turn: waitingTurn(queued),
        row: {
          waited: true,
          place: (leaving ? all : staying)?.get(queued.id),
          sendId: queuedSendIdFor(queued.id),
          onGone: leaving ? () => setState((s) => goneWaiting(s, queued.id)) : undefined,
          waiting: {
            sentAt: queued.createdAt,
            error: queued.startError,
            // A plain thread has no member list: the name of another editor isn't known here.
            from: !inChat && !queued.source && viewerId && !mine ? "Another editor" : undefined,
            onWithdraw: !leaving && !readOnly && (canModerate || mine) ? () => withdraw(queued.id) : undefined,
          },
        },
      };
    });
  }, [entries, inChat, viewerId, readOnly, canModerate, withdraw]);

  const rowsOfTurns = React.useMemo(() => {
    const map = new Map<string, MessageRowState>();
    taken.forEach((run, turnId) => run.key && map.set(turnId, { waited: true, joined: run.joined }));
    return map;
  }, [taken]);

  return {
    rows,
    keyOf: (turnId) => taken.get(turnId)?.key,
    started: (turn) => {
      const run = taken.get(turn.id);
      return run ? { turn: startedTurn(turn, run), row: rowsOfTurns.get(turn.id) ?? SENT_ROW } : { turn, row: SENT_ROW };
    },
    viewerId,
    withdraw,
    release: React.useCallback((cutTurnId: string) => setState((s) => releaseWaiting(s, cutTurnId)), []),
  };
}
