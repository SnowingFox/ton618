import * as React from "react";
import { AlarmClock, CalendarClock, Target } from "lucide-react";
import { formatWaitingUntil, isThreadWaiting, useStopThreadWakeups, type Thread } from "@ton618/core";
import { Pressable, DotGridLoader, cn, toast } from "@ton618/ui";
import { useThreadReadOnly } from "./thread-read-only";

const ICONS = { timer: AlarmClock, automation: CalendarClock, outcome: Target } as const;

/**
 * The thread's last line while it sleeps until a wake-up (TON-168): "Waiting until 9:00 ·
 * Reminder you set · Stop". The slow dot grid says it is alive but idle; Stop cancels every
 * pending wake-up of the thread. It renders nothing while a turn runs or nothing is pending.
 */
export function WaitingLine({ thread, className }: { thread: Pick<Thread, "id" | "waiting" | "status"> | undefined; className?: string }): React.JSX.Element | null {
  const stop = useStopThreadWakeups();
  const readOnly = useThreadReadOnly();
  const [, tick] = React.useReducer((n: number) => n + 1, 0);
  // Re-render once a minute so "until" stays right across midnight; never per stream delta.
  React.useEffect(() => {
    const t = window.setInterval(tick, 60_000);
    return () => window.clearInterval(t);
  }, []);
  if (!thread || !isThreadWaiting(thread)) return null;
  const w = thread.waiting!;
  const Icon = ICONS[w.source] ?? AlarmClock;
  return (
    <div
      data-slot="waiting-line"
      data-source={w.source}
      className={cn("flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2", className)}
    >
      <DotGridLoader size={10} intervalMs={420} label="Waiting" className="shrink-0 text-muted-foreground-3" />
      <span className="shrink-0 text-muted-foreground-1">Waiting until</span>
      <span className="shrink-0 font-medium text-foreground tabular-nums">{formatWaitingUntil(w.until)}</span>
      <span aria-hidden className="text-muted-foreground-3">·</span>
      <Icon aria-hidden className="size-3 shrink-0 text-muted-foreground-2" />
      <span title={w.reason} className="min-w-0 truncate">{w.reason}</span>
      {!readOnly && (
        <Pressable
          type="button"
          data-slot="waiting-stop"
          disabled={stop.isPending}
          onClick={() =>
            stop.mutate(thread.id, {
              onSuccess: (r) => toast(r.cancelled === 1 ? "Stopped the wake-up" : `Stopped ${r.cancelled} wake-ups`),
              onError: (e) => toast.error(e.message),
            })
          }
          className="min-h-6 min-w-10 shrink-0 cursor-pointer rounded-[4px] px-1.5 py-0.5 text-muted-foreground-2 transition-colors duration-100 hover:bg-secondary hover:text-foreground disabled:opacity-55"
        >
          Stop
        </Pressable>
      )}
    </div>
  );
}
