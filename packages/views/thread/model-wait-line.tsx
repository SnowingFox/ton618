import * as React from "react";
import { formatWaitingUntil, useCancelTurn } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { useThreadReadOnly } from "./thread-read-only";

/** From here on a wait is told as a time of day. Agents' own pauses between two tries are shorter. */
export const LONG_WAIT_MS = 60_000;

/** The model provider asked for a long wait (TON-459): until when, and Stop. The turn goes on by itself after it. */
export function ModelWaitLine({ threadId, until }: { threadId: string; until: string }): React.JSX.Element {
  const stop = useCancelTurn();
  const readOnly = useThreadReadOnly();
  const stopping = stop.isPending || stop.isSuccess;
  return (
    <Notice
      data-wait="model"
      tone="neutral"
      live
      className="glass-rise-in tabular-nums"
      action={
        readOnly ? undefined : (
          <NoticeAction disabled={stopping} onClick={() => stop.mutate(threadId, { onError: (e) => toast.error(e.message) })}>
            {stopping ? "Stopping" : "Stop"}
          </NoticeAction>
        )
      }
    >
      The model provider asks to wait until {formatWaitingUntil(until)}.
    </Notice>
  );
}
