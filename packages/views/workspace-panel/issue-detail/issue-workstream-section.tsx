import * as React from "react";
import { usePrefetchThread, useWorkstreams, type Issue } from "@ton618/core";
import { Skeleton } from "@ton618/ui";
import { CaptainAvatar } from "../../captains/captain-avatar";
import { AppLink, workstreamRoutePath } from "../../navigation";
import { CollapsibleGroup, SectionHeader } from "../issue-primitives";

/**
 * Issue detail: the Workstream this issue tracks (TON-342). Quiet section, one row: the room's
 * avatar and title, linking to the Workstream. Only for an issue bound to a Workstream.
 */
export function IssueWorkstreamSection({ issue }: { issue: Pick<Issue, "workstreamId"> }): React.JSX.Element | null {
  const workstreamId = issue.workstreamId;
  const [open, setOpen] = React.useState(true);
  const query = useWorkstreams({ enabled: Boolean(workstreamId) });
  const prefetchThread = usePrefetchThread();
  if (!workstreamId) return null;
  const room = query.data?.find((w) => w.id === workstreamId);
  const title = room?.title || "Untitled workstream";
  return (
    <section data-slot="issue-workstream" className="flex flex-col gap-1">
      <SectionHeader label="Workstream" open={open} onToggle={() => setOpen((v) => !v)} />
      <CollapsibleGroup open={open}>
        <div className="flex flex-col pt-0.5">
          {query.isLoading ? (
            <div className="flex h-8 items-center gap-2 px-1.5" aria-hidden="true">
              <Skeleton className="size-4 shrink-0 rounded-[4px]" />
              <Skeleton className="h-3 w-2/5 rounded-[3px]" />
            </div>
          ) : (
            <AppLink
              to={workstreamRoutePath(workstreamId)}
              data-slot="issue-workstream-link"
              onMouseEnter={() => prefetchThread(workstreamId)}
              onFocus={() => prefetchThread(workstreamId)}
              title={`Open Workstream ${title}`}
              className="group/ws flex h-8 min-w-0 items-center gap-2 rounded-md px-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50"
            >
              <CaptainAvatar avatar={room?.captainAvatar} name={title} seed={workstreamId} size={16} />
              <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground/90 group-hover/ws:text-foreground">
                {title}
              </span>
              {room?.code && (
                <span className="shrink-0 font-mono text-[11px] text-muted-foreground-3 tabular-nums">{room.code}</span>
              )}
            </AppLink>
          )}
        </div>
      </CollapsibleGroup>
    </section>
  );
}
