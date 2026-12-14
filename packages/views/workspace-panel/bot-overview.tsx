import * as React from "react";
import { ArrowUpDown, Cloud, GitBranch, GitPullRequest, Laptop, MessageSquare } from "lucide-react";
import {
  useBotPRs,
  useBotStack,
  useCaptainCrew,
  useIssues,
  usePrefetchThreadOnHover,
  useTargets,
  type BotStackLayer,
  type Issue,
  type PrefetchThreadOnHover,
  type PullRequestInfo,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  DotGridLoader,
  Skeleton,
  SubagentStatusIndicator,
  TextShimmer,
  cn,
  formatDuration,
  getSubagentStatusText,
  type SubagentTaskStatus,
  ModelLogo,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { ThreadEntityChip, ThreadLinkChip } from "../entities/entity-chips";
import { AppLink } from "../navigation";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import {
  collectThreadTasks,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskResultText,
  isTaskActive,
  type ThreadTaskEntry,
} from "../thread/transcript-model";
import { RecruitPopover, SpawnCrewPopover } from "./crew-popovers";
import {
  botOverviewSections,
  isThreadAwaitingOwner,
  partitionOverviewSubagents,
  partitionOverviewThreads,
  shortModelLabel,
} from "./issue-model";
import {
  CollapsibleGroup,
  IssueStatusIcon,
  PanelIconButton,
  SectionHeader,
} from "./issue-primitives";
import {
  IssueOverviewRow,
  IssueOverviewRowSkeleton,
  type IssueRowContext,
} from "./issue-row";
import { buildStackTrees, layerStateLabel } from "./bot-stack-model";
import { IntegrationsSummarySection } from "./integrations-summary";
import { useBotIdentity } from "./issues-tab";
import {
  effectivePullRequestState,
  recentPullRequests,
  type PullRequestSort,
} from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";

export interface BotOverviewProps {
  botId: string;
  thread?: Thread;
  stream?: ThreadStreamState;
  onOpenIssue: (issue: Issue) => void;
  onOpenSubagent: (taskId: string) => void;
  onNavigateThread?: (threadId: string) => void;
  /** Opens a panel tab (the Integrations summary links to the Integrations view). */
  onOpenTab?: (tab: "integrations") => void;
  className?: string;
}

const IN_PROGRESS_LIMIT = 8;
const COMPLETED_TAIL_LIMIT = 4;

type SectionId = "needs" | "progress" | "threads" | "prs" | "stack" | "subagents";

function prStateClass(pr: PullRequestInfo): string {
  switch (effectivePullRequestState(pr)) {
    case "merged":
      return "text-purple";
    case "closed":
      return "text-destructive";
    case "draft":
      return "text-muted-foreground-2";
    default:
      return "text-success";
  }
}

/** Status dot: blue while running, red when it needs the owner, grey otherwise. */
function ThreadStatusDot({ status }: { status: Thread["status"] }) {
  const needs = isThreadAwaitingOwner(status) || status === "error";
  return (
    <span
      aria-hidden="true"
      className={cn(
        "size-2 shrink-0 rounded-full",
        status === "running"
          ? "bg-[oklch(62%_0.17_250)]"
          : needs
            ? "bg-destructive"
            : "bg-muted-foreground-3/70",
      )}
    />
  );
}

function CrewThreadRow({
  member,
  isCloud,
  prs,
  onNavigate,
  onPrefetch,
}: {
  member: Thread;
  isCloud: boolean;
  prs: readonly PullRequestInfo[];
  onNavigate?: (threadId: string) => void;
  onPrefetch?: PrefetchThreadOnHover;
}) {
  const running = member.status === "running";
  const EnvIcon = isCloud ? Cloud : Laptop;
  const lead = prs[0];
  const modelSlug = shortModelLabel(member.modelKey);

  return (
    <div
      data-slot="bot-crew-row"
      onMouseEnter={() => onPrefetch?.start(member.id)}
      onMouseLeave={() => onPrefetch?.cancel(member.id)}
      className="group/crew flex items-start gap-2 rounded-md px-1.5 py-1.5 transition-colors hover:bg-secondary/50"
    >
      <span className="flex h-[18px] w-3.5 shrink-0 items-center justify-center">
        <MessageSquare
          aria-hidden="true"
          strokeWidth={1.75}
          className="size-3.5 shrink-0 text-muted-foreground-2"
        />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <AppLink
          to={`/threads/${member.id}`}
          onFocus={() => onPrefetch?.start(member.id)}
          onBlur={() => onPrefetch?.cancel(member.id)}
          onClick={(e) => {
            if (onNavigate) {
              e.preventDefault();
              onNavigate(member.id);
            }
          }}
          className={cn(
            "truncate text-label text-foreground/90 outline-none group-hover/crew:text-foreground",
            isThreadAwaitingOwner(member.status) && "font-semibold text-foreground",
          )}
        >
          {member.title || "Untitled thread"}
        </AppLink>
        <div className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground-2">
          <span
            className="inline-flex shrink-0 items-center"
            title={isCloud ? "Cloud machine" : "Local"}
          >
            <EnvIcon aria-label={isCloud ? "Cloud machine" : "Local"} className="size-3 text-muted-foreground-2" />
          </span>
          <span className="text-muted-foreground-3">·</span>
          {modelSlug && (
            <>
              <span className="inline-flex min-w-0 items-center gap-1">
                <ModelLogo
                  model={member.modelKey}
                  size={12}
                  mono
                  className="shrink-0 opacity-80"
                />
                <span className="truncate">{modelSlug}</span>
              </span>
              <span className="text-muted-foreground-3">·</span>
            </>
          )}
          {member.code && (
            <>
              <ThreadEntityChip
                thread={member}
                showLiveStatus={false}
                hideIcon
                onNavigateThread={onNavigate}
                className="mx-0 shrink-0 px-0.5 py-0 font-mono text-[11px]"
              />
              <span className="text-muted-foreground-3">·</span>
            </>
          )}
          <span className="shrink-0 tabular-nums">{formatRelativeTime(member.lastActivityAt)}</span>
          {prs.length > 0 && lead && (
            <>
              <span className="text-muted-foreground-3">·</span>
              <span className="inline-flex shrink-0 items-center gap-0.5 tabular-nums">
                <GitPullRequest className={cn("size-3", prStateClass(lead))} aria-hidden="true" />
                {prs.length} PR{prs.length === 1 ? "" : "s"}
              </span>
            </>
          )}
        </div>
      </div>
      <span className="flex h-[18px] w-7 shrink-0 items-center justify-end gap-1.5">
        {running && <DotGridLoader size={10} label="Working" className="text-foreground/70" />}
        <ThreadStatusDot status={member.status} />
      </span>
    </div>
  );
}

function CrewThreadRowSkeleton() {
  return (
    <div className="flex items-start gap-2 px-1.5 py-1.5" aria-hidden="true">
      <Skeleton className="mt-0.5 size-3.5 rounded-[3px]" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
        <Skeleton className="h-3 w-3/5 rounded-[3px]" />
        <Skeleton className="h-2.5 w-1/2 rounded-[3px]" />
      </div>
      <Skeleton className="mt-1 size-2 rounded-full" />
    </div>
  );
}

/** Same footprint as the Needs-you section (header bar + one row) while its data loads. */
function NeedsYouSectionSkeleton() {
  return (
    <section
      data-section="needs-you"
      data-loading="true"
      aria-hidden="true"
      className="flex flex-col gap-0.5"
    >
      <div className="flex h-8 shrink-0 items-center gap-1.5 rounded-lg bg-secondary/65 pr-1 pl-2.5">
        <Skeleton className="h-3 w-16 rounded-[3px]" />
        <Skeleton className="h-3 w-4 rounded-[3px]" />
      </div>
      <div className="flex flex-col">
        <IssueOverviewRowSkeleton />
      </div>
    </section>
  );
}

/** One layer of the crew stack: branch (indented under its parent), crew code and restack state. */
function StackLayerRow({
  layer,
  depth,
  onNavigate,
  onPrefetch,
}: {
  layer: BotStackLayer;
  depth: number;
  onNavigate?: (threadId: string) => void;
  onPrefetch?: PrefetchThreadOnHover;
}) {
  const threadId = layer.threadId;
  const title = [
    layer.threadTitle,
    layer.parent ? `stacked on ${layer.parent}` : "",
    `${layer.ahead} ahead, ${layer.behind} behind`,
    layer.needsRestack ? "parent moved: needs `ton prs restack`" : "",
  ]
    .filter(Boolean)
    .join("\n");
  const rowClass = "flex min-w-0 items-center gap-1.5 rounded-md py-1 pr-1.5 transition-colors";
  const style = { paddingLeft: `${8 + depth * 12}px` };
  if (!threadId) {
    return (
      <div title={title} className={rowClass} style={style}>
        <span aria-hidden="true" className="shrink-0 font-mono text-[11px] text-muted-foreground-3">
          └
        </span>
        <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground/90">
          {layer.branch}
        </span>
        <span
          className={cn(
            "shrink-0 text-micro tabular-nums",
            layer.needsRestack ? "text-warning-fg" : "text-muted-foreground-2",
          )}
        >
          {layerStateLabel(layer)}
        </span>
      </div>
    );
  }
  return (
    <div
      title={title}
      style={style}
      onMouseEnter={() => onPrefetch?.start(threadId)}
      onMouseLeave={() => onPrefetch?.cancel(threadId)}
      className={cn(rowClass, "hover:bg-secondary/50")}
    >
      <span aria-hidden="true" className="shrink-0 font-mono text-[11px] text-muted-foreground-3">
        └
      </span>
      <AppLink
        to={`/threads/${threadId}`}
        onClick={(e) => {
          if (onNavigate) {
            e.preventDefault();
            onNavigate(threadId);
          }
        }}
        className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground/90 outline-none"
      >
        {layer.branch}
      </AppLink>
      {layer.threadCode && (
        <ThreadLinkChip
          threadId={threadId}
          codeLabel={layer.threadCode}
          titleLabel={layer.threadTitle}
          showLiveStatus={false}
          iconSize={11}
          onNavigateThread={onNavigate}
          className="mx-0 shrink-0 px-0.5 py-0 font-mono text-[10.5px]"
        />
      )}
      <span
        className={cn(
          "shrink-0 text-micro tabular-nums",
          layer.needsRestack ? "text-warning-fg" : "text-muted-foreground-2",
        )}
      >
        {layerStateLabel(layer)}
      </span>
    </div>
  );
}

function NeedsYouThreadRow({
  member,
  onNavigate,
  onPrefetch,
}: {
  member: Thread;
  onNavigate?: (threadId: string) => void;
  onPrefetch?: PrefetchThreadOnHover;
}) {
  const label =
    member.status === "awaiting_approval"
      ? "Needs approval"
      : member.status === "awaiting_plan"
        ? "Plan ready for review"
        : "Waiting for your answer";
  return (
    <div
      onMouseEnter={() => onPrefetch?.start(member.id)}
      onMouseLeave={() => onPrefetch?.cancel(member.id)}
      className="flex items-start gap-2 rounded-md px-1.5 py-1.5 transition-colors hover:bg-secondary/50"
    >
      <span className="flex h-[18px] items-center">
        <IssueStatusIcon status="needs_you" size={14} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <AppLink
          to={`/threads/${member.id}`}
          onFocus={() => onPrefetch?.start(member.id)}
          onBlur={() => onPrefetch?.cancel(member.id)}
          onClick={(e) => {
            if (onNavigate) {
              e.preventDefault();
              onNavigate(member.id);
            }
          }}
          className="truncate text-label font-semibold text-foreground outline-none"
        >
          {member.title || "Untitled thread"}
        </AppLink>
        <div className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground-2">
          {member.code && (
            <>
              <ThreadEntityChip
                thread={member}
                showLiveStatus={false}
                iconSize={12}
                onNavigateThread={onNavigate}
                className="mx-0 shrink-0 px-0.5 py-0 font-mono text-[11px]"
              />
              <span className="text-muted-foreground-3">·</span>
            </>
          )}
          <span className="truncate">{label}</span>
        </div>
      </div>
      <span className="shrink-0 pt-0.5 text-micro text-muted-foreground-3 tabular-nums">
        {formatRelativeTime(member.lastActivityAt)}
      </span>
    </div>
  );
}

function resolveOverviewSubagentStatus(
  entry: ThreadTaskEntry,
  stream: ThreadStreamState | undefined,
): SubagentTaskStatus {
  const turn = stream?.turnsById[entry.turnId];
  const stopped =
    Boolean(turn) &&
    stream?.activeTurnId !== turn?.id &&
    (turn?.status === "cancelled" || turn?.status === "failed") &&
    isTaskActive(entry.task);
  return stopped ? "stopped" : entry.task.status;
}

function subagentTimestampMs(entry: ThreadTaskEntry): number {
  const raw = entry.task.completedAt || entry.updatedAt || entry.task.startedAt;
  if (!raw) return 0;
  const parsed = Date.parse(raw);
  return Number.isNaN(parsed) ? 0 : parsed;
}

function OverviewSubagentRow({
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
  const duration = getTaskDurationMs(entry.task);
  const excerpt =
    entry.task.error?.trim().split("\n")[0] ||
    getTaskResultText(entry.task)?.trim().split("\n")[0] ||
    getSubagentStatusText(status);

  return (
    <button
      type="button"
      onClick={() => onOpenSubagent(entry.task.taskId)}
      className="flex w-full cursor-pointer items-start gap-2 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50"
    >
      <span className="flex h-[18px] w-3.5 shrink-0 items-center justify-center">
        {running ? (
          <DotGridLoader size={11} label="Working" className="text-foreground/75" />
        ) : (
          <SubagentStatusIndicator status={status} size={12} />
        )}
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label text-foreground/90">
          {getSubagentDisplayName(entry.task, index)}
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
      {duration !== undefined && (
        <span className="shrink-0 pt-0.5 text-micro text-muted-foreground-3 tabular-nums">
          {formatDuration(duration)}
        </span>
      )}
    </button>
  );
}

export function BotOverview({
  botId,
  thread,
  stream,
  onOpenIssue,
  onOpenSubagent,
  onNavigateThread,
  onOpenTab,
  className,
}: BotOverviewProps): React.JSX.Element {
  const [collapsed, setCollapsed] = React.useState<Set<SectionId>>(() => new Set());
  const [showAllProgress, setShowAllProgress] = React.useState(false);
  const [showAllCompletedThreads, setShowAllCompletedThreads] = React.useState(false);
  const [showAllCompletedSubagents, setShowAllCompletedSubagents] = React.useState(false);
  const [prSort, setPrSort] = React.useState<PullRequestSort>("status");

  const issuesQuery = useIssues({ captainId: botId, limit: 250 });
  const crewQuery = useCaptainCrew(botId, { refetchInterval: 5_000 });
  const prsQuery = useBotPRs(botId);
  const stackQuery = useBotStack(botId);
  const targetsQuery = useTargets();
  const prefetchThread = usePrefetchThreadOnHover();

  const bot = useBotIdentity(botId, thread, true);
  const crewList = React.useMemo(() => crewQuery.data ?? [], [crewQuery.data]);
  const crewLookup = React.useMemo(() => new Map(crewList.map((t) => [t.id, t])), [crewList]);
  const partitionedThreads = React.useMemo(
    () => partitionOverviewThreads(crewList),
    [crewList],
  );
  const cloudTargetIds = React.useMemo(() => {
    const set = new Set<string>();
    for (const t of targetsQuery.data ?? []) {
      if (t.machineId || t.kind === "docker") set.add(t.id);
    }
    return set;
  }, [targetsQuery.data]);

  const issues = React.useMemo(() => issuesQuery.data ?? [], [issuesQuery.data]);
  const sections = React.useMemo(() => botOverviewSections(issues, crewList), [issues, crewList]);
  const pullRequests = React.useMemo(() => prsQuery.data?.pullRequests ?? [], [prsQuery.data]);
  // Overview is "recent activity": open PRs plus anything merged/closed in the last 24 h. The
  // Pull requests tab keeps the full list.
  const recentPRs = React.useMemo(() => recentPullRequests(pullRequests), [pullRequests]);
  const prsByThread = React.useMemo(() => {
    const map = new Map<string, PullRequestInfo[]>();
    for (const pr of pullRequests) {
      for (const id of pr.matchedThreadIds ?? []) {
        const list = map.get(id) ?? [];
        list.push(pr);
        map.set(id, list);
      }
    }
    return map;
  }, [pullRequests]);

  const stackTrees = React.useMemo(
    () => buildStackTrees(stackQuery.data?.layers ?? []),
    [stackQuery.data],
  );
  const stackLayerCount = stackTrees.reduce((n, t) => n + t.rows.length, 0);

  const subagentEntries = React.useMemo(() => {
    const raw = collapseSubagentLineages(
      collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"),
    );
    const enriched = raw.map((entry, idx) => {
      const status = resolveOverviewSubagentStatus(entry, stream);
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

  const rowCtx: IssueRowContext = React.useMemo(
    () => ({ bot, crew: crewLookup, onOpenIssue, onNavigateThread }),
    [bot, crewLookup, onOpenIssue, onNavigateThread],
  );

  const toggle = (id: SectionId) =>
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  const issuesLoading = issuesQuery.isLoading;
  const crewLoading = crewQuery.isLoading;
  const needsYouCount = sections.needsYouIssues.length + sections.needsYouThreads.length;
  const progressVisible = showAllProgress
    ? sections.inProgress
    : sections.inProgress.slice(0, IN_PROGRESS_LIMIT);
  const progressHidden = sections.inProgress.length - progressVisible.length;

  const visibleCompletedThreads = showAllCompletedThreads
    ? partitionedThreads.completed
    : partitionedThreads.completed.slice(0, COMPLETED_TAIL_LIMIT);
  const hiddenCompletedThreads =
    partitionedThreads.completed.length - visibleCompletedThreads.length;

  const visibleCompletedSubagents = showAllCompletedSubagents
    ? subagentEntries.completed
    : subagentEntries.completed.slice(0, COMPLETED_TAIL_LIMIT);
  const hiddenCompletedSubagents =
    subagentEntries.completed.length - visibleCompletedSubagents.length;

  return (
    <div data-slot="bot-overview" className={cn("flex flex-col gap-3 px-3 py-3", className)}>
      {/* Needs you — skeleton while issues or crew load; hidden once loaded data is empty */}
      {(issuesLoading || crewLoading) && <NeedsYouSectionSkeleton />}
      {!issuesLoading && !crewLoading && needsYouCount > 0 && (
        <section data-section="needs-you" className="flex flex-col gap-0.5">
          <SectionHeader
            label="Needs you"
            count={needsYouCount}
            open={!collapsed.has("needs")}
            onToggle={() => toggle("needs")}
          />
          <CollapsibleGroup open={!collapsed.has("needs")}>
            <div className="flex flex-col pt-0.5">
              {sections.needsYouIssues.map((issue) => (
                <IssueOverviewRow key={issue.id} issue={issue} ctx={rowCtx} />
              ))}
              {sections.needsYouThreads.map((member) => (
                <NeedsYouThreadRow
                  key={member.id}
                  member={member}
                  onNavigate={onNavigateThread}
                  onPrefetch={prefetchThread}
                />
              ))}
            </div>
          </CollapsibleGroup>
        </section>
      )}

      {/* In progress */}
      <section data-section="in-progress" className="flex flex-col gap-0.5">
        <SectionHeader
          label="In progress"
          count={issuesLoading ? null : sections.inProgress.length}
          open={!collapsed.has("progress")}
          onToggle={() => toggle("progress")}
        />
        <CollapsibleGroup open={!collapsed.has("progress")}>
          <div className="flex flex-col pt-0.5">
            {issuesLoading ? (
              Array.from({ length: 2 }, (_, i) => <IssueOverviewRowSkeleton key={i} />)
            ) : sections.inProgress.length === 0 ? (
              <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
                Nothing in progress.
              </p>
            ) : (
              <>
                {progressVisible.map((issue) => (
                  <IssueOverviewRow key={issue.id} issue={issue} ctx={rowCtx} />
                ))}
                {(progressHidden > 0 || showAllProgress) &&
                  sections.inProgress.length > IN_PROGRESS_LIMIT && (
                    <button
                      type="button"
                      onClick={() => setShowAllProgress((v) => !v)}
                      className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-caption font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                    >
                      {showAllProgress ? "Show less" : `Show ${progressHidden} more`}
                    </button>
                  )}
              </>
            )}
          </div>
        </CollapsibleGroup>
      </section>

      {/* Threads — active/running/needs-you first, completed tail neatly behind */}
      <section data-section="threads" className="flex flex-col gap-0.5">
        <SectionHeader
          label="Threads"
          count={crewLoading ? null : crewList.length}
          open={!collapsed.has("threads")}
          onToggle={() => toggle("threads")}
          actions={
            <>
              <RecruitPopover captainId={botId} crew={crewList} iconOnly />
              <SpawnCrewPopover
                captainId={botId}
                botThread={thread}
                onSpawned={onNavigateThread}
                iconOnly
              />
            </>
          }
        />
        <CollapsibleGroup open={!collapsed.has("threads")}>
          <div className="flex flex-col pt-0.5">
            {crewLoading ? (
              Array.from({ length: 2 }, (_, i) => <CrewThreadRowSkeleton key={i} />)
            ) : crewList.length === 0 ? (
              <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
                No crew threads yet. Spawn one or recruit an existing thread.
              </p>
            ) : (
              <>
                {partitionedThreads.active.map((member) => (
                  <CrewThreadRow
                    key={member.id}
                    member={member}
                    isCloud={cloudTargetIds.has(member.targetId)}
                    prs={prsByThread.get(member.id) ?? []}
                    onNavigate={onNavigateThread}
                    onPrefetch={prefetchThread}
                  />
                ))}

                {visibleCompletedThreads.map((member) => (
                  <CrewThreadRow
                    key={member.id}
                    member={member}
                    isCloud={cloudTargetIds.has(member.targetId)}
                    prs={prsByThread.get(member.id) ?? []}
                    onNavigate={onNavigateThread}
                    onPrefetch={prefetchThread}
                  />
                ))}

                {(hiddenCompletedThreads > 0 || showAllCompletedThreads) &&
                  partitionedThreads.completed.length > COMPLETED_TAIL_LIMIT && (
                    <button
                      type="button"
                      onClick={() => setShowAllCompletedThreads((v) => !v)}
                      className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                    >
                      {showAllCompletedThreads
                        ? "Show less"
                        : `Show ${hiddenCompletedThreads} more`}
                    </button>
                  )}
              </>
            )}
          </div>
        </CollapsibleGroup>
      </section>

      {/* Pull requests */}
      <section data-section="pull-requests" className="flex flex-col gap-1">
        <SectionHeader
          label="Pull requests"
          count={prsQuery.isLoading ? null : recentPRs.length}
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
          <PRStacksSection
            hideHeader
            sort={prSort}
            pullRequests={recentPRs}
            isLoading={prsQuery.isLoading}
            error={prsQuery.error}
            onRetry={() => void prsQuery.refetch()}
            emptyMessage="No recent pull requests"
          />
        </CollapsibleGroup>
      </section>

      {/* Integrations — one summary line per connected chat app; absent when nothing is connected */}
      <IntegrationsSummarySection botId={botId} onOpen={() => onOpenTab?.("integrations")} />

      {/* Stack — crew branches stacked on each other (git layers); last, so loading never shifts sections above */}
      {stackLayerCount > 0 && (
        <section data-section="stack" className="flex flex-col gap-0.5">
          <SectionHeader
            label="Stack"
            count={stackLayerCount}
            open={!collapsed.has("stack")}
            onToggle={() => toggle("stack")}
          />
          <CollapsibleGroup open={!collapsed.has("stack")}>
            <div className="flex flex-col gap-1.5 pt-0.5">
              {stackTrees.map((tree) => (
                <div key={tree.base} className="flex flex-col">
                  <span className="flex items-center gap-1.5 px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground-2">
                    <GitBranch className="size-3 shrink-0" aria-hidden="true" />
                    <span className="truncate">{tree.base}</span>
                  </span>
                  {tree.rows.map(({ layer, depth }) => (
                    <StackLayerRow
                      key={layer.branch}
                      layer={layer}
                      depth={depth}
                      onNavigate={onNavigateThread}
                      onPrefetch={prefetchThread}
                    />
                  ))}
                </div>
              ))}
            </div>
          </CollapsibleGroup>
        </section>
      )}

      {/* Subagents — active first, completed tail behind; only shown when the captain launched some */}
      {subagentEntries.ordered.length > 0 && (
        <section data-section="subagents" className="flex flex-col gap-0.5">
          <SectionHeader
            label="Subagents"
            count={subagentEntries.ordered.length}
            open={!collapsed.has("subagents")}
            onToggle={() => toggle("subagents")}
          />
          <CollapsibleGroup open={!collapsed.has("subagents")}>
            <div className="flex flex-col pt-0.5">
              {subagentEntries.active.map((item) => (
                <OverviewSubagentRow
                  key={item.entry.blockId}
                  entry={item.entry}
                  index={item.index}
                  status={item.status}
                  onOpenSubagent={onOpenSubagent}
                />
              ))}
              {subagentEntries.completed.length > 0 && (
                <>
                  {visibleCompletedSubagents.map((item) => (
                    <OverviewSubagentRow
                      key={item.entry.blockId}
                      entry={item.entry}
                      index={item.index}
                      status={item.status}
                      onOpenSubagent={onOpenSubagent}
                    />
                  ))}
                  {(hiddenCompletedSubagents > 0 || showAllCompletedSubagents) &&
                    subagentEntries.completed.length > COMPLETED_TAIL_LIMIT && (
                      <button
                        type="button"
                        onClick={() => setShowAllCompletedSubagents((v) => !v)}
                        className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                      >
                        {showAllCompletedSubagents
                          ? "Show less"
                          : `Show ${hiddenCompletedSubagents} more`}
                      </button>
                    )}
                </>
              )}
            </div>
          </CollapsibleGroup>
        </section>
      )}
    </div>
  );
}
