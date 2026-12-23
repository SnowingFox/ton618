import { ThreadEntityChip } from "../entities";
import * as React from "react";
import { ThreadLink } from "../entities/open-thread-beside";
import { GitPullRequest, Pin, Workflow } from "lucide-react";
import { useIssues, usePrefetchIssue, useUpdateIssue, type Issue } from "@ton618/core";
import { Pressable, Skeleton, cn, toast } from "@ton618/ui";
import {
  ISSUE_STATUS_LABEL,
  issueNeedsYou,
  issueOwnerLine,
  issuePrCount,
  isIssueAssignedToCrew,
  isIssueClosed,
  subIssueProgress,
  type CrewLookup,
} from "./issue-model";
import {
  AgeLabel,
  BotAvatar,
  CollapsibleGroup,
  ExpandChevron,
  IssueStatusIcon,
  PriorityBars,
  StatusPicker,
  type BotIdentity,
} from "./issue-primitives";
import { issueNeedsYouQuestion } from "./issue-detail/issue-ask-model";

export type IssueRowBot = BotIdentity & { workstream?: boolean };

export interface IssueRowContext {
  /** The captain that owns the panel (or null on the global Issues page). */
  bot: BotIdentity | null;
  /** Other captains by id, for issues owned by a different captain (Mentioned / global list). */
  botsById?: ReadonlyMap<string, IssueRowBot>;
  crew: CrewLookup;
  onOpenIssue: (issue: Issue) => void;
  /** Currently selected issue id or code (e.g. active split-pane on /issues). */
  selectedIssueKey?: string | null;
  /** When true, hover prefetch warms the cache under `issue.code` as well as `issue.id`. */
  prefetchByCode?: boolean;
  /** Read-only list (the thread right panel, TON-338): a status glyph, not a status picker. */
  readOnly?: boolean;
}

function ownerBot(issue: Issue, ctx: IssueRowContext): IssueRowBot | null {
  if (issue.captainId) {
    if (ctx.bot && issue.captainId === ctx.bot.id) return ctx.bot;
    return ctx.botsById?.get(issue.captainId) ?? ctx.bot;
  }
  return ctx.bot;
}

function StatusButton({ issue, size = 14, readOnly = false }: { issue: Issue; size?: number; readOnly?: boolean }) {
  if (readOnly) {
    const status = issueNeedsYou(issue) ? "needs_you" : issue.status;
    return (
      <span
        data-slot="issue-row-status"
        title={ISSUE_STATUS_LABEL[status] ?? status}
        className="inline-flex size-5 shrink-0 items-center justify-center"
      >
        <IssueStatusIcon status={status} size={size} />
      </span>
    );
  }
  return <StatusPickerButton issue={issue} size={size} />;
}

function StatusPickerButton({ issue, size }: { issue: Issue; size: number }) {
  const updateIssue = useUpdateIssue();
  return (
    <StatusPicker
      value={issue.status}
      ariaLabel={`Status: ${ISSUE_STATUS_LABEL[issue.status] ?? issue.status}`}
      onSelect={(next) =>
        updateIssue.mutate(
          { id: issue.id, patch: { status: next } },
          { onError: (err) => toast.error(err.message || "Update failed") },
        )
      }
      triggerClassName="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm outline-none transition-colors hover:bg-card-hover focus-visible:ring-2 focus-visible:ring-ring/25"
    >
      <IssueStatusIcon status={issueNeedsYou(issue) ? "needs_you" : issue.status} size={size} />
    </StatusPicker>
  );
}

/* -------------------------------------------------------------------------- */
/* Overview row (In progress / Needs you)                                     */
/* -------------------------------------------------------------------------- */

/** Two-line row: title, then `CODE with <thread|captain>`; priority bars over the age on the right. */
export function IssueOverviewRow({
  issue,
  ctx,
  pinned = false,
}: {
  issue: Issue;
  ctx: IssueRowContext;
  /** A Workstream's tracking issue pinned on top of its Overview (TON-342). */
  pinned?: boolean;
}): React.JSX.Element {
  const prefetchIssue = usePrefetchIssue();
  const bot = ownerBot(issue, ctx);
  const owner = issueOwnerLine(issue, {
    botId: bot?.id,
    botName: bot?.name ?? "Captain",
    crew: ctx.crew,
  });
  const askQuestion = issueNeedsYouQuestion(issue);
  const warmCache = () => {
    prefetchIssue(ctx.prefetchByCode ? issue.code : issue.id);
  };
  return (
    <div
      data-slot="issue-overview-row"
      onMouseEnter={warmCache}
      className="group/iss flex items-start gap-2 rounded-md px-2 py-1.5 transition-colors hover:bg-secondary/50"
    >
      <span className="-mx-0.5 -mt-px">
        <StatusButton issue={issue} readOnly={ctx.readOnly} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <Pressable
          type="button"
          onFocus={warmCache}
          onClick={() => ctx.onOpenIssue(issue)}
          title={askQuestion ? `${issue.code} ${issue.title} — ${askQuestion}` : `${issue.code} ${issue.title}`}
          className={cn(
            "cursor-pointer truncate text-left text-label text-foreground/90 group-hover/iss:text-foreground",
            issueNeedsYou(issue) && "font-semibold text-foreground",
          )}
        >
          {askQuestion ?? issue.title}
        </Pressable>
        <span className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground-2">
          <Pressable
            type="button"
            className="shrink-0 cursor-pointer font-mono text-[11px] tabular-nums hover:underline"
            onClick={() => ctx.onOpenIssue(issue)}
          >
            {issue.code}
          </Pressable>
          <span aria-hidden="true" className="shrink-0 px-0.5 text-muted-foreground-3">·</span>
          {askQuestion ? (
            <Pressable
              type="button"
              onClick={() => ctx.onOpenIssue(issue)}
              className="min-w-0 cursor-pointer truncate text-left hover:text-foreground"
            >
              {issue.title}
            </Pressable>
          ) : owner.kind === "crew" ? (
            <ThreadEntityChip
              variant="reference"
              thread={{ id: owner.threadId, code: owner.threadCode, title: owner.threadTitle }}
              issues={[issue]}
              onSelectIssue={ctx.onOpenIssue}
            />
          ) : (
            <>
              {bot && <BotAvatar bot={bot} size={14} />}
              <span className="min-w-0 truncate">{owner.botName}</span>
            </>
          )}
        </span>
      </div>
      <span className="flex shrink-0 flex-col items-end gap-1 pt-0.5">
        <span className="flex items-center gap-1.5">
          {pinned && <Pin aria-label="Pinned" className="size-3 rotate-45 text-muted-foreground-2" />}
          <PriorityBars priority={issue.priority} />
        </span>
        <AgeLabel iso={issue.updatedAt || issue.createdAt} />
      </span>
    </div>
  );
}

export function IssueOverviewRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-start gap-2 px-2 py-1.5" aria-hidden="true">
      <Skeleton className="mt-0.5 size-4 rounded-full" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
        <Skeleton className="h-3 w-3/5 rounded-[3px]" />
        <Skeleton className="h-2.5 w-2/5 rounded-[3px]" />
      </div>
      <div className="flex flex-col items-end gap-1.5 pt-0.5">
        <Skeleton className="h-3 w-3.5 rounded-[2px]" />
        <Skeleton className="h-2.5 w-5 rounded-[3px]" />
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Issues-tab list row                                                        */
/* -------------------------------------------------------------------------- */

const PILL =
  "inline-flex h-5 shrink-0 items-center gap-1 rounded-full border-[0.5px] border-border-2 px-1.5 text-micro text-muted-foreground-1 tabular-nums";

/** Sub-issues fetched on demand when they are not part of the loaded list. */
function RemoteSubIssues({
  parent,
  ctx,
  depth,
  showCode,
}: {
  parent: Issue;
  ctx: IssueRowContext;
  depth: number;
  showCode: boolean;
}): React.JSX.Element {
  const query = useIssues({ parentIssueId: parent.id, limit: 100 });
  if (query.isLoading) {
    return (
      <div className="flex flex-col" aria-hidden="true">
        {Array.from({ length: Math.min(parent.subIssueCount ?? 1, 3) }, (_, i) => (
          <div key={i} className={cn("flex items-center gap-2 px-1.5", showCode ? "h-10 sm:h-11" : "h-8")} style={{ paddingLeft: 6 + depth * 16 }}>
            <Skeleton className="size-3.5 rounded-full" />
            <Skeleton className="h-3 w-1/2 rounded-[3px]" />
          </div>
        ))}
      </div>
    );
  }
  const kids = query.data ?? [];
  if (kids.length === 0) {
    return (
      <p className="py-1 text-micro text-muted-foreground-3" style={{ paddingLeft: 6 + depth * 16 }}>
        No sub-issues.
      </p>
    );
  }
  return (
    <>
      {kids.map((kid) => (
        <IssueListRow key={kid.id} issue={kid} ctx={ctx} depth={depth} showCode={showCode} />
      ))}
    </>
  );
}

export function IssueListRow({
  issue,
  ctx,
  childrenIssues,
  childrenByParent,
  depth = 0,
  showCode = false,
}: {
  issue: Issue;
  ctx: IssueRowContext;
  /** Sub-issues already loaded in the list (undefined → fetch on expand). */
  childrenIssues?: readonly Issue[];
  childrenByParent?: ReadonlyMap<string, Issue[]>;
  depth?: number;
  /** Show the monospace issue code ahead of the title (used on the full-page /issues list). */
  showCode?: boolean;
}): React.JSX.Element {
  const prefetchIssue = usePrefetchIssue();
  const [expanded, setExpanded] = React.useState(false);
  const [hasExpandedOnce, setHasExpandedOnce] = React.useState(false);
  const kids = childrenIssues ?? childrenByParent?.get(issue.id);
  const progress = subIssueProgress(issue, kids ?? []);
  const prs = issuePrCount(issue);
  const bot = ownerBot(issue, ctx);
  const crewAssigned = isIssueAssignedToCrew(issue);
  const crewMember = crewAssigned && issue.assignedThreadId ? ctx.crew.get(issue.assignedThreadId) : undefined;
  const crewLink = crewAssigned
    ? (issue.links ?? []).find((l) => l.kind === "thread" && l.threadId === issue.assignedThreadId)
    : undefined;
  const workstreamId = issue.workstreamId ?? (
    bot?.workstream && bot.id === issue.captainId && issue.labels?.includes("workstream") ? bot.id : undefined
  );
  const closed = isIssueClosed(issue);
  const needsYou = issueNeedsYou(issue);
  const askQuestion = issueNeedsYouQuestion(issue);
  const selected = Boolean(
    ctx.selectedIssueKey &&
      (ctx.selectedIssueKey === issue.id ||
        ctx.selectedIssueKey.toLowerCase() === issue.code.toLowerCase()),
  );

  const warmCache = () => {
    prefetchIssue(ctx.prefetchByCode ? issue.code : issue.id);
  };

  const toggleExpand = () => {
    setExpanded((v) => {
      const next = !v;
      if (next) setHasExpandedOnce(true);
      return next;
    });
  };

  return (
    <div className="flex flex-col">
      <div
        data-slot="issue-row"
        data-issue-code={issue.code}
        data-selected={selected ? "true" : undefined}
        onMouseEnter={warmCache}
        style={depth > 0 ? { paddingLeft: 6 + depth * 16 } : undefined}
        className={cn(
          // Selection is a quiet background, like other lists; no border (TON-90). Keyboard focus
          // inside the row gets the same tint, only while it is focus-visible.
          "group/iss flex gap-1.5 transition-colors",
          showCode
            ? "rounded px-2 duration-100 hover:bg-section has-[:focus-visible]:bg-section sm:gap-2"
            : "rounded-md px-1.5 hover:bg-secondary/50 has-[:focus-visible]:bg-secondary/60",
          askQuestion ? "items-start py-1.5" : showCode ? "h-10 items-center sm:h-11" : "h-8 items-center",
          selected && (showCode ? "bg-section" : "bg-secondary/70"),
        )}
      >
        <span className={askQuestion ? "mt-px" : undefined}>
          <StatusButton issue={issue} readOnly={ctx.readOnly} />
        </span>
        <Pressable
          type="button"
          onFocus={warmCache}
          onClick={() => ctx.onOpenIssue(issue)}
          title={askQuestion ? `${issue.code} ${issue.title} — ${askQuestion}` : `${issue.code} ${issue.title}`}
          className={cn(
            "flex min-w-0 flex-1 cursor-pointer text-left outline-none",
            askQuestion ? "flex-col gap-0.5" : "h-full items-center gap-1.5",
          )}
        >
          {askQuestion ? (
            <>
              <span className="flex min-w-0 items-center gap-1.5">
                {showCode && (
                  <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">
                    {issue.code}
                  </span>
                )}
                <span className="min-w-0 flex-1 truncate text-label font-semibold text-foreground">
                  {askQuestion}
                </span>
              </span>
              <span className="truncate text-caption text-muted-foreground-2">
                {showCode ? issue.title : `${issue.code} · ${issue.title}`}
              </span>
            </>
          ) : (
            <>
              {showCode && (
                <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">
                  {issue.code}
                </span>
              )}
              <span
                className={cn(
                  "min-w-0 flex-1 truncate text-label",
                  needsYou
                    ? "font-semibold text-foreground"
                    : closed
                      ? "text-muted-foreground-2"
                      : "text-foreground/90 group-hover/iss:text-foreground",
                )}
              >
                {issue.title}
              </span>
            </>
          )}
        </Pressable>

        <span className={cn("flex shrink-0 items-center gap-1.5", askQuestion && "h-5")}>
          {workstreamId && (
            <ThreadLink
              thread={{ id: workstreamId, isCaptain: true, captainKind: "workstream" }}
              title="Open Workstream chat"
              aria-label={`Open Workstream for ${issue.code}`}
              className={cn(PILL, "hover:border-border-3 hover:text-foreground")}
            >
              <Workflow className="size-3" aria-hidden="true" />
              <span className="hidden sm:inline">Workstream</span>
            </ThreadLink>
          )}
          {progress.total > 0 && (
            <Pressable
              type="button"
              aria-expanded={expanded}
              aria-label={`${progress.done} of ${progress.total} sub-issues done`}
              onClick={toggleExpand}
              className={cn(
                PILL,
                "cursor-pointer pr-1 transition-colors hover:border-border-3 hover:text-foreground",
                expanded && "border-border-3 bg-secondary/60 text-foreground",
              )}
            >
              <svg viewBox="0 0 12 12" className={cn("size-3 shrink-0", showCode && "max-sm:hidden")} aria-hidden="true">
                <circle cx="6" cy="6" r="4.75" fill="none" stroke="currentColor" strokeWidth="1.2" strokeDasharray="2 1.6" />
              </svg>
              <span>
                {progress.done}/{progress.total}
              </span>
              <ExpandChevron open={expanded} className="size-2.5" />
            </Pressable>
          )}

          {prs > 0 && (
            <span className={cn(PILL, showCode && progress.total > 0 && "max-sm:hidden")} title={`${prs} pull request${prs === 1 ? "" : "s"}`}>
              <GitPullRequest className="size-3 text-purple" aria-hidden="true" />
              <span>{prs}</span>
            </span>
          )}

          <PriorityBars priority={issue.priority} className="mx-0.5" />

          <span className={cn("flex w-[36px] shrink-0 items-center justify-end gap-1", showCode && "max-sm:w-auto max-sm:empty:hidden")}>
            {crewAssigned && issue.assignedThreadId && (
              <ThreadEntityChip
                variant="icon"
                thread={crewMember ?? {
                  id: issue.assignedThreadId, code: crewLink?.threadCode, title: crewLink?.threadTitle,
                }}
                issues={[issue]}
                onSelectIssue={ctx.onOpenIssue}
              />
            )}
            {bot && (
              <span className="inline-flex shrink-0 items-center" title={bot.name}>
                <BotAvatar bot={bot} size={16} />
              </span>
            )}
          </span>

          <AgeLabel iso={issue.updatedAt || issue.createdAt} className="w-[3.5ch]" />
        </span>
      </div>

      {progress.total > 0 && (
        <CollapsibleGroup open={expanded}>
          {hasExpandedOnce &&
            (kids && kids.length > 0 ? (
              <div className="flex flex-col">
                {kids.map((kid) => (
                  <IssueListRow
                    key={kid.id}
                    issue={kid}
                    ctx={ctx}
                    childrenByParent={childrenByParent}
                    depth={depth + 1}
                    showCode={showCode}
                  />
                ))}
              </div>
            ) : (
              <RemoteSubIssues parent={issue} ctx={ctx} depth={depth + 1} showCode={showCode} />
            ))}
        </CollapsibleGroup>
      )}
    </div>
  );
}

export function IssueListRowSkeleton({ fullPage = false }: { fullPage?: boolean } = {}): React.JSX.Element {
  return (
    <div className={cn("flex items-center gap-2", fullPage ? "h-10 px-2 sm:h-11" : "h-8 px-1.5")} aria-hidden="true">
      <Skeleton className="size-3.5 rounded-full" />
      <Skeleton className="h-3 flex-1 rounded-[3px]" />
      <Skeleton className="h-3 w-3.5 rounded-[2px]" />
      <Skeleton className="size-4 rounded-[4px]" />
      <Skeleton className="h-2.5 w-5 rounded-[3px]" />
    </div>
  );
}
