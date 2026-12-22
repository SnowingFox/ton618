import * as React from "react";
import { useIsMobile } from "../composer/use-is-mobile";
import { openCrewBeside } from "../entities/open-crew-beside";
import { ArrowUpDown, CalendarClock, Cloud, GitBranch, GitPullRequest, Laptop } from "lucide-react";
import {
  useBotPRs,
  useBotStack,
  useCaptainCrew,
  useCaptainCrewUsage,
  isWorkstream,
  useCaptainMemory,
  useDriveSummary,
  useIssues,
  useThreadLiveStatus,
  usePrefetchThreadOnHover,
  useTargets,
  type BotStackLayer,
  type Flow,
  type Issue,
  type PrefetchThreadOnHover,
  type PullRequestInfo,
  type Thread,
  type ThreadStreamState,
  type ThreadUsageSummary,
  useAutomations,
  type Automation,
} from "@ton618/core";
import {
  Pressable, DotGridLoader,
  DurationRoll,
  Skeleton,
  SubagentStatusIndicator,
  TextShimmer,
  cn,
  formatDuration,
  getSubagentStatusText,
  type SubagentTaskStatus,
  ModelLogo,
} from "@ton618/ui";
import { formatRelativeTime, formatRelativeTimeAgo } from "../common/format";
import { useNow } from "../machines/use-live-ui";
import { formatCompactCost } from "../thread/thread-metrics";
import { crewRowSpend } from "./crew-activity-model";
import { ThreadEntityChip } from "../entities";
import { AppLink } from "../navigation";
import { THREAD_ROW_TITLE_LINE, ThreadGlyph } from "../entities/thread-glyph";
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
import { IssueOverviewRow, IssueOverviewRowSkeleton, type IssueRowContext } from "./issue-row";
import { buildStackTrees, layerStateLabel } from "./bot-stack-model";
import { FlowsSummaryRow } from "./flows-summary";
import { useCaptainFlows } from "./flows-tab";
import { OutcomeNeedsYouRow, OutcomesSummaryRow, useOutcomeDecisions } from "./outcomes-tab";
import { requestFocusTurn } from "../thread/use-focus-turn";
import { IntegrationsSummarySection } from "./integrations-summary";
import { BotSharedContextCards } from "./bot-shared-context-cards";
import { useBotIdentity } from "./issues-tab";
import type { IssueTabRef } from "./workspace-panel-store";
import {
  effectivePullRequestState,
  recentPullRequests,
  type PullRequestSort,
} from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";
import { WorkstreamPinnedIssue, useWorkstreamPinnedIssue } from "./workstream-pinned-issue";
import { overviewSectionsWithoutPinned } from "./workstream-pinned-issue-model";
import {
  BotOverviewSkeleton,
  CrewThreadRowSkeleton,
  NeedsYouSectionSkeleton,
  overviewSectionKeys,
  useOverviewSettling,
} from "./bot-overview-settling";

export interface BotOverviewProps {
  botId: string;
  thread?: Thread;
  stream?: ThreadStreamState;
  onOpenIssue: (issue: Issue) => void;
  /** Opens an issue tab from a bare ref (a flow step's issue). Defaults to `onOpenIssue`'s tab. */
  onOpenIssueTab?: (issue: IssueTabRef) => void;
  onOpenSubagent: (taskId: string) => void;
  onNavigateThread?: (threadId: string) => void;
  /** Opens a panel tab (the Integrations summary links to the Integrations view). */
  onOpenTab?: (tab: "integrations" | "flows" | "drive" | "memory") => void;
  /** Opens the Flows tab on one request (and step). */
  onOpenFlow?: (flowCode?: string, stepKey?: string) => void;
  onOpenOutcome?: (outcomeRef?: string) => void;
  /** Opens the Drive tab (optionally straight to one artifact's preview). */
  onOpenDrive?: (path?: string) => void;
  /** Scrolls to the owner's message a flow answers. */
  onJumpToRequest?: (flow: Flow) => void;
  /** Cards shown above the work (a workstream's Goal, People, Drive, TON-228). */
  header?: React.ReactNode;
  /** Workstreams have no outcomes (TON-228): drop the Outcome summary row. */
  hideOutcomes?: boolean;
  /** Workstreams render their Drive card inside WorkstreamOverviewHeader (TON-228): avoid duplicating it below. */
  hideDrive?: boolean;
  /** Workstreams bind one Lark group in their Overview Chat group card (TON-229): drop the multi-conversation Integrations row. */
  hideIntegrations?: boolean;
  /** A workstream, known from the route before `thread` loads (TON-345): the pinned issue row waits for it. */
  isWorkstream?: boolean;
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

/** Running threads show the dot grid in their leading glyph. Keep a single status mark per row. */
function ThreadStatusDot({ status }: { status: Thread["status"] }) {
  const needs = isThreadAwaitingOwner(status) || status === "error";
  return (
    <span
      aria-hidden="true"
      className={cn(
        "size-2 shrink-0 rounded-full",
        needs ? "bg-destructive" : "bg-muted-foreground-3/70",
      )}
    />
  );
}

/**
 * Meta-line part of a crew row: time worked and cost so far ("· 12m 4s · $3.20"). The time
 * ticks while the thread works; nothing spent yet shows nothing.
 */
function CrewRowSpend({
  member,
  usage,
  running,
}: {
  member: Thread;
  usage: ThreadUsageSummary | undefined;
  running: boolean;
}) {
  const ticking = running && Boolean(usage?.runningSince);
  const now = useNow(1000, ticking);
  const spend = crewRowSpend(usage, running, now, member.totalCostUsd);
  if (spend.workedMs === undefined && spend.costUsd === undefined) return null;
  const cost = spend.costUsd !== undefined ? formatCompactCost(spend.costUsd) : undefined;
  return (
    <>
      <span aria-hidden="true" className="text-muted-foreground-3">·</span>
      <span
        data-slot="crew-spend"
        title={[
          spend.workedMs !== undefined ? `Worked ${formatDuration(spend.workedMs)}` : "",
          cost ? `Cost ${cost}` : "",
        ]
          .filter(Boolean)
          .join(" · ")}
        className="inline-flex shrink-0 items-baseline gap-1 whitespace-nowrap tabular-nums"
      >
        {spend.workedMs !== undefined &&
          (ticking ? <DurationRoll ms={spend.workedMs} /> : <span>{formatDuration(spend.workedMs)}</span>)}
        {spend.workedMs !== undefined && cost && (
          <span aria-hidden="true" className="text-muted-foreground-3">·</span>
        )}
        {cost && <span>{cost}</span>}
      </span>
    </>
  );
}

function CrewThreadRow({
  member,
  usage,
  isCloud,
  prs,
  onNavigate,
  onPrefetch,
}: {
  member: Thread;
  usage?: ThreadUsageSummary;
  isCloud: boolean;
  prs: readonly PullRequestInfo[];
  onNavigate?: (threadId: string) => void;
  onPrefetch?: PrefetchThreadOnHover;
}) {
  const liveStatus = useThreadLiveStatus(member.id, member.status);
  const running = liveStatus === "running";
  const createdTitle = member.createdAt ? `Created ${new Date(member.createdAt).toLocaleString()}` : undefined;
  const EnvIcon = isCloud ? Cloud : Laptop;
  const lead = prs[0];
  const modelSlug = shortModelLabel(member.modelKey);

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
      className="group/crew flex items-start gap-2 rounded-md px-1.5 py-1.5 outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50"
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
        <span className="flex min-w-0 items-center gap-2">
          <span
            className={cn(
              "min-w-0 flex-1 truncate text-label text-foreground/90 group-hover/crew:text-foreground",
              isThreadAwaitingOwner(liveStatus ?? member.status) && "font-semibold text-foreground",
            )}
          >
            {member.title || "Untitled thread"}
          </span>
          {/* One status mark per row: while working the leading glyph is the loader (TON-138) */}
          <span className="flex h-[18px] w-4 shrink-0 items-center justify-end">
            {!running && <ThreadStatusDot status={liveStatus ?? member.status} />}
          </span>
        </span>
        <span className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground-2">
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
              {member.code && <span className="text-muted-foreground-3">·</span>}
            </>
          )}
          {member.code && (
            <span className="shrink-0 font-mono text-[11px] tabular-nums">{member.code}</span>
          )}
          <CrewRowSpend member={member} usage={usage} running={running} />
          {prs.length > 0 && lead && (
            <>
              <span className="text-muted-foreground-3">·</span>
              <span className="inline-flex shrink-0 items-center gap-0.5 tabular-nums">
                <GitPullRequest className={cn("size-3", prStateClass(lead))} aria-hidden="true" />
                {prs.length} PR{prs.length === 1 ? "" : "s"}
              </span>
            </>
          )}
          {/* When the thread was created, bottom-right like the issue rows' age */}
          {member.createdAt && (
            <span
              title={createdTitle}
              className="ml-auto shrink-0 whitespace-nowrap pl-2 text-micro text-muted-foreground-3 tabular-nums"
            >
              created {formatRelativeTimeAgo(member.createdAt)}
            </span>
          )}
        </span>
      </span>
    </ThreadEntityChip>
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
  const inner = (
    <>
      <span aria-hidden="true" className="shrink-0 font-mono text-[11px] text-muted-foreground-3">
        └
      </span>
      <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground/90">
        {layer.branch}
      </span>
      {layer.threadCode && (
        <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums">
          <ThreadGlyph threadId={layer.threadId} size={12} className="mr-1 align-[-2px]" />{layer.threadCode}
        </span>
      )}
      <span
        className={cn(
          "shrink-0 text-micro tabular-nums",
          layer.needsRestack ? "text-warning-fg" : "text-muted-foreground-2",
        )}
      >
        {layerStateLabel(layer)}
      </span>
    </>
  );
  const rowClass = "flex min-w-0 items-center gap-1.5 rounded-md py-1 pr-1.5 transition-colors";
  const style = { paddingLeft: `${8 + depth * 12}px` };
  if (!threadId) {
    return (
      <div title={title} className={rowClass} style={style}>
        {inner}
      </div>
    );
  }
  return (
    <ThreadEntityChip
      variant="reference"
      thread={{ id: threadId, code: layer.threadCode, title: layer.threadTitle }}
      onNavigateThread={onNavigate}
      linkProps={{ style, onMouseEnter: () => onPrefetch?.start(threadId), onMouseLeave: () => onPrefetch?.cancel(threadId) }}
      className={rowClass}
    >
      {inner}
    </ThreadEntityChip>
  );
}

function NeedsYouThreadRow({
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
function NeedsYouAutomationRow({ automation }: { automation: Automation }) {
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
    <Pressable
      type="button"
      onClick={() => onOpenSubagent(entry.task.taskId)}
      className="flex w-full cursor-pointer items-start gap-2 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50"
    >
      <span className="grid h-[1lh] w-3 shrink-0 place-items-center text-label">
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
    </Pressable>
  );
}

export function BotOverview({
  botId,
  thread,
  stream,
  onOpenIssue,
  onOpenIssueTab,
  onOpenSubagent,
  onNavigateThread: onOpenThreadPage,
  onOpenTab,
  onOpenFlow,
  onOpenOutcome,
  onOpenDrive,
  onJumpToRequest,
  header,
  hideOutcomes = false,
  hideDrive = false,
  hideIntegrations = false,
  isWorkstream: isWorkstreamProp,
  className,
}: BotOverviewProps): React.JSX.Element {
  const team = isWorkstreamProp ?? isWorkstream(thread);
  const [collapsed, setCollapsed] = React.useState<Set<SectionId>>(() => new Set());
  const [showAllProgress, setShowAllProgress] = React.useState(false);
  const [showAllCompletedThreads, setShowAllCompletedThreads] = React.useState(false);
  const [showAllCompletedSubagents, setShowAllCompletedSubagents] = React.useState(false);
  const [prSort, setPrSort] = React.useState<PullRequestSort>("status");

  const issuesQuery = useIssues({ captainId: botId, limit: 250 });
  const crewQuery = useCaptainCrew(botId, { refetchInterval: 5_000 });
  const automationsQuery = useAutomations({ captainId: botId });
  // Time worked and cost per crew thread (same query as the captain's usage popover).
  const crewUsageQuery = useCaptainCrewUsage(botId, { refetchInterval: 10_000 });
  const prsQuery = useBotPRs(botId);
  const stackQuery = useBotStack(botId);
  const targetsQuery = useTargets();
  const prefetchThread = usePrefetchThreadOnHover();

  // Flows, Drive and Memory render in their own components; subscribing here (same query keys,
  // shared cache, no extra requests) lets the Overview wait for them before its single swap.
  useCaptainFlows(botId, "active");
  useDriveSummary(botId, { enabled: !hideDrive });
  useCaptainMemory(botId, { limit: 50 });
  const overviewSettling = useOverviewSettling(
    overviewSectionKeys(botId, { integrations: !hideIntegrations, drive: !hideDrive }),
  );

  const bot = useBotIdentity(botId, thread, true);
  const crewList = React.useMemo(() => crewQuery.data ?? [], [crewQuery.data]);
  const crewLookup = React.useMemo(() => new Map(crewList.map((t) => [t.id, t])), [crewList]);
  // The captain's own crew opens beside the chat; a phone has no pane (TON-357).
  const isPhone = useIsMobile();
  const onNavigateThread = (id: string) => (!isPhone && crewLookup.has(id) ? openCrewBeside(botId, id) : onOpenThreadPage?.(id));
  const crewUsage = React.useMemo(() => {
    const map = new Map<string, ThreadUsageSummary>();
    for (const t of crewUsageQuery.data ?? []) {
      if (t.usageSummary) map.set(t.id, t.usageSummary);
    }
    return map;
  }, [crewUsageQuery.data]);
  const partitionedThreads = React.useMemo(
    () => partitionOverviewThreads(crewList),
    [crewList],
  );
  const cloudTargetIds = React.useMemo(() => {
    const set = new Set<string>();
    for (const t of targetsQuery.data ?? []) {
      if (t.machineId || t.kind === "docker" || t.kind === "cloud") set.add(t.id);
    }
    return set;
  }, [targetsQuery.data]);
  // A crew thread runs on Cloud when it is in a cloud sandbox (`runOn`, whose target GET /targets
  // hides) or on a cloud machine: it shows the cloud glyph, never a laptop (TON-228 review).
  const runsOnCloud = React.useCallback(
    (t: Thread) => t.runOn === "cloud" || cloudTargetIds.has(t.targetId),
    [cloudTargetIds],
  );

  const issues = React.useMemo(() => issuesQuery.data ?? [], [issuesQuery.data]);
  const pinned = useWorkstreamPinnedIssue(team, botId, issues, issuesQuery.isLoading); // TON-342: by id when off the page
  const sections = React.useMemo(() => overviewSectionsWithoutPinned(issues, crewList, pinned.issue), [issues, crewList, pinned.issue]);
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
    () => ({ bot, crew: crewLookup, onOpenIssue }),
    [bot, crewLookup, onOpenIssue],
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
  const pendingAutomations = (automationsQuery.data ?? []).filter((a) => a.approval === "pending");
  const outcomeDecisions = useOutcomeDecisions(botId);
  const needsYouCount =
    sections.needsYouIssues.length + sections.needsYouThreads.length + pendingAutomations.length + outcomeDecisions.length;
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

  // One placeholder until every section query settles, then one swap: empty sections never
  // collapse after paint (TON-345). Revisits read the cache and skip it. A Workstream also waits
  // for its pinned tracking issue (TON-342), so that row never pops in above the work.
  if (overviewSettling || (team && pinned.loading)) {
    return (
      <div className={className}>
        {header}
        <BotOverviewSkeleton />
      </div>
    );
  }

  return (
    <div data-slot="bot-overview" className={cn("flex flex-col gap-3 px-3 py-3", className)}>
      {header}
      {team && <WorkstreamPinnedIssue issue={pinned.issue} loading={pinned.loading} ctx={rowCtx} />}
      {/* Outcome: the captain's open measurable goal, one line */}
      {!hideOutcomes && <OutcomesSummaryRow captainId={botId} onOpen={(ref) => onOpenOutcome?.(ref)} />}

      {/* Flows: every request as a small card and a window onto the selected plan */}
      <FlowsSummaryRow
        captainId={botId}
        captainName={bot?.name}
        onOpen={(code, step) => (onOpenFlow ? onOpenFlow(code, step) : onOpenTab?.("flows"))}
        onOpenThread={onNavigateThread}
        onOpenIssue={onOpenIssueTab}
        onJumpToRequest={onJumpToRequest}
      />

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
              {outcomeDecisions.map((d) => (
                <OutcomeNeedsYouRow
                  key={d.key}
                  decision={d}
                  onOpen={() => {
                    // A budget decision links to its card in the chat (same controls there).
                    if (d.card) requestFocusTurn(d.card);
                    onOpenOutcome?.(d.code);
                  }}
                />
              ))}
              {pendingAutomations.map((a) => (
                <NeedsYouAutomationRow key={a.id} automation={a} />
              ))}
              {sections.needsYouIssues.map((issue) => (
                <IssueOverviewRow key={issue.id} issue={issue} ctx={rowCtx} />
              ))}
              {sections.needsYouThreads.map((member) => (
                <NeedsYouThreadRow
                  key={member.id}
                  member={member}
                  isCloud={runsOnCloud(member)}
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
                    <Pressable
                      type="button"
                      onClick={() => setShowAllProgress((v) => !v)}
                      className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-caption font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                    >
                      {showAllProgress ? "Show less" : `Show ${progressHidden} more`}
                    </Pressable>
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
                    usage={crewUsage.get(member.id)}
                    isCloud={runsOnCloud(member)}
                    prs={prsByThread.get(member.id) ?? []}
                    onNavigate={onNavigateThread}
                    onPrefetch={prefetchThread}
                  />
                ))}

                {visibleCompletedThreads.map((member) => (
                  <CrewThreadRow
                    key={member.id}
                    member={member}
                    usage={crewUsage.get(member.id)}
                    isCloud={runsOnCloud(member)}
                    prs={prsByThread.get(member.id) ?? []}
                    onNavigate={onNavigateThread}
                    onPrefetch={prefetchThread}
                  />
                ))}

                {(hiddenCompletedThreads > 0 || showAllCompletedThreads) &&
                  partitionedThreads.completed.length > COMPLETED_TAIL_LIMIT && (
                    <Pressable
                      type="button"
                      onClick={() => setShowAllCompletedThreads((v) => !v)}
                      className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                    >
                      {showAllCompletedThreads
                        ? "Show less"
                        : `Show ${hiddenCompletedThreads} more`}
                    </Pressable>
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
                      <Pressable
                        type="button"
                        onClick={() => setShowAllCompletedSubagents((v) => !v)}
                        className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                      >
                        {showAllCompletedSubagents
                          ? "Show less"
                          : `Show ${hiddenCompletedSubagents} more`}
                      </Pressable>
                    )}
                </>
              )}
            </div>
          </CollapsibleGroup>
        </section>
      )}

      <BotSharedContextCards botId={botId} hideDrive={hideDrive} onOpenDrive={onOpenDrive} onOpenTab={onOpenTab} />

      {/* A single way into conversations, regardless of the number of connections. */}
      {!hideIntegrations && (
        <IntegrationsSummarySection botId={botId} onOpen={() => onOpenTab?.("integrations")} />
      )}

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

    </div>
  );
}
