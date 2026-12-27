import * as React from "react";
import { ChevronRight } from "lucide-react";
import { useCloudConfig, type CloudPeriodUsage } from "@ton618/core";
import { Collapse, Pressable, cn } from "@ton618/ui";
import { AppLink } from "../../navigation";
import { sandboxesPath } from "../../cloud/cloud-model";
import { countingHint, freeCloudTime } from "./free-cloud-time";
import { formatRunningTime } from "./usage-model";

export const monthDay = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

/** Not "sandboxes": that is the tab in the address, and a browser would scroll past the tabs to it. */
export const SANDBOXES_SECTION = "sandboxes-section";

/** The section is below, in the same tab. */
function showSection(event: React.MouseEvent): void {
  const section = document.getElementById(SANDBOXES_SECTION);
  if (!section || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
  event.preventDefault();
  section.scrollIntoView({ block: "start" });
}

/** Where the period's Cloud time went: one quiet line that opens the list by thread. */
export function CloudPeriodLines({ cloud, showFree }: { cloud: CloudPeriodUsage; showFree: boolean }): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const config = useCloudConfig().data;
  const { free, threads } = cloud;
  const time = free && showFree ? freeCloudTime(free, config) : undefined;
  return (
    <div data-slot="cloud-period" className="flex min-w-0 flex-col gap-1 text-caption text-muted-foreground-2 tabular-nums">
      {/* The plan is used up: free time goes on from here. */}
      {free && time && (
        <p>
          Free Cloud time: {time.left} of {time.total} {time.unit} left{time.size && ` (${time.size})`}, starts again {monthDay(free.startsAgainAt)}
        </p>
      )}
      <p>{countingHint(config)}</p>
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
            <AppLink to={sandboxesPath()} onClick={showSection} className="transition-colors hover:text-foreground">
              More under Sandboxes
            </AppLink>
          </li>
        </ul>
      </Collapse>
    </div>
  );
}
