import * as React from "react";
import { CalendarClock, Cloud, Laptop } from "lucide-react";
import { useThreadLiveStatus, type Automation, type PrefetchThreadOnHover, type Thread } from "@ton618/core";
import { formatRelativeTime } from "../common/format";
import { ThreadEntityChip } from "../entities";
import { THREAD_ROW_TITLE_LINE, ThreadGlyph } from "../entities/thread-glyph";
import { AppLink } from "../navigation";
import { IssueStatusIcon } from "./issue-primitives";

/** A crew thread in the Overview's "Needs you" section. */
export function NeedsYouThreadRow({
  member,
  isCloud,
  onNavigate,
  onPrefetch,
}: {
  member: Thread;
  isCloud: boolean;
  onNavigate?: (threadId: string) => void;
  onPrefetch?: PrefetchThreadOnHover;
}) {
  const EnvIcon = isCloud ? Cloud : Laptop;
  const liveStatus = useThreadLiveStatus(member.id, member.status);
  const status = liveStatus ?? member.status;
  const label =
    status === "awaiting_approval"
      ? "Needs approval"
      : status === "awaiting_plan"
        ? "Plan ready for review"
        : "Waiting for your answer";
  return (
    <ThreadEntityChip
      thread={member}
      variant="reference"
      onNavigateThread={onNavigate}
      linkProps={{
        onMouseEnter: () => onPrefetch?.start(member.id),
        onMouseLeave: () => onPrefetch?.cancel(member.id),
        onFocus: () => onPrefetch?.start(member.id),
        onBlur: () => onPrefetch?.cancel(member.id),
      }}
      className="flex items-start gap-2 rounded-md px-1.5 py-1.5 outline-none transition-colors hover:bg-secondary/50"
    >
      <ThreadGlyph
        threadId={member.id}
        status={member.status}
        line={THREAD_ROW_TITLE_LINE}
        title={isCloud ? "Cloud" : "Local"}
        restIcon={
          <EnvIcon
            aria-label={isCloud ? "Cloud" : "Local"}
            strokeWidth={1.75}
            className="size-3.5 text-muted-foreground-2"
          />
        }
      />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-semibold text-foreground">
          {member.title || "Untitled thread"}
        </span>
        <span className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground-2">
          {member.code && (
            <span className="shrink-0 font-mono text-[11px] tabular-nums">{member.code}</span>
          )}
          <span className="text-muted-foreground-3">·</span>
          <IssueStatusIcon status="needs_you" size={12} />
          <span className="truncate">{label}</span>
        </span>
      </span>
      <span className="shrink-0 pt-0.5 text-micro text-muted-foreground-3 tabular-nums">
        {formatRelativeTime(member.lastActivityAt)}
      </span>
    </ThreadEntityChip>
  );
}

/** A captain's automation draft waiting for its owner's Approve (TON-168). */
export function NeedsYouAutomationRow({ automation }: { automation: Automation }) {
  return (
    <AppLink
      to={`/automations/${automation.id}`}
      data-slot="needs-you-automation"
      className="flex items-start gap-2 rounded-md px-1.5 py-1.5 outline-none transition-colors hover:bg-secondary/50"
    >
      <CalendarClock aria-hidden strokeWidth={1.75} className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-semibold text-foreground">{automation.name}</span>
        <span className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground-2">
          <IssueStatusIcon status="needs_you" size={12} />
          <span className="truncate">Approve automation · {automation.whenSummary || "On demand"}</span>
        </span>
      </span>
      <span className="shrink-0 pt-0.5 text-micro text-muted-foreground-3 tabular-nums">
        {formatRelativeTime(automation.createdAt)}
      </span>
    </AppLink>
  );
}
