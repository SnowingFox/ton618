import * as React from "react";
import {
  CheckCircle2,
  Circle,
  CircleSlash,
  Cloud,
  ExternalLink,
  Eye,
  FolderGit2,
  GitBranch,
  GitPullRequest,
  Laptop,
  Layers,
  Server,
} from "lucide-react";
import {
  usePlatform,
  useThread,
  type BackgroundTask,
  type ExecutionTarget,
  type FleetThreadStatus,
  type Issue,
  type IssuePriority,
  type IssueStatus,
  type PullRequestInfo,
  type Thread,
  type ThreadDetail,
  type ToolCallBlock,
} from "@ton618/core";
import {
  DotGridLoader,
  HarnessLogo,
  PreviewCard,
  PreviewCardContent,
  PreviewCardTrigger,
  Skeleton,
  cn,
  formatDuration,
} from "@ton618/ui";
import { FleetStatusGlyph } from "../captains/fleet-shared";
import { getThreadStatusMeta } from "../common/format";
import {
  formatPRReviewDecision,
  prChecksMeta,
  prStateMeta,
} from "../git/pr-badge";
import { formatPRLabel } from "../git/pr-refs";
import { useOptionalNavigation } from "../navigation";
import { stripMarkdownInline } from "../projects/project-ui";
import {
  formatSubagentModelLabel,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskFamily,
  getTaskModel,
  isPhantomSubagentTask,
  isTaskActive,
  partitionTurnBlocks,
} from "../thread/transcript-model";

const INLINE_ENTITY_CHIP_CLASS =
  "mx-0.5 inline-flex h-[20px] max-w-full shrink-0 cursor-pointer items-center gap-1 rounded-[5px] border-[0.5px] border-border-1 bg-secondary/55 px-1.5 align-[-0.2em] font-mono text-[11.5px] leading-none font-medium text-foreground/90 no-underline whitespace-nowrap outline-none transition-colors hover:border-border-2 hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40";

/* ── Issue status & priority metadata ───────────────────────────────────── */

interface IssueStatusMeta {
  label: string;
  pillClass: string;
}

function issueStatusMeta(status: IssueStatus): IssueStatusMeta {
  switch (status) {
    case "in_progress":
      return {
        label: "In Progress",
        pillClass: "bg-warning-subtle text-warning-fg",
      };
    case "in_review":
      return {
        label: "In Review",
        pillClass: "bg-purple-500/12 text-purple-600 dark:text-purple-400",
      };
    case "done":
      return {
        label: "Done",
        pillClass: "bg-success/12 text-success",
      };
    case "cancelled":
      return {
        label: "Cancelled",
        pillClass: "bg-secondary text-muted-foreground-3",
      };
    case "todo":
    default:
      return {
        label: "Todo",
        pillClass: "bg-secondary text-muted-foreground-1",
      };
  }
}

function issuePriorityMeta(
  priority: IssuePriority,
): { label: string; badgeClass: string } | null {
  switch (priority) {
    case "urgent":
      return {
        label: "Urgent",
        badgeClass: "bg-destructive-soft text-destructive",
      };
    case "high":
      return {
        label: "High",
        badgeClass: "bg-warning-subtle text-warning-fg",
      };
    case "medium":
      return {
        label: "Medium",
        badgeClass: "bg-secondary text-foreground/80",
      };
    case "low":
      return {
        label: "Low",
        badgeClass: "bg-secondary text-muted-foreground-2",
      };
    case "none":
    default:
      return null;
  }
}

export function IssueStatusGlyph({
  status,
  size = 11,
  className,
}: {
  status: IssueStatus;
  size?: number;
  className?: string;
}): React.JSX.Element {
  switch (status) {
    case "in_progress":
      return (
        <DotGridLoader
          shape="sweep_3x3"
          size={Math.max(10, size - 1)}
          label="In progress"
          className={cn("shrink-0 text-warning-fg", className)}
        />
      );
    case "in_review":
      return (
        <Eye
          aria-hidden="true"
          style={{ width: size, height: size }}
          className={cn("shrink-0 text-purple-600 dark:text-purple-400", className)}
        />
      );
    case "done":
      return (
        <CheckCircle2
          aria-hidden="true"
          style={{ width: size, height: size }}
          className={cn("shrink-0 text-success", className)}
        />
      );
    case "cancelled":
      return (
        <CircleSlash
          aria-hidden="true"
          style={{ width: size, height: size }}
          className={cn("shrink-0 text-muted-foreground-3", className)}
        />
      );
    case "todo":
    default:
      return (
        <Circle
          aria-hidden="true"
          style={{ width: size, height: size }}
          className={cn("shrink-0 text-muted-foreground-2", className)}
        />
      );
  }
}

function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id;
}

function shortRepoName(repo: string | undefined): string {
  if (!repo) return "";
  const slash = repo.lastIndexOf("/");
  return slash >= 0 && slash < repo.length - 1 ? repo.slice(slash + 1) : repo;
}

/* ── IssueEntityChip ────────────────────────────────────────────────────── */

export interface IssueEntityChipProps {
  issue: Issue;
  onSelectIssue?: (issue: Issue) => void;
  onNavigateThread?: (threadId: string, isCaptain?: boolean) => void;
  resolveThreadCode?: (threadId: string) => string | undefined;
  className?: string;
}

export function IssueEntityChip({
  issue,
  onSelectIssue,
  onNavigateThread,
  resolveThreadCode,
  className,
}: IssueEntityChipProps): React.JSX.Element {
  const platform = usePlatform();
  const nav = useOptionalNavigation();
  const [open, setOpen] = React.useState(false);

  const statusMeta = issueStatusMeta(issue.status);
  const priorityMeta = issuePriorityMeta(issue.priority);
  const excerpt = issue.description ? stripMarkdownInline(issue.description) : "";

  const totalSub = issue.subIssueCount ?? 0;
  const doneSub = Math.min(totalSub, issue.subIssueDoneCount ?? 0);
  const subPct = totalSub > 0 ? Math.round((doneSub / totalSub) * 100) : 0;

  const linkedThreads = React.useMemo(() => {
    const out: Array<{ threadId: string; code: string; title?: string }> = [];
    const seen = new Set<string>();
    for (const link of issue.links ?? []) {
      if (link.kind !== "thread" || !link.threadId || seen.has(link.threadId)) {
        continue;
      }
      seen.add(link.threadId);
      out.push({
        threadId: link.threadId,
        code:
          link.threadCode?.trim() ||
          resolveThreadCode?.(link.threadId) ||
          shortId(link.threadId),
        title: link.threadTitle,
      });
    }
    if (issue.assignedThreadId && !seen.has(issue.assignedThreadId)) {
      out.push({
        threadId: issue.assignedThreadId,
        code:
          resolveThreadCode?.(issue.assignedThreadId) ||
          shortId(issue.assignedThreadId),
      });
    }
    return out;
  }, [issue.links, issue.assignedThreadId, resolveThreadCode]);

  const linkedPRs = React.useMemo(() => {
    const out: Array<{ key: string; label: string; url?: string }> = [];
    const seen = new Set<string>();
    for (const link of issue.links ?? []) {
      if (link.kind !== "pr") continue;
      if (!link.prNumber && !link.prUrl) continue;
      const repoShort = shortRepoName(link.repo);
      const label =
        link.prNumber !== undefined
          ? repoShort
            ? `${repoShort}#${link.prNumber}`
            : `#${link.prNumber}`
          : "PR";
      const key = link.prUrl || `${link.repo ?? ""}#${link.prNumber ?? link.id}`;
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({ key, label, url: link.prUrl });
    }
    return out;
  }, [issue.links]);

  const handleSelect = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setOpen(false);
    onSelectIssue?.(issue);
  };

  const navigateThread = (threadId: string) => {
    setOpen(false);
    if (onNavigateThread) {
      onNavigateThread(threadId);
    } else if (nav) {
      nav.push(`/threads/${threadId}`);
    }
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <button
            type="button"
            data-slot="issue-entity-chip"
            data-issue-code={issue.code}
            data-issue-status={issue.status}
            onClick={handleSelect}
            className={cn(INLINE_ENTITY_CHIP_CLASS, className)}
          />
        }
      >
        <IssueStatusGlyph status={issue.status} size={11} />
        <span className="tabular-nums">{issue.code}</span>
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[320px] overflow-hidden p-0"
      >
        <div className="flex flex-col gap-2 px-3.5 py-3">
          {/* Header: code + status pill + priority badge */}
          <div className="flex flex-wrap items-center justify-between gap-1.5">
            <div className="flex items-center gap-1.5">
              <span className="font-mono text-caption font-semibold text-foreground tabular-nums">
                {issue.code}
              </span>
              <span
                className={cn(
                  "inline-flex h-5 items-center gap-1 rounded-full px-1.5 text-[10.5px] font-medium",
                  statusMeta.pillClass,
                )}
              >
                <IssueStatusGlyph status={issue.status} size={10} />
                <span>{statusMeta.label}</span>
              </span>
            </div>
            {priorityMeta && (
              <span
                className={cn(
                  "inline-flex h-5 items-center rounded-full px-1.5 text-[10.5px] font-medium",
                  priorityMeta.badgeClass,
                )}
              >
                {priorityMeta.label}
              </span>
            )}
          </div>

          {/* Title & optional 2-line description excerpt */}
          <div className="flex flex-col gap-1">
            {onSelectIssue ? (
              <button
                type="button"
                onClick={handleSelect}
                className="cursor-pointer text-left text-[13px] leading-snug font-semibold text-foreground outline-none hover:underline"
              >
                {issue.title}
              </button>
            ) : (
              <p className="text-[13px] leading-snug font-semibold text-foreground">
                {issue.title}
              </p>
            )}
            {excerpt && (
              <p className="line-clamp-2 text-caption leading-relaxed text-muted-foreground-1">
                {excerpt}
              </p>
            )}
          </div>

          {/* Sub-issue progress bar/count */}
          {totalSub > 0 && (
            <div className="flex items-center gap-2 pt-0.5">
              <span className="shrink-0 text-micro text-muted-foreground-2">
                Sub-issues
              </span>
              <div className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
                <div
                  className="h-full rounded-full bg-success transition-[width] duration-150"
                  style={{ width: `${subPct}%` }}
                />
              </div>
              <span className="shrink-0 font-mono text-micro text-muted-foreground-2 tabular-nums">
                {doneSub}/{totalSub}
              </span>
            </div>
          )}
        </div>

        {/* Linked threads & linked PRs */}
        {(linkedThreads.length > 0 || linkedPRs.length > 0) && (
          <div className="flex flex-col gap-2 border-t border-border-1 px-3.5 py-2.5">
            {linkedThreads.length > 0 && (
              <div className="flex flex-wrap items-center gap-1">
                <span className="mr-0.5 text-[10.5px] font-medium tracking-wider text-muted-foreground-3 uppercase">
                  Threads
                </span>
                {linkedThreads.slice(0, 4).map((t) => (
                  <button
                    key={t.threadId}
                    type="button"
                    title={t.title || t.code}
                    onClick={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      navigateThread(t.threadId);
                    }}
                    className="inline-flex h-5 cursor-pointer items-center rounded border-[0.5px] border-border-1 bg-secondary/60 px-1.5 font-mono text-[10.5px] text-foreground/85 tabular-nums transition-colors hover:border-border-2 hover:bg-secondary hover:text-foreground"
                  >
                    {t.code}
                  </button>
                ))}
                {linkedThreads.length > 4 && (
                  <span className="text-micro text-muted-foreground-3 tabular-nums">
                    +{linkedThreads.length - 4}
                  </span>
                )}
              </div>
            )}

            {linkedPRs.length > 0 && (
              <div className="flex flex-wrap items-center gap-1">
                <span className="mr-0.5 text-[10.5px] font-medium tracking-wider text-muted-foreground-3 uppercase">
                  PRs
                </span>
                {linkedPRs.slice(0, 4).map((item) =>
                  item.url ? (
                    <a
                      key={item.key}
                      href={item.url}
                      target="_blank"
                      rel="noreferrer"
                      onClick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        setOpen(false);
                        void platform.openExternal(item.url!);
                      }}
                      className="inline-flex h-5 cursor-pointer items-center gap-1 rounded border-[0.5px] border-border-1 bg-secondary/60 px-1.5 font-mono text-[10.5px] text-foreground/85 tabular-nums transition-colors hover:border-border-2 hover:bg-secondary hover:text-foreground"
                    >
                      <GitPullRequest className="size-2.5 shrink-0 text-success" />
                      <span>{item.label}</span>
                    </a>
                  ) : (
                    <span
                      key={item.key}
                      className="inline-flex h-5 items-center gap-1 rounded border-[0.5px] border-border-1 bg-secondary/60 px-1.5 font-mono text-[10.5px] text-muted-foreground-1 tabular-nums"
                    >
                      <GitPullRequest className="size-2.5 shrink-0" />
                      <span>{item.label}</span>
                    </span>
                  ),
                )}
                {linkedPRs.length > 4 && (
                  <span className="text-micro text-muted-foreground-3 tabular-nums">
                    +{linkedPRs.length - 4}
                  </span>
                )}
              </div>
            )}
          </div>
        )}
      </PreviewCardContent>
    </PreviewCard>
  );
}

/* ── ThreadEntityChip ───────────────────────────────────────────────────── */

function getThreadId(thread: Thread | FleetThreadStatus): string {
  return "threadId" in thread ? thread.threadId : thread.id;
}

function getThreadIsCaptain(thread: Thread | FleetThreadStatus): boolean {
  return "isCaptain" in thread ? Boolean(thread.isCaptain) : false;
}

function getThreadCode(
  thread: Thread | FleetThreadStatus,
  codeLabel?: string,
): string {
  if (codeLabel?.trim()) return codeLabel.trim();
  if (thread.code?.trim()) return thread.code.trim();
  return shortId(getThreadId(thread));
}

function TargetRuntimeBadge({
  target,
  fallbackName,
}: {
  target?: ExecutionTarget;
  fallbackName?: string;
}): React.JSX.Element | null {
  if (target) {
    const Icon = target.machineId
      ? Cloud
      : target.kind === "local"
        ? Laptop
        : Server;
    const label = target.name || (target.machineId ? "Cloud" : target.kind);
    return (
      <span className="inline-flex min-w-0 items-center gap-1 truncate">
        <Icon className="size-3 shrink-0 text-muted-foreground-2" />
        <span className="truncate">{label}</span>
      </span>
    );
  }
  if (!fallbackName) return null;
  const Icon = /cloud/i.test(fallbackName)
    ? Cloud
    : /local/i.test(fallbackName)
      ? Laptop
      : Server;
  return (
    <span className="inline-flex min-w-0 items-center gap-1 truncate">
      <Icon className="size-3 shrink-0 text-muted-foreground-2" />
      <span className="truncate">{fallbackName}</span>
    </span>
  );
}

interface SubagentSummaryRow {
  id: string;
  title: string;
  model?: string;
  durationMs?: number;
  status: BackgroundTask["status"];
}

function extractSubagentSummaries(
  detail: ThreadDetail | undefined,
): SubagentSummaryRow[] {
  if (!detail) return [];
  const settle = {
    turnActive: Boolean(detail.liveActive),
    turnStatus: detail.liveActive ? "running" : "completed",
  };
  const partition = partitionTurnBlocks(detail.blocks ?? [], settle);
  const seenTaskKeys = new Set<string>();
  const visitedBlockIds = new Set<string>();
  const rows: SubagentSummaryRow[] = [];

  const pushTask = (task: BackgroundTask, toolCall?: ToolCallBlock) => {
    const key = task.taskId || `${task.title}:${task.startedAt}`;
    if (seenTaskKeys.has(key)) return;
    seenTaskKeys.add(key);
    rows.push({
      id: key,
      title: getSubagentDisplayName(task),
      model: getTaskModel(toolCall, task),
      durationMs: getTaskDurationMs(task),
      status: task.status,
    });
  };

  const walkBlock = (blockId: string) => {
    const children = partition.subagentChildren[blockId];
    if (!children) return;
    for (const child of children) {
      if (visitedBlockIds.has(child.id)) continue;
      visitedBlockIds.add(child.id);
      const childCallId = child.task.callId ?? child.task.taskId;
      const childToolCall =
        partition.subagentToolCalls[childCallId] ??
        partition.subagentToolCalls[child.task.taskId];
      pushTask(child.task, childToolCall);
      walkBlock(child.id);
    }
  };

  for (const block of partition.subagentTasks) {
    if (visitedBlockIds.has(block.id)) continue;
    visitedBlockIds.add(block.id);
    const callId = block.task.callId ?? block.task.taskId;
    const toolCall =
      partition.subagentToolCalls[callId] ??
      partition.subagentToolCalls[block.task.taskId];
    pushTask(block.task, toolCall);
    walkBlock(block.id);
  }

  for (const task of detail.tasks ?? []) {
    if (getTaskFamily(task) !== "subagent") continue;
    if (isPhantomSubagentTask(task)) continue;
    pushTask(task);
  }

  return rows;
}

export interface ThreadEntityChipProps {
  thread: Thread | FleetThreadStatus;
  codeLabel?: string;
  issues?: readonly Issue[];
  projectName?: string;
  target?: ExecutionTarget;
  onNavigateThread?: (threadId: string, isCaptain?: boolean) => void;
  onSelectIssue?: (issue: Issue) => void;
  className?: string;
}

export function ThreadEntityChip({
  thread,
  codeLabel,
  issues,
  projectName,
  target,
  onNavigateThread,
  onSelectIssue,
  className,
}: ThreadEntityChipProps): React.JSX.Element {
  const nav = useOptionalNavigation();
  const [open, setOpen] = React.useState(false);

  const threadId = getThreadId(thread);
  const detailQuery = useThread(threadId, {
    enabled: open,
    staleTime: 30_000,
  });

  const resolvedThread = detailQuery.data?.thread;
  const isCaptain =
    getThreadIsCaptain(thread) || Boolean(resolvedThread?.isCaptain);
  const effectiveStatus = resolvedThread?.status ?? thread.status;
  const statusMeta = getThreadStatusMeta(effectiveStatus);
  const code = getThreadCode(thread, codeLabel);
  const title = resolvedThread?.title || thread.title || code;
  const harness = resolvedThread?.harness ?? thread.harness;
  const modelName = formatSubagentModelLabel(
    resolvedThread?.modelKey ?? thread.modelKey,
  );
  const fallbackTargetName =
    "targetName" in thread ? thread.targetName : undefined;
  const href = isCaptain ? `/bots/${threadId}` : `/threads/${threadId}`;

  const subagents = React.useMemo(
    () => extractSubagentSummaries(detailQuery.data),
    [detailQuery.data],
  );
  const visibleSubagents = subagents.slice(0, 3);
  const hiddenSubagentCount = Math.max(0, subagents.length - 3);

  const handleNavigate = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setOpen(false);
    if (onNavigateThread) {
      onNavigateThread(threadId, isCaptain);
    } else if (nav) {
      nav.push(href);
    }
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <a
            href={href}
            data-slot="thread-entity-chip"
            data-thread-id={threadId}
            data-thread-status={effectiveStatus}
            onClick={handleNavigate}
            className={cn(INLINE_ENTITY_CHIP_CLASS, className)}
          />
        }
      >
        <FleetStatusGlyph status={effectiveStatus} size={10} />
        <span className="tabular-nums">{code}</span>
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[340px] overflow-hidden p-0"
      >
        {/* Header: status badge + thread code + title + metadata row */}
        <div className="flex flex-col gap-2 px-3.5 py-3">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              <span className="inline-flex h-5 items-center gap-1.5 rounded-full bg-secondary px-2 text-[10.5px] font-medium text-foreground/85">
                <FleetStatusGlyph status={effectiveStatus} size={9} />
                <span>{statusMeta.label}</span>
              </span>
              <span className="font-mono text-caption font-medium text-muted-foreground-1 tabular-nums">
                {code}
              </span>
            </div>
            {isCaptain && (
              <span className="inline-flex h-5 items-center rounded-full border-[0.5px] border-border-1 bg-secondary/50 px-1.5 text-[10px] font-medium text-muted-foreground-1">
                Bot
              </span>
            )}
          </div>

          <a
            href={href}
            onClick={handleNavigate}
            className="line-clamp-2 text-[13px] leading-snug font-semibold text-foreground outline-none hover:underline"
          >
            {title}
          </a>

          {/* Metadata row: project name, runtime/target icon, harness icon, model */}
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-micro text-muted-foreground-2">
            {projectName && (
              <span className="inline-flex min-w-0 max-w-[140px] items-center gap-1">
                <FolderGit2 className="size-3 shrink-0 text-muted-foreground-2" />
                <span className="truncate">{projectName}</span>
              </span>
            )}
            <TargetRuntimeBadge
              target={target}
              fallbackName={fallbackTargetName}
            />
            {harness && (
              <span className="inline-flex min-w-0 items-center gap-1">
                <HarnessLogo harness={harness} size={11} className="shrink-0" />
                {modelName && (
                  <span className="max-w-[140px] truncate font-mono text-[10.5px] text-muted-foreground-1">
                    {modelName}
                  </span>
                )}
              </span>
            )}
          </div>
        </div>

        {/* Issues section: linked/assigned issues for this thread */}
        {issues && issues.length > 0 && (
          <div className="border-t border-border-1 px-3.5 py-2.5">
            <div className="mb-1.5 text-[10.5px] font-medium tracking-wider text-muted-foreground-3 uppercase">
              Issues
            </div>
            <div className="flex flex-col gap-1">
              {issues.slice(0, 4).map((iss) => (
                <div
                  key={iss.id}
                  className="flex items-center gap-1.5 text-caption"
                >
                  <IssueStatusGlyph status={iss.status} size={11} />
                  <span className="shrink-0 font-mono text-[11px] font-medium text-muted-foreground-1 tabular-nums">
                    {iss.code}
                  </span>
                  {onSelectIssue ? (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        setOpen(false);
                        onSelectIssue(iss);
                      }}
                      className="min-w-0 flex-1 cursor-pointer truncate text-left text-foreground outline-none hover:underline"
                    >
                      {iss.title}
                    </button>
                  ) : (
                    <span className="min-w-0 flex-1 truncate text-foreground">
                      {iss.title}
                    </span>
                  )}
                </div>
              ))}
              {issues.length > 4 && (
                <span className="text-micro text-muted-foreground-3 tabular-nums">
                  +{issues.length - 4} more
                </span>
              )}
            </div>
          </div>
        )}

        {/* Subagents section: lazily loaded via useThread on hover */}
        <div className="border-t border-border-1 px-3.5 py-2.5">
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="text-[10.5px] font-medium tracking-wider text-muted-foreground-3 uppercase">
              Subagents
            </span>
            {!detailQuery.isLoading && subagents.length > 0 && (
              <span className="font-mono text-[10.5px] text-muted-foreground-3 tabular-nums">
                {subagents.length}
              </span>
            )}
          </div>

          {detailQuery.isLoading || (open && !detailQuery.data && !detailQuery.isError) ? (
            <div className="flex flex-col gap-1.5 py-0.5">
              <Skeleton className="h-4 w-full" />
              <Skeleton className="h-4 w-4/5" />
            </div>
          ) : visibleSubagents.length > 0 ? (
            <div className="flex flex-col gap-1.5">
              {visibleSubagents.map((sub) => (
                <div
                  key={sub.id}
                  className="flex h-4 items-center gap-1.5 text-caption"
                >
                  {isTaskActive({ status: sub.status } as BackgroundTask) ? (
                    <DotGridLoader
                      shape="sweep_3x3"
                      size={9}
                      label="Running"
                      className="shrink-0 text-foreground/75"
                    />
                  ) : (
                    <span
                      className={cn(
                        "size-1.5 shrink-0 rounded-full",
                        sub.status === "completed"
                          ? "bg-success"
                          : sub.status === "error"
                            ? "bg-destructive"
                            : "bg-muted-foreground-3",
                      )}
                    />
                  )}
                  <span className="min-w-0 flex-1 truncate text-foreground">
                    {sub.title}
                  </span>
                  {sub.model && (
                    <span className="max-w-[96px] shrink-0 truncate font-mono text-[10px] text-muted-foreground-3">
                      {sub.model}
                    </span>
                  )}
                  {sub.durationMs !== undefined && (
                    <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-3 tabular-nums">
                      {formatDuration(sub.durationMs)}
                    </span>
                  )}
                </div>
              ))}
              {hiddenSubagentCount > 0 && (
                <span className="text-micro text-muted-foreground-3 tabular-nums">
                  +{hiddenSubagentCount} more
                </span>
              )}
            </div>
          ) : (
            <p className="text-micro text-muted-foreground-3">No subagents</p>
          )}
        </div>
      </PreviewCardContent>
    </PreviewCard>
  );
}

/* ── PREntityChip ───────────────────────────────────────────────────────── */

export interface PREntityChipProps {
  pr: PullRequestInfo;
  className?: string;
}

export function PREntityChip({
  pr,
  className,
}: PREntityChipProps): React.JSX.Element {
  const platform = usePlatform();
  const [open, setOpen] = React.useState(false);

  const { label: stateLabel, iconClass, pillClass, Icon } = prStateMeta(pr.state);
  const checks = prChecksMeta(pr.checksState);
  const review = formatPRReviewDecision(pr.reviewDecision);
  const hasStack = Boolean(
    pr.stackSize && pr.stackSize >= 2 && pr.stackPosition && pr.stackPosition >= 1,
  );
  const stackShort = hasStack ? `${pr.stackPosition}/${pr.stackSize}` : null;
  const chipLabel = formatPRLabel(pr, false);
  const fullRef = pr.fullRepo
    ? `${pr.fullRepo}#${pr.number}`
    : pr.repo
      ? `${pr.repo}#${pr.number}`
      : `#${pr.number}`;
  const hasLineStats = (pr.additions ?? 0) + (pr.deletions ?? 0) > 0;

  const handleOpenExternal = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setOpen(false);
    void platform.openExternal(pr.url);
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <a
            href={pr.url}
            target="_blank"
            rel="noreferrer"
            data-slot="pr-entity-chip"
            data-pr-state={pr.state}
            onClick={handleOpenExternal}
            className={cn(INLINE_ENTITY_CHIP_CLASS, className)}
          />
        }
      >
        <Icon aria-hidden="true" className={cn("size-3 shrink-0", iconClass)} />
        <span className="tabular-nums">{chipLabel}</span>
        {stackShort && (
          <span
            data-slot="pr-entity-stack"
            className="rounded bg-background/70 px-1 py-px text-[10px] leading-none text-muted-foreground-1 tabular-nums"
          >
            {stackShort}
          </span>
        )}
        {checks && (
          <span
            data-slot="pr-entity-checks"
            data-checks-state={checks.state}
            aria-label={checks.label}
            className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
          />
        )}
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[320px] overflow-hidden p-0"
      >
        <div className="flex flex-col gap-2 px-3.5 py-3">
          {/* Header: state badge + fullRepo#number + optional stack chip + checks pill */}
          <div className="flex flex-wrap items-center gap-1.5">
            <span
              className={cn(
                "inline-flex h-5 items-center gap-1 rounded-full px-1.5 text-[10.5px] font-medium",
                pillClass,
              )}
            >
              <Icon className="size-3 shrink-0" />
              <span>{stateLabel}</span>
            </span>
            <span className="min-w-0 truncate font-mono text-caption text-muted-foreground-1 tabular-nums">
              {fullRef}
            </span>
            {hasStack && (
              <span className="inline-flex h-5 items-center gap-1 rounded-full bg-secondary px-1.5 font-mono text-[10px] text-muted-foreground-1 tabular-nums">
                <Layers className="size-2.5 shrink-0" />
                <span>
                  Layer {pr.stackPosition} of {pr.stackSize}
                </span>
              </span>
            )}
            {checks && (
              <span
                className={cn(
                  "inline-flex h-5 items-center gap-1 rounded-full px-1.5 text-[10.5px] font-medium",
                  checks.pillClass,
                )}
              >
                <span
                  className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
                />
                <span>{checks.shortLabel}</span>
              </span>
            )}
          </div>

          {/* PR title */}
          {pr.title && (
            <a
              href={pr.url}
              target="_blank"
              rel="noreferrer"
              onClick={handleOpenExternal}
              className="line-clamp-2 text-[13px] leading-snug font-semibold text-foreground outline-none hover:underline"
            >
              {pr.title}
            </a>
          )}

          {/* Branch flow: baseBranch ← headBranch */}
          {(pr.baseBranch || pr.headBranch) && (
            <div className="flex items-center gap-1.5 text-micro text-muted-foreground-2">
              <GitBranch className="size-3 shrink-0" />
              <span className="min-w-0 truncate font-mono">
                {pr.baseBranch && pr.headBranch
                  ? `${pr.baseBranch} ← ${pr.headBranch}`
                  : pr.headBranch || pr.baseBranch}
              </span>
            </div>
          )}

          {/* +additions −deletions + review decision */}
          {(hasLineStats || review) && (
            <div className="flex flex-wrap items-center gap-2 pt-0.5">
              {hasLineStats && (
                <span className="font-mono text-micro tabular-nums">
                  <span className="text-success">+{pr.additions ?? 0}</span>{" "}
                  <span className="text-destructive">−{pr.deletions ?? 0}</span>
                </span>
              )}
              {review && (
                <span
                  className={cn(
                    "inline-flex h-5 items-center rounded-full px-1.5 text-[10.5px] font-medium",
                    review.className,
                  )}
                >
                  {review.label}
                </span>
              )}
            </div>
          )}
        </div>

        {/* Footer CTA */}
        <a
          href={pr.url}
          target="_blank"
          rel="noreferrer"
          onClick={handleOpenExternal}
          className="flex items-center justify-between border-t border-border-1 px-3.5 py-2 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-row-hover hover:text-foreground"
        >
          <span>Open on GitHub</span>
          <ExternalLink className="size-3" />
        </a>
      </PreviewCardContent>
    </PreviewCard>
  );
}
