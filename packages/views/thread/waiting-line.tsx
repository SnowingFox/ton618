import * as React from "react";
import { AlarmClock, CalendarClock, RotateCw, Target } from "lucide-react";
import { formatWaitingUntil, useStopThreadWakeups, type ThreadWaiting } from "@ton618/core";
import { Button, toast } from "@ton618/ui";
import { useThreadReadOnly } from "./thread-read-only";

const ICONS = { timer: AlarmClock, automation: CalendarClock, outcome: Target, restart: RotateCw } as const;

/** A scheduled wake-up in the activity drawer. Stop cancels all pending wake-ups. */
export function WaitingLine({ threadId, waiting: w }: {
  threadId: string;
  waiting: ThreadWaiting;
}): React.JSX.Element {
  const stop = useStopThreadWakeups();
  const readOnly = useThreadReadOnly();
  const Icon = ICONS[w.source] ?? AlarmClock;
  return (
    <div
      data-slot="waiting-line"
      data-source={w.source}
      className="flex min-w-0 items-center gap-1.5 rounded-md px-2 py-0.5 text-caption text-muted-foreground-2"
    >
      <Icon aria-hidden className="size-3.5 shrink-0" />
      {w.source !== "restart" && ( // it goes on when its device is back, not at a time
        <>
          <span className="shrink-0 text-muted-foreground-1">Waiting until</span>
          <span className="shrink-0 font-medium text-foreground tabular-nums">{formatWaitingUntil(w.until)}</span>
          <span aria-hidden className="text-muted-foreground-3">·</span>
        </>
      )}
      <span title={w.reason} className="min-w-0 truncate">{w.reason}</span>
      {!readOnly && (
        <Button
          variant="ghost"
          size="xs"
          type="button"
          data-slot="waiting-stop"
          disabled={stop.isPending}
          onClick={() =>
            stop.mutate(threadId, {
              onSuccess: (r) => toast(r.cancelled === 1 ? "Stopped the wake-up" : `Stopped ${r.cancelled} wake-ups`),
              onError: (e) => toast.error(e.message),
            })
          }
          className="ml-auto min-h-6 min-w-10 px-1.5 text-caption"
        >
          Stop
        </Button>
      )}
    </div>
  );
}
