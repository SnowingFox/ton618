import * as React from "react";
import { usePrefetchThread, useWorkstream, useWorkstreams, type Issue } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { CaptainAvatar } from "../../captains/captain-avatar";
import { ThreadLink } from "../../entities/open-thread-beside";
import { CollapsibleGroup, SectionHeader } from "../issue-primitives";
import { issueWorkstreamRoom } from "./issue-workstream-model";

const ROW = "group/ws flex h-8 min-w-0 items-center gap-2 rounded-md px-1.5 text-left outline-none transition-colors";

/**
 * Issue detail: the Workstream this issue tracks (TON-342). Quiet section, one row: the room's
 * avatar and title, linking to the Workstream. An archived room keeps its stored title (muted,
 * "archived"); a room the reader can no longer open says so. Only for issues bound to a room.
 */
export function IssueWorkstreamSection({ issue }: { issue: Pick<Issue, "workstreamId"> }): React.JSX.Element | null {
  const workstreamId = issue.workstreamId;
  const [open, setOpen] = React.useState(true);
  const list = useWorkstreams({ enabled: Boolean(workstreamId) });
  const inList = Boolean(workstreamId && list.data?.some((w) => w.id === workstreamId));
  // Archived rooms leave the active list: read the room itself (scoped to the reader).
  const detail = useWorkstream(workstreamId && list.isSuccess && !inList ? workstreamId : undefined, { retry: false });
  const prefetchThread = usePrefetchThread();
  if (!workstreamId) return null;
  const room = issueWorkstreamRoom(workstreamId, list.data, detail.data, detail.error);
  const loading = list.isLoading || (!inList && list.isSuccess && detail.isLoading);
  return (
    <section data-slot="issue-workstream" className="flex flex-col gap-1">
      <SectionHeader label="Workstream" open={open} onToggle={() => setOpen((v) => !v)} />
      <CollapsibleGroup open={open}>
        <div className="flex flex-col pt-0.5">
          {loading ? (
            <div className="flex h-8 items-center gap-2 px-1.5" aria-hidden="true">
              <Skeleton className="size-4 shrink-0 rounded-[4px]" />
              <Skeleton className="h-3 w-2/5 rounded-[3px]" />
            </div>
          ) : room.state === "unavailable" ? (
            <p data-slot="issue-workstream-unavailable" className={cn(ROW, "text-caption text-muted-foreground-3")}>
              Workstream unavailable
            </p>
          ) : (
            <ThreadLink
              thread={{ id: workstreamId, isCaptain: true, captainKind: "workstream" }}
              data-slot="issue-workstream-link"
              data-archived={room.state === "archived" || undefined}
              onMouseEnter={() => prefetchThread(workstreamId)}
              onFocus={() => prefetchThread(workstreamId)}
              title={`Open Workstream ${room.title}`}
              className={cn(ROW, "hover:bg-secondary/50 focus-visible:bg-secondary/50")}
            >
              <CaptainAvatar avatar={room.avatar} name={room.title} seed={workstreamId} size={16} className={room.state === "archived" ? "opacity-60" : undefined} />
              <span
                className={cn(
                  "min-w-0 flex-1 truncate text-label font-medium",
                  room.state === "archived" ? "text-muted-foreground-2" : "text-foreground/90 group-hover/ws:text-foreground",
                )}
              >
                {room.title}
              </span>
              {room.state === "archived" && <span className="shrink-0 text-caption text-muted-foreground-3">archived</span>}
              {room.code && <span className="shrink-0 font-mono text-[11px] text-muted-foreground-3 tabular-nums">{room.code}</span>}
            </ThreadLink>
          )}
        </div>
      </CollapsibleGroup>
    </section>
  );
}
