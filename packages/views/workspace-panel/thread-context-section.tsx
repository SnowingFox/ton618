import * as React from "react";
import {
  useCaptains,
  usePrefetchIssue,
  usePrefetchThread,
  useThread,
  type Issue,
  type Thread,
} from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { isModifiedLinkClick, useThreadNavigation } from "../entities";
import { AppLink } from "../navigation";
import { ISSUE_STATUS_LABEL, issueNeedsYou, isIssueClosed } from "./issue-model";
import { BotAvatar, IssueStatusIcon, type BotIdentity } from "./issue-primitives";

const ISSUE_ROWS_LIMIT = 4;

const ROW =
  "group/ctx flex h-8 min-w-0 items-center gap-2 rounded-md px-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50";
const LABEL = "w-12 shrink-0 text-caption text-muted-foreground-2";

function RowLabel({ children }: { children?: React.ReactNode }) {
  return <span className={LABEL}>{children}</span>;
}

/** Same footprint as a context row while its value loads; the label is static. */
function ContextRowSkeleton({ label, avatar }: { label: string; avatar?: boolean }) {
  return (
    <div className="flex h-8 items-center gap-2 px-1.5" aria-hidden="true">
      <RowLabel>{label}</RowLabel>
      <Skeleton className={cn("size-3.5 shrink-0", avatar ? "rounded-[4px]" : "rounded-full")} />
      <Skeleton className="h-3 w-3/5 rounded-[3px]" />
    </div>
  );
}

function CaptainRow({ captain }: { captain: BotIdentity & { code?: string } }) {
  const prefetchThread = usePrefetchThread();
  const openThreadInPane = useThreadNavigation();
  return (
    <AppLink
      to={`/bots/${captain.id}`}
      data-slot="thread-context-captain"
      onMouseEnter={() => prefetchThread(captain.id)}
      onFocus={() => prefetchThread(captain.id)}
      onClick={(e) => {
        if (!openThreadInPane || isModifiedLinkClick(e)) return;
        e.preventDefault();
        openThreadInPane(captain.id, true);
      }}
      title={`Open captain ${captain.name}`}
      className={ROW}
    >
      <RowLabel>Captain</RowLabel>
      <BotAvatar bot={captain} size={16} />
      <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground/90 group-hover/ctx:text-foreground">
        {captain.name}
      </span>
      {captain.code && (
        <span className="shrink-0 font-mono text-[11px] text-muted-foreground-3 tabular-nums">
          {captain.code}
        </span>
      )}
    </AppLink>
  );
}

function IssueContextRow({
  label,
  issue,
  onOpenIssue,
}: {
  label?: string;
  issue: Issue;
  onOpenIssue?: (issue: Issue) => void;
}) {
  const prefetchIssue = usePrefetchIssue();
  const needsYou = issueNeedsYou(issue);
  const statusLabel = needsYou ? "Needs you" : (ISSUE_STATUS_LABEL[issue.status] ?? issue.status);
  return (
    <button
      type="button"
      data-slot="thread-context-issue"
      data-issue-code={issue.code}
      onMouseEnter={() => prefetchIssue(issue.id)}
      onFocus={() => prefetchIssue(issue.id)}
      onClick={() => onOpenIssue?.(issue)}
      title={`${issue.code} · ${statusLabel} · ${issue.title}`}
      className={cn(ROW, "w-full cursor-pointer")}
    >
      <RowLabel>{label}</RowLabel>
      <IssueStatusIcon status={needsYou ? "needs_you" : issue.status} size={14} />
      <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">
        {issue.code}
      </span>
      <span
        className={cn(
          "min-w-0 flex-1 truncate text-label",
          needsYou
            ? "font-semibold text-foreground"
            : isIssueClosed(issue)
              ? "text-muted-foreground-2"
              : "text-foreground/90 group-hover/ctx:text-foreground",
        )}
      >
        {issue.title}
      </span>
    </button>
  );
}

export interface ThreadContextSectionProps {
  threadId: string;
  thread?: Thread;
  /** Issues bound to the thread, assigned ones first (see `orderThreadIssues`). */
  issues: readonly Issue[];
  issuesLoading: boolean;
  /** Parent of the primary issue, when it has one. */
  parentIssue?: Issue;
  parentIssueLoading?: boolean;
  onOpenIssue?: (issue: Issue) => void;
  onOpenIssuesTab?: () => void;
  className?: string;
}

/**
 * Compact header for an ordinary thread: the captain it is crew of, the issue(s) it works on
 * and the parent of its primary issue. Renders nothing for a thread with none of these.
 */
export function ThreadContextSection({
  threadId,
  thread,
  issues,
  issuesLoading,
  parentIssue,
  parentIssueLoading = false,
  onOpenIssue,
  onOpenIssuesTab,
  className,
}: ThreadContextSectionProps): React.JSX.Element | null {
  const primary = issues[0];
  // A crew thread names its captain directly; otherwise the captain owning the issue assigned
  // to it (an issue that merely links the thread does not make it that captain's).
  const crewCaptainId = thread?.crewOfCaptain ? thread.captainId : undefined;
  const assignedIssueCaptainId =
    primary?.assignedThreadId === threadId ? primary.captainId : undefined;
  const captainId = crewCaptainId || assignedIssueCaptainId || undefined;
  // Crew threads are nearly always given an issue: hold its row while issues load.
  const expectIssue = Boolean(crewCaptainId);

  const captainsQuery = useCaptains({ enabled: Boolean(captainId) });
  const listedCaptain = React.useMemo(
    () => (captainId ? captainsQuery.data?.find((c) => c.id === captainId) : undefined),
    [captainId, captainsQuery.data],
  );
  // An archived captain drops out of the captains list; read its thread instead.
  const fallbackQuery = useThread(captainId, {
    enabled: Boolean(captainId) && captainsQuery.isFetched && !listedCaptain,
    limitTurns: 1,
    staleTime: 60_000,
    retry: false,
  });
  const captainThread: Thread | undefined = listedCaptain ?? fallbackQuery.data?.thread;
  const captainLoading = !captainThread && (captainsQuery.isLoading || fallbackQuery.isLoading);
  // A captain that no longer exists is left out rather than shown as a nameless placeholder.
  const captainMissing = !captainThread && fallbackQuery.isError;
  const captain = React.useMemo(() => {
    if (!captainId || captainMissing) return null;
    return {
      id: captainId,
      name: captainThread?.title || "Captain",
      avatar: captainThread?.captainAvatar,
      code: captainThread?.code,
    };
  }, [captainId, captainMissing, captainThread]);

  const showIssueSkeleton = issuesLoading && expectIssue;
  const hasParentRow = Boolean(primary?.parentIssueId && (parentIssue || parentIssueLoading));
  if (!captain && issues.length === 0 && !showIssueSkeleton) return null;

  const visibleIssues = issues.slice(0, ISSUE_ROWS_LIMIT);
  const hiddenIssues = issues.length - visibleIssues.length;

  return (
    <section
      data-section="thread-context"
      data-thread-id={threadId}
      className={cn(
        "flex flex-col rounded-lg border-[0.5px] border-border-1 bg-card/55 p-1",
        className,
      )}
    >
      {captain &&
        (captainLoading ? (
          <ContextRowSkeleton label="Captain" avatar />
        ) : (
          <CaptainRow captain={captain} />
        ))}

      {showIssueSkeleton ? (
        <ContextRowSkeleton label="Issue" />
      ) : (
        visibleIssues.map((issue, idx) => {
          const assigned = issue.assignedThreadId === threadId;
          const prev = visibleIssues[idx - 1];
          const prevAssigned = prev ? prev.assignedThreadId === threadId : undefined;
          const label =
            prev && prevAssigned === assigned ? undefined : assigned ? "Issue" : "Linked";
          return (
            <IssueContextRow key={issue.id} label={label} issue={issue} onOpenIssue={onOpenIssue} />
          );
        })
      )}

      {hiddenIssues > 0 && (
        <button
          type="button"
          onClick={onOpenIssuesTab}
          className="ml-[60px] w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
        >
          {hiddenIssues} more
        </button>
      )}

      {hasParentRow &&
        (parentIssue ? (
          <IssueContextRow label="Parent" issue={parentIssue} onOpenIssue={onOpenIssue} />
        ) : (
          <ContextRowSkeleton label="Parent" />
        ))}
    </section>
  );
}
