import * as React from "react";
import { ArrowRight, ArrowUpDown } from "lucide-react";
import {
  isWorkstream,
  useIssue,
  useIssues,
  useThreadPRs,
  type Flow,
  type Issue,
  type PullRequestInfo,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  SubagentStatusIndicator,
  TextShimmer,
  cn,
  formatDuration,
  getSubagentStatusText,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { extractCreatedPullRequestRefsFromBlocks } from "../git/pr-refs";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import {
  collectThreadTasks,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskResultText,
  isTaskActive,
  type ThreadTaskEntry,
} from "../thread/transcript-model";
import { BotOverview } from "./bot-overview";
import { WorkstreamOverviewHeader } from "../workstreams/workstream-overview";
import { partitionOverviewSubagents } from "./issue-model";
import {
  CollapsibleGroup,
  IssueStatusIcon,
  PanelIconButton,
  SectionHeader,
} from "./issue-primitives";
import type { PullRequestSort } from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";
import { collectThreadPullRequests, orderThreadIssues } from "./thread-context-model";
import { ThreadContextSection } from "./thread-context-section";
import type { IssueTabRef, WorkspacePanelTab } from "./workspace-panel-store";

export { RecruitPopover, SpawnCrewPopover } from "./crew-popovers";

export interface PendingNeedsYou {
  kind: "approval" | "question" | "plan";
  label: string;
  onJump?: () => void;
}

export interface OverviewTabProps {
  threadId: string;
  thread?: Thread;
  /** Target-validated working directory for the file tree & git status. */
  cwd?: string;
  /** Directory the file tree browses (project checkout on a shared machine). Defaults to cwd. */
  filesCwd?: string;
  isBot: boolean;
  stream?: ThreadStreamState;
  pendingNeedsYou?: PendingNeedsYou | null;
  onOpenTab: (tab: WorkspacePanelTab) => void;
  onOpenBotFile: (path: string) => void;
  onOpenSubagent: (taskId: string) => void;
  /** Opens an issue as its own panel tab (captain Overview rows). */
  onOpenIssue?: (issue: Issue) => void;
  /** Opens an issue tab from a bare ref (a flow step's issue: id and code only). */
  onOpenIssueTab?: (issue: IssueTabRef) => void;
  onOpenWorkspaceFile?: (path: string) => void;
  onOpenWorkspaceChanges?: () => void;
  onOpenWorkspaceFiles?: () => void;
  onNavigateThread?: (threadId: string) => void;
  /** Captain Overview: open the Flows tab on one request (and step). */
  onOpenFlow?: (flowCode?: string, stepKey?: string) => void;
  /** Open the Outcomes tab (optionally on one outcome). */
  onOpenOutcome?: (outcomeRef?: string) => void;
  /** Open the Drive tab (optionally on one file's preview). */
  onOpenDrive?: (path?: string) => void;
  onJumpToRequest?: (flow: Flow) => void;
  className?: string;
}

const COMPLETED_SUBAGENTS_LIMIT = 4;

type ThreadSectionId = "needs" | "subagents" | "prs";

function resolveSubagentStatus(
  entry: ThreadTaskEntry,
  stream: ThreadStreamState | undefined,
): SubagentTaskStatus {
  const turn = stream?.turnsById[entry.turnId];
  const settledAbnormally =
    Boolean(turn) &&
    stream?.activeTurnId !== turn?.id &&
    (turn?.status === "cancelled" || turn?.status === "failed");
  if (settledAbnormally && isTaskActive(entry.task)) {
    return "stopped";
  }
  return entry.task.status;
}

function subagentTimestampMs(entry: ThreadTaskEntry): number {
  const raw = entry.task.completedAt || entry.updatedAt || entry.task.startedAt;
  if (!raw) return 0;
  const parsed = Date.parse(raw);
  return Number.isNaN(parsed) ? 0 : parsed;
}

/* -------------------------------------------------------------------------- */
/* Overview Tab                                                               */
/* -------------------------------------------------------------------------- */

/** Captains get the issue/crew/PR-focused BotOverview; ordinary threads keep the thread overview. */
export function OverviewTab(props: OverviewTabProps): React.JSX.Element {
  if (props.isBot && isWorkstream(props.thread)) {
    // A workstream (TON-228): People starts the Overview, followed by shared captain sections
    // and Drive. The Goal card and Outcomes tab stay out of this view.
    return (
      <BotOverview
        botId={props.threadId}
        thread={props.thread}
        stream={props.stream}
        onOpenIssue={props.onOpenIssue ?? (() => undefined)}
        onOpenIssueTab={props.onOpenIssueTab}
        onOpenSubagent={props.onOpenSubagent}
        onNavigateThread={props.onNavigateThread}
        onOpenTab={props.onOpenTab}
        onOpenFlow={props.onOpenFlow}
        onJumpToRequest={props.onJumpToRequest}
        hideOutcomes
        hideIntegrations
        header={
          <WorkstreamOverviewHeader
            workstreamId={props.threadId}
            includeDrive={false}
            onOpenDrive={() => (props.onOpenDrive ? props.onOpenDrive() : props.onOpenTab?.("drive"))}
          />
        }
        className={props.className}
      />
    );
  }
  if (props.isBot) {
    return (
      <BotOverview
        botId={props.threadId}
        thread={props.thread}
        stream={props.stream}
        onOpenIssue={props.onOpenIssue ?? (() => undefined)}
        onOpenIssueTab={props.onOpenIssueTab}
        onOpenSubagent={props.onOpenSubagent}
        onNavigateThread={props.onNavigateThread}
        onOpenTab={props.onOpenTab}
        onOpenFlow={props.onOpenFlow}
        onOpenOutcome={props.onOpenOutcome}
        onOpenDrive={props.onOpenDrive}
        onJumpToRequest={props.onJumpToRequest}
        className={props.className}
      />
    );
  }
  return <ThreadOverview {...props} />;
}

function ThreadSubagentRow({
  entry,
  index,
  status,
  onOpenSubagent,
}: {
  entry: ThreadTaskEntry;
  index: number;
  status: SubagentTaskStatus;
  onOpenSubagent: (taskId: string) => void;
}) {
  const running = status === "running" || status === "waiting";
  const name = getSubagentDisplayName(entry.task, index);
  const duration = getTaskDurationMs(entry.task);
  const excerpt =
    entry.task.error?.trim().split("\n")[0] ||
    getTaskResultText(entry.task)?.trim().split("\n")[0] ||
    getSubagentStatusText(status);

  return (
    <Button variant="ghost"
      type="button"
      onClick={() => onOpenSubagent(entry.task.taskId)}
      className="group/sub flex w-full cursor-pointer items-start gap-2 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50"
    >
      <span className="mt-0.5 shrink-0">
        {running ? (
          <DotGridLoader size={11} label="Working" className="text-foreground/75" />
        ) : (
          <SubagentStatusIndicator status={status} size={12} />
        )}
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-baseline justify-between gap-2">
          <span
            className={cn(
              "truncate text-label",
              running ? "font-medium text-foreground" : "text-foreground/90",
            )}
          >
            {name}
          </span>
          {duration !== undefined && (
            <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
              {formatDuration(duration)}
            </span>
          )}
        </span>
        {excerpt && (
          <span
            className={cn(
              "truncate text-caption",
              status === "error" ? "text-destructive" : "text-muted-foreground-2",
            )}
          >
            {running ? <TextShimmer tone="tertiary">{excerpt}</TextShimmer> : excerpt}
          </span>
        )}
      </span>
    </Button>
  );
}

function ThreadOverview({
  threadId,
  thread,
  stream,
  pendingNeedsYou,
  onOpenTab,
  onOpenSubagent,
  onOpenIssue,
  className,
}: OverviewTabProps): React.JSX.Element {
  const [collapsed, setCollapsed] = React.useState<Set<ThreadSectionId>>(() => new Set());
  const [showAllCompleted, setShowAllCompleted] = React.useState(false);
  const [prSort, setPrSort] = React.useState<PullRequestSort>("status");

  const toggle = (id: ThreadSectionId) =>
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  const threadPRsQuery = useThreadPRs(threadId);
  // Issues assigned to or linking this thread (server: issues.assigned_thread_id + issue_links).
  const issuesQuery = useIssues({ threadId, limit: 50 });
  const issues = React.useMemo(
    () => orderThreadIssues(issuesQuery.data ?? [], threadId),
    [issuesQuery.data, threadId],
  );
  const primaryIssue = issues[0];
  const parentIssueQuery = useIssue(primaryIssue?.parentIssueId, { staleTime: 30_000 });

  const subagents = React.useMemo(() => {
    const raw = collapseSubagentLineages(
      collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"),
    );
    const enriched = raw.map((entry, idx) => {
      const status = resolveSubagentStatus(entry, stream);
      return {
        entry,
        index: idx,
        status,
        active: status === "running" || status === "waiting",
        timestampMs: subagentTimestampMs(entry),
      };
    });
    return partitionOverviewSubagents(enriched, (item) => ({
      active: item.active,
      timestampMs: item.timestampMs,
    }));
  }, [stream]);

  const createdPrRefs = React.useMemo(() => {
    if (!stream) return [];
    const blocks = stream.blockOrder
      .map((id) => stream.blocksById[id])
      .filter((b): b is NonNullable<typeof b> => Boolean(b));
    return extractCreatedPullRequestRefsFromBlocks(blocks);
  }, [stream]);

  // Only this thread's PRs: its branch PR, PRs it opened, PRs linked to its issues. The repo's
  // other recent PRs (`threadPRsQuery.data.pullRequests`) only fill in state and titles.
  const pullRequests = React.useMemo<PullRequestInfo[]>(
    () =>
      collectThreadPullRequests({
        branchPr: threadPRsQuery.data?.branchPr,
        transcriptRefs: createdPrRefs,
        issues,
        repoPRs: threadPRsQuery.data?.pullRequests,
      }),
    [threadPRsQuery.data, createdPrRefs, issues],
  );

  const prsLoading = threadPRsQuery.isLoading || issuesQuery.isLoading;
  const prsError =
    pullRequests.length === 0 ? (threadPRsQuery.error ?? issuesQuery.error) : null;

  const inferredThreadNeedsYou: PendingNeedsYou | null = React.useMemo(() => {
    if (pendingNeedsYou) return pendingNeedsYou;
    if (!thread) return null;
    if (thread.status === "awaiting_approval") {
      return { kind: "approval", label: "Waiting for tool approval" };
    }
    if (thread.status === "awaiting_question") {
      return { kind: "question", label: "Waiting for your answer" };
    }
    if (thread.status === "awaiting_plan") {
      return { kind: "plan", label: "Plan ready for review" };
    }
    return null;
  }, [pendingNeedsYou, thread]);

  const visibleCompletedSubagents = showAllCompleted
    ? subagents.completed
    : subagents.completed.slice(0, COMPLETED_SUBAGENTS_LIMIT);
  const hiddenCompletedSubagents =
    subagents.completed.length - visibleCompletedSubagents.length;

  return (
    <div
      data-slot="workspace-overview-tab"
      className={cn("flex flex-col gap-3 px-3 py-3", className)}
    >
      {/* 0. Context: the captain this thread is crew of and the issue(s) it works on */}
      <ThreadContextSection
        threadId={threadId}
        thread={thread}
        issues={issues}
        issuesLoading={issuesQuery.isLoading}
        parentIssue={parentIssueQuery.data?.issue}
        parentIssueLoading={parentIssueQuery.isLoading}
        onOpenIssue={onOpenIssue}
        onOpenIssuesTab={() => onOpenTab("issues")}
      />

      {/* 1. Needs you */}
      {inferredThreadNeedsYou && (
        <section data-slot="needs-you-strip" data-section="needs-you" className="flex flex-col gap-0.5">
          <SectionHeader
            label="Needs you"
            count={1}
            open={!collapsed.has("needs")}
            onToggle={() => toggle("needs")}
          />
          <CollapsibleGroup open={!collapsed.has("needs")}>
            <div className="flex items-center justify-between gap-2 rounded-md px-1.5 py-1.5 transition-colors hover:bg-secondary/50">
              <span className="flex min-w-0 items-center gap-2 text-label font-medium text-foreground">
                <IssueStatusIcon status="needs_you" size={14} />
                <span className="truncate">{inferredThreadNeedsYou.label}</span>
              </span>
              {inferredThreadNeedsYou.onJump && (
                <Button variant="ghost"
                  type="button"
                  onClick={inferredThreadNeedsYou.onJump}
                  className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-micro font-medium text-foreground transition-colors hover:bg-secondary"
                >
                  <span>Jump</span>
                  <ArrowRight className="size-3" />
                </Button>
              )}
            </div>
          </CollapsibleGroup>
        </section>
      )}

      {/* 2. Pull requests — this thread's only: open/draft first, merged/closed behind */}
      <section data-section="pull-requests" className="flex flex-col gap-1">
        <SectionHeader
          label="Pull requests"
          count={prsLoading ? null : pullRequests.length}
          open={!collapsed.has("prs")}
          onToggle={() => toggle("prs")}
          actions={
            <PanelIconButton
              aria-label={prSort === "status" ? "Sorted by status" : "Sorted by most recent"}
              title={
                prSort === "status"
                  ? "Sorted by status — switch to recent"
                  : "Sorted by recent — switch to status"
              }
              active={prSort === "recent"}
              onClick={() => setPrSort((s) => (s === "status" ? "recent" : "status"))}
            >
              <ArrowUpDown />
            </PanelIconButton>
          }
        />
        <CollapsibleGroup open={!collapsed.has("prs")}>
          {!prsLoading && !prsError && pullRequests.length === 0 ? (
            <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
              No pull requests for this thread yet.
            </p>
          ) : (
            <PRStacksSection
              hideHeader
              sort={prSort}
              pullRequests={pullRequests}
              isLoading={prsLoading}
              skeletonCount={1}
              error={prsError}
              onRetry={() => {
                void threadPRsQuery.refetch();
                void issuesQuery.refetch();
              }}
            />
          )}
        </CollapsibleGroup>
      </section>
      {/* 3. Subagents — active first, recently completed behind */}
      <section data-slot="thread-subagents-section" data-section="subagents" className="flex flex-col gap-0.5">
        <SectionHeader
          label="Subagents"
          count={subagents.ordered.length}
          open={!collapsed.has("subagents")}
          onToggle={() => toggle("subagents")}
          actions={
            subagents.ordered.length > 0 ? (
              <Button variant="ghost"
                type="button"
                onClick={() => onOpenTab("subagent")}
                className="cursor-pointer rounded-md px-1.5 py-0.5 text-micro text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
              >
                Inspect all
              </Button>
            ) : undefined
          }
        />
        <CollapsibleGroup open={!collapsed.has("subagents")}>
          <div className="flex flex-col pt-0.5">
            {subagents.ordered.length === 0 ? (
              <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
                No subagents launched in this thread yet.
              </p>
            ) : (
              <>
                {subagents.active.map((item) => (
                  <ThreadSubagentRow
                    key={item.entry.blockId}
                    entry={item.entry}
                    index={item.index}
                    status={item.status}
                    onOpenSubagent={onOpenSubagent}
                  />
                ))}

                {subagents.completed.length > 0 && (
                  <>
                    {visibleCompletedSubagents.map((item) => (
                      <ThreadSubagentRow
                        key={item.entry.blockId}
                        entry={item.entry}
                        index={item.index}
                        status={item.status}
                        onOpenSubagent={onOpenSubagent}
                      />
                    ))}
                    {(hiddenCompletedSubagents > 0 || showAllCompleted) &&
                      subagents.completed.length > COMPLETED_SUBAGENTS_LIMIT && (
                        <Button variant="ghost"
                          type="button"
                          onClick={() => setShowAllCompleted((v) => !v)}
                          className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                        >
                          {showAllCompleted
                            ? "Show less"
                            : `Show ${hiddenCompletedSubagents} more`}
                        </Button>
                      )}
                  </>
                )}
              </>
            )}
          </div>
        </CollapsibleGroup>
      </section>

    </div>
  );
}
