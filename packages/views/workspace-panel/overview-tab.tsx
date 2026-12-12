import * as React from "react";
import {
  AlertCircle,
  ArrowRight,
  ChevronRight,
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
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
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
        cwd={props.filesCwd ?? props.cwd}
        stream={props.stream}
        onOpenIssue={props.onOpenIssue ?? (() => undefined)}
        onOpenSubagent={props.onOpenSubagent}
        onOpenWorkspaceFile={props.onOpenWorkspaceFile}
        onOpenWorkspaceFiles={props.onOpenWorkspaceFiles}
        onNavigateThread={props.onNavigateThread}
        className={props.className}
      />
    );
  }
  return <ThreadOverview {...props} />;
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
  const [artifactsOpen, setArtifactsOpen] = React.useState(true);
  const [filesOpen, setFilesOpen] = React.useState(true);

  const threadPRsQuery = useThreadPRs(threadId);
  const projectPRsQuery = useProjectPRs(thread?.projectId ? thread.projectId : undefined, {
    enabled: Boolean(thread?.projectId),
  });

  const effectiveCwd = cwd || thread?.worktreePath || thread?.cwd;
  const gitQuery = useTargetGit(thread?.targetId, effectiveCwd, {
    enabled: Boolean(thread?.targetId && effectiveCwd),
  });

  const subagents = React.useMemo(
    () =>
      collapseSubagentLineages(
        collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"),
      ),
    [stream],
  );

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

  return (
    <div
      data-slot="workspace-overview-tab"
      className={cn("flex flex-col gap-4 px-3 py-3", className)}
    >
      {/* 1. Needs you strip */}
      {inferredThreadNeedsYou && (
        <section
          data-slot="needs-you-strip"
          className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-3 bg-card p-2.5"
        >
          <div className="flex items-center gap-1.5 text-micro font-medium text-foreground">
            <span className="size-2 shrink-0 rounded-full bg-foreground" />
            <span>Needs you</span>
            <span className="ml-auto text-muted-foreground-2 tabular-nums">1</span>
          </div>

          <div className="flex items-center justify-between gap-2 rounded-md bg-secondary/60 px-2 py-1.5">
            <span className="flex min-w-0 items-center gap-1.5 text-caption text-foreground">
              <AlertCircle className="size-3.5 shrink-0 text-foreground/80" />
              <span className="truncate">{inferredThreadNeedsYou.label}</span>
            </span>
            {inferredThreadNeedsYou.onJump && (
              <button
                type="button"
                onClick={inferredThreadNeedsYou.onJump}
                className="inline-flex h-5 shrink-0 cursor-pointer items-center gap-1 rounded-sm bg-button px-1.5 text-[11px] font-medium text-foreground hover:bg-button-hover"
              >
                <span>Jump</span>
                <ArrowRight className="size-2.5" />
              </button>
            )}
          </div>
        </section>
      )}

      {/* 2. Subagents */}
      <section data-slot="thread-subagents-section" className="flex flex-col gap-1.5">
        <div className="flex items-center justify-between gap-2">
          <span className="flex items-center gap-1.5 text-micro font-medium text-muted-foreground-1">
            <span>Subagents</span>
            <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
              {subagents.length}
            </span>
          </span>
          {subagents.length > 0 && (
            <button
              type="button"
              onClick={() => onOpenTab("subagent")}
              className="cursor-pointer rounded-md px-1.5 py-0.5 text-micro text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
            >
              Inspect all
            </button>
          )}
        </div>

        {subagents.length === 0 ? (
          <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-3 text-center text-micro text-muted-foreground-2">
            No subagents launched in this thread yet.
          </div>
        ) : (
          <div className="flex flex-col gap-1">
            {subagents.slice(0, 6).map((entry, idx) => {
              const status = resolveSubagentStatus(entry, stream);
              const running = status === "running" || status === "waiting";
              const name = getSubagentDisplayName(entry.task, idx);
              const duration = getTaskDurationMs(entry.task);
              const excerpt =
                entry.task.error?.trim().split("\n")[0] ||
                getTaskResultText(entry.task)?.trim().split("\n")[0] ||
                getSubagentStatusText(status);

              return (
                <button
                  key={entry.blockId}
                  type="button"
                  onClick={() => onOpenSubagent(entry.task.taskId)}
                  className="group/sub flex w-full cursor-pointer items-start gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-2.5 py-2 text-left outline-none transition-colors hover:border-border-2 hover:bg-secondary/70"
                >
                  <span className="mt-0.5 shrink-0">
                    <SubagentStatusIndicator status={status} size={12} />
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="flex min-w-0 items-baseline justify-between gap-2">
                      <span className="truncate text-caption font-medium text-foreground">
                        {name}
                      </span>
                      {duration !== undefined && (
                        <span className="shrink-0 text-[11px] text-muted-foreground-3 tabular-nums">
                          {formatDuration(duration)}
                        </span>
                      )}
                    </span>
                    {excerpt && (
                      <span
                        className={cn(
                          "truncate text-micro",
                          status === "error" ? "text-destructive" : "text-muted-foreground-2",
                        )}
                      >
                        {running ? <TextShimmer tone="tertiary">{excerpt}</TextShimmer> : excerpt}
                      </span>
                    )}
                  </span>
                </button>
              );
            })}
          </div>
        )}
      </section>

      {/* 3. Pull requests with stacks */}
      <div className="border-t-[0.5px] border-border-1 pt-3">
        <PRStacksSection
          pullRequests={pullRequests}
          isLoading={prsLoading}
          error={prsError}
          onRetry={() => {
            void threadPRsQuery.refetch();
            if (thread?.projectId) void projectPRsQuery.refetch();
          }}
        />
      </div>

      {/* 4. Changed files */}
      <div className="border-t-[0.5px] border-border-1 pt-3">
        <Collapsible
          open={artifactsOpen}
          onOpenChange={setArtifactsOpen}
          className="flex flex-col gap-2"
        >
          <div className="flex items-center justify-between gap-2">
            <CollapsibleTrigger
              render={
                <button
                  type="button"
                  className="inline-flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-md py-0.5 text-left text-micro font-medium text-muted-foreground-1 outline-none transition-colors hover:text-foreground"
                />
              }
            >
              <ChevronRight
                className={cn(
                  "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150",
                  artifactsOpen && "rotate-90",
                )}
              />
              <span>Changed files</span>
              {gitQuery.isLoading ? (
                <Skeleton className="h-3.5 w-6 rounded-[4px]" />
              ) : (
                <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
                  {gitQuery.data?.files.length ?? 0}
                </span>
              )}
            </CollapsibleTrigger>

            <button
              type="button"
              onClick={() => onOpenTab("files")}
              className="shrink-0 cursor-pointer rounded-md px-1.5 py-0.5 text-micro text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
            >
              Browse
            </button>
          </div>

          <CollapsibleContent>
            {gitQuery.isLoading ? (
              <div
                className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/50 p-2.5"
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
              <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/60 p-2.5">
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
                        className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-sm px-1 py-0.5 text-left font-mono text-[11px] text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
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
          </CollapsibleContent>
        </Collapsible>

        {/* Collapsible Workspace File Tree right inside Overview */}
        {thread?.targetId && effectiveCwd && (
          <Collapsible
            open={filesOpen}
            onOpenChange={setFilesOpen}
            className="flex flex-col gap-1.5"
          >
            <div className="flex items-center justify-between gap-2 px-0.5">
              <CollapsibleTrigger
                render={
                  <button
                    type="button"
                    className="group/sec inline-flex cursor-pointer items-center gap-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
                  />
                }
              >
                <ChevronRight
                  className={cn(
                    "size-3 text-muted-foreground-3 transition-transform duration-150",
                    filesOpen && "rotate-90",
                  )}
                />
                <span>Files</span>
              </CollapsibleTrigger>
              <button
                type="button"
                onClick={() =>
                  onOpenWorkspaceFiles ? onOpenWorkspaceFiles() : onOpenTab("files")
                }
                className="inline-flex cursor-pointer items-center gap-0.5 text-micro text-muted-foreground-2 transition-colors hover:text-foreground"
              >
                <span>Open tab</span>
                <ArrowRight className="size-3" />
              </button>
            </div>
            <CollapsibleContent>
              <div className="flex max-h-[340px] flex-col overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/50">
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
            </CollapsibleContent>
          </Collapsible>
        )}
      </div>
    </div>
  );
}
