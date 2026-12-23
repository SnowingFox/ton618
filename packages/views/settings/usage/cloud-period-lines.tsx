import * as React from "react";
import { ChevronRight } from "lucide-react";
import type { CloudPeriodUsage } from "@ton618/core";
import { Collapse, Pressable, cn } from "@ton618/ui";
import { AppLink } from "../../navigation";
import { sandboxesPath } from "../../cloud/cloud-model";
import { formatRunningTime } from "./usage-model";

/** How Cloud minutes are counted. */
export const COUNTING = "1 minute = 1 vCPU for a minute. A small sandbox uses 2.";
export const freeHours = (minutes: number) => String(Math.round(Math.max(0, minutes) / 6) / 10);
export const monthDay = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

/** Where the period's Cloud time went: one quiet line that opens the list by thread. */
export function CloudPeriodLines({ cloud, showFree }: { cloud: CloudPeriodUsage; showFree: boolean }): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const { free, threads } = cloud;
  return (
    <div data-slot="cloud-period" className="flex min-w-0 flex-col gap-1 text-caption text-muted-foreground-2 tabular-nums">
      {/* The plan is used up: free time goes on from here. */}
      {free && showFree && (
        <p>
          Free Cloud time: {freeHours(free.allowedMinutes - free.usedMinutes)} of {freeHours(free.allowedMinutes)} hours left, starts again {monthDay(free.startsAgainAt)}
        </p>
      )}
      <p>{COUNTING}</p>
      <Pressable
        aria-expanded={open}
        disabled={threads.length === 0}
        onClick={() => setOpen(!open)}
        className="inline-flex w-fit items-center gap-1 rounded-sm transition-colors hover:text-foreground disabled:opacity-100"
      >
        Cloud {formatRunningTime(cloud.seconds)} this period
        {threads.length > 0 && <ChevronRight aria-hidden className={cn("size-3 transition-transform duration-150 motion-reduce:transition-none", open && "rotate-90")} />}
      </Pressable>
      <Collapse open={open}>
        <ul className="flex flex-col gap-1.5 pt-1.5">
          {threads.map((t, i) => (
            <li key={t.threadId ?? i} className="flex min-w-0 items-baseline justify-between gap-3">
              {t.threadId ? (
                <AppLink to={`/threads/${encodeURIComponent(t.threadId)}`} className="min-w-0 truncate text-muted-foreground-1 transition-colors hover:text-foreground">
                  {t.threadTitle || t.threadCode}
                </AppLink>
              ) : (
                <span className="min-w-0 truncate">Other threads</span>
              )}
              <span className="shrink-0">{formatRunningTime(t.seconds)}</span>
            </li>
          ))}
          <li>
            <AppLink to={sandboxesPath()} className="transition-colors hover:text-foreground">
              More under Sandboxes
            </AppLink>
          </li>
        </ul>
      </Collapse>
    </div>
  );
}
