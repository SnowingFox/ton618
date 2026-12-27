import type * as React from "react";
import type { CloudSandboxEvents } from "@ton618/core";
import { DotGridLoader, Pressable } from "@ton618/ui";
import type { TimelineRow } from "./cloud-model";

/** The rows of a timeline with the newest on top. The heading of a day stands above its newest row. */
export function newestFirst(rows: readonly TimelineRow[]): TimelineRow[] {
  let heading: string | undefined;
  return rows
    .map((row, i) => {
      heading = row.dayHeading ?? heading;
      const last = i === rows.length - 1 || rows[i + 1]!.dayHeading !== undefined;
      return { ...row, dayHeading: last ? heading : undefined };
    })
    .reverse();
}

/** Under the timeline, as long as there are older events. */
export function OlderEvents({ events }: { events: CloudSandboxEvents }): React.JSX.Element | null {
  if (!events.older) return null;
  return (
    <div className="flex min-h-7 items-center gap-2 px-0.5 text-caption text-muted-foreground-2">
      <Pressable onClick={events.readOlder} disabled={events.reading} className="w-fit rounded-md hover:text-foreground">
        Show older
      </Pressable>
      {events.reading && <DotGridLoader size={9} label="Loading older events" />}
      {events.error && !events.reading && <span role="status">Couldn't load them. {events.error.message}</span>}
    </div>
  );
}
