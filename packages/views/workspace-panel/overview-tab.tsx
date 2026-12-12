import * as React from "react";
import {
  ArrowRight,
  ArrowUpDown,
  FileDiff,
  FolderTree,
  GitBranch,
} from "lucide-react";
import {
  useProjectPRs,
  useTargetGit,
  useThreadPRs,
  type Issue,
  type PullRequestInfo,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  Skeleton,
  SubagentStatusIndicator,
  TextShimmer,
  cn,
  formatDuration,
  getSubagentStatusText,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { WorkspaceTreeList } from "../thread/file-workspace";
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
import { partitionOverviewSubagents } from "./issue-model";
import {
  CollapsibleGroup,
  IssueStatusIcon,
  PanelIconButton,
  SectionHeader,
} from "./issue-primitives";
import type { PullRequestSort } from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";
import type { WorkspacePanelTab } from "./workspace-panel-store";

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
  onOpenWorkspaceFile?: (path: string) => void;
  onOpenWorkspaceChanges?: () => void;
  onOpenWorkspaceFiles?: () => void;
  onNavigateThread?: (threadId: string) => void;
  className?: string;
}

const COMPLETED_SUBAGENTS_LIMIT = 4;

type ThreadSectionId = "needs" | "subagents" | "prs" | "changes" | "files";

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
  if (props.isBot) {
    return (
      <BotOverview
        botId={props.threadId}
        thread={props.thread}
        stream={props.stream}
        onOpenIssue={props.onOpenIssue ?? (() => undefined)}
        onOpenSubagent={props.onOpenSubagent}
        onNavigateThread={props.onNavigateThread}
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
    <button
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
    </button>
  );
}

function ThreadOverview({
  threadId,
  thread,
  cwd,
  filesCwd,
  stream,
  pendingNeedsYou,
  onOpenTab,
  onOpenSubagent,
  onOpenWorkspaceFile,
  onOpenWorkspaceChanges,
  onOpenWorkspaceFiles,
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
  const projectPRsQuery = useProjectPRs(thread?.projectId ? thread.projectId : undefined, {
    enabled: Boolean(thread?.projectId),
  });

  const effectiveCwd = cwd || thread?.worktreePath || thread?.cwd;
  const gitQuery = useTargetGit(thread?.targetId, effectiveCwd, {
    enabled: Boolean(thread?.targetId && effectiveCwd),
  });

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

  const pullRequests = React.useMemo<PullRequestInfo[]>(() => {
    const list: PullRequestInfo[] = [];
    if (threadPRsQuery.data?.branchPr) list.push(threadPRsQuery.data.branchPr);
    if (threadPRsQuery.data?.pullRequests) list.push(...threadPRsQuery.data.pullRequests);
    if (projectPRsQuery.data?.pullRequests) list.push(...projectPRsQuery.data.pullRequests);
    return list;
  }, [threadPRsQuery.data, projectPRsQuery.data]);

  const prsLoading =
    threadPRsQuery.isLoading && (!thread?.projectId || projectPRsQuery.isLoading);
  const prsError = threadPRsQuery.error ?? projectPRsQuery.error;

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
                <button
                  type="button"
                  onClick={inferredThreadNeedsYou.onJump}
                  className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-micro font-medium text-foreground transition-colors hover:bg-secondary"
                >
                  <span>Jump</span>
                  <ArrowRight className="size-3" />
                </button>
              )}
            </div>
          </CollapsibleGroup>
        </section>
      )}

      {/* 2. Subagents — active first, recently completed behind */}
      <section data-slot="thread-subagents-section" data-section="subagents" className="flex flex-col gap-0.5">
        <SectionHeader
          label="Subagents"
          count={subagents.ordered.length}
          open={!collapsed.has("subagents")}
          onToggle={() => toggle("subagents")}
          actions={
            subagents.ordered.length > 0 ? (
              <button
                type="button"
                onClick={() => onOpenTab("subagent")}
                className="cursor-pointer rounded-md px-1.5 py-0.5 text-micro text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
              >
                Inspect all
              </button>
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
                    {subagents.active.length > 0 && (
                      <div className="mt-1 flex items-center gap-1.5 border-t-[0.5px] border-border-1 px-1.5 pt-1.5 pb-0.5 text-micro font-medium text-muted-foreground-3 tabular-nums">
                        <span>Completed</span>
                        <span>·</span>
                        <span>{subagents.completed.length}</span>
                      </div>
                    )}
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
                        <button
                          type="button"
                          onClick={() => setShowAllCompleted((v) => !v)}
                          className="mt-0.5 w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
                        >
                          {showAllCompleted
                            ? "Show less"
                            : `Show ${hiddenCompletedSubagents} completed`}
                        </button>
                      )}
                  </>
                )}
              </>
            )}
          </div>
        </CollapsibleGroup>
      </section>

      {/* 3. Pull requests — open/draft first, merged/closed behind */}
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
          <PRStacksSection
            hideHeader
            sort={prSort}
            pullRequests={pullRequests}
            isLoading={prsLoading}
            error={prsError}
            onRetry={() => {
              void threadPRsQuery.refetch();
              if (thread?.projectId) void projectPRsQuery.refetch();
            }}
          />
        </CollapsibleGroup>
      </section>

      {/* 4. Changed files */}
      <section data-section="changed-files" className="flex flex-col gap-1">
        <SectionHeader
          label="Changed files"
          count={gitQuery.isLoading ? null : (gitQuery.data?.files.length ?? 0)}
          open={!collapsed.has("changes")}
          onToggle={() => toggle("changes")}
          actions={
            <button
              type="button"
              onClick={() =>
                onOpenWorkspaceChanges ? onOpenWorkspaceChanges() : onOpenTab("changes")
              }
              className="cursor-pointer rounded-md px-1.5 py-0.5 text-micro text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
            >
              Diff
            </button>
          }
        />
        <CollapsibleGroup open={!collapsed.has("changes")}>
          {gitQuery.isLoading ? (
            <div
              className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/40 p-2.5"
              aria-hidden="true"
            >
              <div className="flex items-center justify-between">
                <Skeleton className="h-3 w-24 rounded-[3px]" />
                <Skeleton className="h-3 w-14 rounded-[3px]" />
              </div>
              <Skeleton className="h-3 w-full rounded-[3px]" />
              <Skeleton className="h-3 w-3/4 rounded-[3px]" />
            </div>
          ) : (
            <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/40 p-2.5">
              <div className="flex items-center justify-between gap-2 text-micro">
                <span className="flex min-w-0 items-center gap-1.5 font-mono text-muted-foreground-1">
                  <GitBranch className="size-3 shrink-0 text-muted-foreground-2" />
                  <span className="truncate">
                    {gitQuery.data?.branch || thread?.branch || "Working tree"}
                  </span>
                </span>
                {gitQuery.data &&
                  (gitQuery.data.totalAdditions > 0 || gitQuery.data.totalDeletions > 0) && (
                    <span className="shrink-0 font-mono tabular-nums">
                      <span className="text-diff-add">+{gitQuery.data.totalAdditions}</span>{" "}
                      <span className="text-diff-del">−{gitQuery.data.totalDeletions}</span>
                    </span>
                  )}
              </div>

              {gitQuery.data && gitQuery.data.files.length > 0 ? (
                <div className="flex flex-col gap-0.5">
                  {gitQuery.data.files.slice(0, 5).map((file) => (
                    <button
                      key={file.path}
                      type="button"
                      onClick={() =>
                        onOpenWorkspaceChanges ? onOpenWorkspaceChanges() : onOpenTab("changes")
                      }
                      className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-sm px-1 py-0.5 text-left font-mono text-[11px] text-muted-foreground-1 transition-colors hover:bg-secondary/60 hover:text-foreground"
                    >
                      <span className="min-w-0 truncate">{file.path}</span>
                      <span className="shrink-0 text-[10px] uppercase text-muted-foreground-3">
                        {file.status.charAt(0)}
                      </span>
                    </button>
                  ))}
                  {gitQuery.data.files.length > 5 && (
                    <span className="px-1 pt-0.5 text-[10.5px] text-muted-foreground-3 tabular-nums">
                      +{gitQuery.data.files.length - 5} more files
                    </span>
                  )}
                </div>
              ) : (
                <p className="text-micro text-muted-foreground-2">Working tree is clean.</p>
              )}

              <div className="flex items-center gap-1.5 border-t-[0.5px] border-border-1 pt-2">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  className="flex-1"
                  onClick={() =>
                    onOpenWorkspaceFiles ? onOpenWorkspaceFiles() : onOpenTab("files")
                  }
                >
                  <FolderTree className="size-3" />
                  Files
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  className="flex-1"
                  onClick={() =>
                    onOpenWorkspaceChanges ? onOpenWorkspaceChanges() : onOpenTab("changes")
                  }
                >
                  <FileDiff className="size-3" />
                  Changes
                </Button>
              </div>
            </div>
          )}
        </CollapsibleGroup>
      </section>

      {/* 5. Workspace files — only in ThreadOverview, never in BotOverview */}
      {thread?.targetId && effectiveCwd && (
        <section data-section="workspace-files" className="flex flex-col gap-1">
          <SectionHeader
            label="Workspace files"
            open={!collapsed.has("files")}
            onToggle={() => toggle("files")}
            actions={
              <button
                type="button"
                onClick={() =>
                  onOpenWorkspaceFiles ? onOpenWorkspaceFiles() : onOpenTab("files")
                }
                className="cursor-pointer rounded-md px-1.5 py-0.5 text-micro text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
              >
                Open tab
              </button>
            }
          />
          <CollapsibleGroup open={!collapsed.has("files")}>
            <div className="flex max-h-[340px] flex-col overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/40">
              <WorkspaceTreeList
                targetId={thread.targetId}
                cwd={filesCwd || effectiveCwd}
                compact
                onSelectFile={(filePath) =>
                  onOpenWorkspaceFile
                    ? onOpenWorkspaceFile(filePath)
                    : onOpenTab("files")
                }
                onDoubleClickFile={onOpenWorkspaceFile}
              />
            </div>
          </CollapsibleGroup>
        </section>
      )}
    </div>
  );
}
