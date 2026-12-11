import * as React from "react";
import {
  AlertCircle,
  ArrowRight,
  ChevronRight,
  FileDiff,
  FileText,
  FolderTree,
  GitBranch,
  Plus,
  Search,
  Sparkles,
  UserMinus,
  UserPlus,
} from "lucide-react";
import {
  useBotFiles,
  useBotPRs,
  useCaptainCrew,
  useCreateThread,
  useFleetSummary,
  useIssues,
  useProjectPRs,
  useRecruitCaptainCrew,
  useReleaseCaptainCrew,
  useTargetGit,
  useThreadPRs,
  useThreads,
  type BotFileCategory,
  type BotFileEntry,
  type EffortLevel,
  type FleetThreadStatus,
  type PullRequestInfo,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  HarnessLogo,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Skeleton,
  SubagentStatusIndicator,
  Switch,
  TextShimmer,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  formatDuration,
  getSubagentStatusText,
  toast,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import {
  FleetStat,
  FleetStatusGlyph,
  fleetBucketOf,
  needsAttention,
  plainPreview,
} from "../captains/fleet-shared";
import { PullRequestBadge } from "../git/pr-badge";
import { findPRForBranch } from "../git/pr-refs";
import { AppLink, useNavigation } from "../navigation";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import {
  collectThreadTasks,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskResultText,
  isTaskActive,
  type ThreadTaskEntry,
} from "../thread/transcript-model";
import { PRStacksSection } from "./pr-stacks-section";
import type { WorkspacePanelTab } from "./workspace-panel-store";
import { crewRunsOnCloud } from "../machines/sandbox-model";

export interface PendingNeedsYou {
  kind: "approval" | "question" | "plan";
  label: string;
  onJump?: () => void;
}

export interface OverviewTabProps {
  threadId: string;
  thread?: Thread;
  isBot: boolean;
  stream?: ThreadStreamState;
  pendingNeedsYou?: PendingNeedsYou | null;
  onOpenTab: (tab: WorkspacePanelTab) => void;
  onOpenBotFile: (path: string) => void;
  onOpenSubagent: (taskId: string) => void;
  onOpenWorkspaceChanges?: () => void;
  onOpenWorkspaceFiles?: () => void;
  onNavigateThread?: (threadId: string) => void;
  className?: string;
}

function shortModelLabel(modelKey: string | undefined): string {
  if (!modelKey) return "";
  const tail = modelKey.split("/").pop() ?? modelKey;
  return tail.length > 22 ? `${tail.slice(0, 21)}…` : tail;
}

function categoryBadgeLabel(category: BotFileCategory): string {
  switch (category) {
    case "rule":
      return "Rule";
    case "memory":
      return "Memory";
    case "note":
      return "Note";
    case "report":
      return "Report";
    case "render":
      return "Render";
    default:
      return "File";
  }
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
/* Recruit existing thread popover                                            */
/* -------------------------------------------------------------------------- */

function RecruitPopover({
  captainId,
  crew,
}: {
  captainId: string;
  crew: readonly Thread[];
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const threadsQuery = useThreads({ archived: false, limit: 200 }, { enabled: open });
  const recruit = useRecruitCaptainCrew();

  const crewIds = React.useMemo(() => new Set(crew.map((t) => t.id)), [crew]);
  const candidates = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return (threadsQuery.data ?? [])
      .filter((t) => !t.isCaptain && t.id !== captainId && !crewIds.has(t.id) && !t.archived)
      .filter(
        (t) =>
          !q ||
          (t.title || "").toLowerCase().includes(q) ||
          (t.code || "").toLowerCase().includes(q),
      )
      .slice(0, 50);
  }, [threadsQuery.data, query, captainId, crewIds]);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
          />
        }
      >
        <UserPlus className="size-3" />
        <span>Recruit</span>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(18rem,calc(100vw-1.5rem))] gap-0 p-0">
        <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 px-2.5">
          <Search className="size-3.5 text-muted-foreground-2" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Recruit a thread…"
            className="h-9 min-w-0 flex-1 bg-transparent text-caption outline-none placeholder:text-muted-foreground-3"
          />
        </div>
        <div className="max-h-64 overflow-y-auto p-1">
          {threadsQuery.isLoading ? (
            <div className="flex flex-col gap-1.5 p-1.5" aria-hidden="true">
              <Skeleton className="h-6 w-full rounded-md" />
              <Skeleton className="h-6 w-full rounded-md" />
              <Skeleton className="h-6 w-3/4 rounded-md" />
            </div>
          ) : candidates.length === 0 ? (
            <div className="px-2 py-3 text-micro text-muted-foreground-3">
              No threads to recruit
            </div>
          ) : (
            candidates.map((t) => (
              <button
                key={t.id}
                type="button"
                disabled={recruit.isPending}
                onClick={() =>
                  recruit.mutate(
                    { captainId, threadId: t.id },
                    {
                      onSuccess: () => {
                        toast.success("Added to crew", { description: t.title });
                        setOpen(false);
                        setQuery("");
                      },
                      onError: (err) => toast.error(err.message || "Could not add to crew"),
                    },
                  )
                }
                className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left transition-colors hover:bg-secondary disabled:opacity-60"
              >
                <FleetStatusGlyph status={t.status} size={10} />
                {t.code && (
                  <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-3 tabular-nums">
                    {t.code}
                  </span>
                )}
                <span className="min-w-0 flex-1 truncate text-caption text-foreground/90">
                  {t.title || "Untitled thread"}
                </span>
                <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                  {t.captainId ? "Other crew" : formatRelativeTime(t.lastActivityAt)}
                </span>
              </button>
            ))
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/* -------------------------------------------------------------------------- */
/* + Spawn crew quick popover                                                 */
/* -------------------------------------------------------------------------- */

const NO_ISSUE = "__none__";

function SpawnCrewPopover({
  captainId,
  botThread,
  onSpawned,
}: {
  captainId: string;
  botThread?: Thread;
  onSpawned?: (threadId: string) => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const [open, setOpen] = React.useState(false);
  const [title, setTitle] = React.useState("");
  const [branch, setBranch] = React.useState("");
  const [issueId, setIssueId] = React.useState<string>(NO_ISSUE);
  const [createWorktree, setCreateWorktree] = React.useState(true);
  const [prompt, setPrompt] = React.useState("");

  const createThread = useCreateThread();
  const issuesQuery = useIssues(
    botThread?.projectId
      ? { projectId: botThread.projectId, status: "open" }
      : { captainId, status: "open" },
    { enabled: open },
  );
  const openIssues = issuesQuery.data ?? [];

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const pickedIssue = openIssues.find((i) => i.id === issueId);
    const resolvedTitle =
      title.trim() || pickedIssue?.title || "New crew thread";
    const resolvedPrompt =
      prompt.trim() ||
      (pickedIssue
        ? `Work on ${pickedIssue.code}: ${pickedIssue.title}${
            pickedIssue.description ? `\n\n${pickedIssue.description}` : ""
          }`
        : undefined);
    const cfg = botThread?.botConfig;

    createThread.mutate(
      {
        captainId,
        projectId: botThread?.projectId,
        // Crew on cloud: every crew thread gets its own sandbox.
        runOn: crewRunsOnCloud(cfg) ? "cloud" : undefined,
        targetId: crewRunsOnCloud(cfg) ? undefined : (cfg?.crewTargetId ?? botThread?.targetId),
        cwd: botThread?.projectId ? undefined : botThread?.cwd,
        branch: branch.trim() || undefined,
        createWorktree: Boolean(botThread?.projectId) && createWorktree,
        issueId: pickedIssue?.id,
        title: resolvedTitle,
        harness: cfg?.crewHarness ?? botThread?.harness,
        modelKey: cfg?.crewModelKey ?? botThread?.modelKey,
        routeId: cfg?.crewRouteId ?? botThread?.routeId,
        effort: (cfg?.crewEffort as EffortLevel | undefined) ?? botThread?.effort,
        initialMessage: resolvedPrompt,
      },
      {
        onSuccess: (created) => {
          toast.success("Crew thread started", { description: created.title });
          setOpen(false);
          setTitle("");
          setBranch("");
          setIssueId(NO_ISSUE);
          setPrompt("");
          if (onSpawned) {
            onSpawned(created.id);
          } else {
            nav.push(`/threads/${created.id}`);
          }
        },
        onError: (err) =>
          toast.error(err.message || "Could not start crew thread"),
      },
    );
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-button px-1.5 text-micro font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
          />
        }
      >
        <Plus className="size-3" />
        <span>Spawn crew</span>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(20rem,calc(100vw-1.5rem))] p-3">
        <form onSubmit={handleSubmit} className="flex flex-col gap-2.5">
          <div className="flex items-center justify-between gap-2">
            <span className="text-caption font-medium text-foreground">
              Spawn crew thread
            </span>
            {botThread?.botConfig?.branchPrefix && (
              <span className="font-mono text-[10.5px] text-muted-foreground-3">
                {botThread.botConfig.branchPrefix}/*
              </span>
            )}
          </div>

          <Input
            autoFocus
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="Task title…"
            className="h-8 text-caption"
          />

          {openIssues.length > 0 && (
            <Select
              value={issueId}
              onValueChange={(v) => {
                if (!v) return;
                setIssueId(v);
                if (!title.trim() && v !== NO_ISSUE) {
                  const found = openIssues.find((i) => i.id === v);
                  if (found) setTitle(found.title);
                }
              }}
            >
              <SelectTrigger size="sm" className="w-full">
                <SelectValue>
                  {issueId === NO_ISSUE
                    ? "Link an open issue (optional)"
                    : (() => {
                        const found = openIssues.find((i) => i.id === issueId);
                        return found ? `${found.code} · ${found.title}` : "Issue";
                      })()}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NO_ISSUE}>No issue</SelectItem>
                {openIssues.slice(0, 30).map((iss) => (
                  <SelectItem key={iss.id} value={iss.id}>
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span className="shrink-0 font-mono text-micro text-muted-foreground-2">
                        {iss.code}
                      </span>
                      <span className="truncate">{iss.title}</span>
                    </span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}

          <div className="flex items-center gap-2">
            <Input
              value={branch}
              onChange={(e) => setBranch(e.target.value)}
              placeholder="Branch (optional)"
              className="h-8 flex-1 font-mono text-micro"
            />
            {botThread?.projectId && (
              <label className="flex shrink-0 cursor-pointer items-center gap-1.5 text-micro text-muted-foreground-1">
                <Switch
                  size="sm"
                  checked={createWorktree}
                  onCheckedChange={setCreateWorktree}
                />
                <span>Worktree</span>
              </label>
            )}
          </div>

          <textarea
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            rows={2}
            placeholder="Kick-off instructions (optional)…"
            className="w-full resize-none rounded-md border-[0.5px] border-border-2 bg-card/60 px-2 py-1.5 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
          />

          <div className="flex items-center justify-end gap-1.5 pt-0.5">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => setOpen(false)}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              size="xs"
              disabled={createThread.isPending || (!title.trim() && issueId === NO_ISSUE)}
            >
              {createThread.isPending ? "Starting…" : "Start crew"}
            </Button>
          </div>
        </form>
      </PopoverContent>
    </Popover>
  );
}

/* -------------------------------------------------------------------------- */
/* Crew Row                                                                   */
/* -------------------------------------------------------------------------- */

function CrewRow({
  thread,
  fleet,
  matchedPr,
  onRelease,
  onNavigate,
  releasing,
}: {
  thread: Thread;
  fleet?: FleetThreadStatus;
  matchedPr?: PullRequestInfo;
  onRelease: () => void;
  onNavigate?: (threadId: string) => void;
  releasing: boolean;
}): React.JSX.Element {
  const meta = getThreadStatusMeta(thread.status);
  const attention = needsAttention(thread.status);
  const branch = fleet?.branch || thread.branch;
  const model = shortModelLabel(fleet?.modelKey || thread.modelKey);
  const preview = plainPreview(fleet?.lastPreview);

  return (
    <div className="group/crew relative rounded-md border-[0.5px] border-transparent transition-colors hover:border-border-1 hover:bg-secondary/70">
      <AppLink
        to={`/threads/${thread.id}`}
        onClick={(e) => {
          if (onNavigate) {
            e.preventDefault();
            onNavigate(thread.id);
          }
        }}
        className="flex min-w-0 flex-col gap-0.5 px-2 py-1.5 pr-8 outline-none"
      >
        <span className="flex min-w-0 items-center gap-1.5">
          <FleetStatusGlyph status={thread.status} size={10} />
          {thread.code && (
            <span className="shrink-0 rounded-[4px] bg-secondary px-1 font-mono text-[10px] leading-[15px] text-muted-foreground-2 tabular-nums">
              {thread.code}
            </span>
          )}
          <span
            className={cn(
              "min-w-0 flex-1 truncate text-caption",
              attention ? "font-medium text-foreground" : "text-foreground/90",
            )}
          >
            {thread.title || "Untitled thread"}
          </span>
          <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums transition-opacity group-hover/crew:opacity-0 pointer-coarse:opacity-0">
            {formatRelativeTime(thread.lastActivityAt)}
          </span>
        </span>

        <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 pl-[16px] text-[11px] leading-4 text-muted-foreground-2">
          <HarnessLogo harness={thread.harness} size={10} />
          <span className={cn("shrink-0", attention && "font-medium text-foreground")}>
            {meta.label}
          </span>
          {model && (
            <span className="truncate font-mono text-muted-foreground-3">· {model}</span>
          )}
          {branch && (
            <span className="inline-flex min-w-0 items-center gap-0.5 truncate font-mono text-muted-foreground-3">
              · <GitBranch className="size-2.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{branch}</span>
            </span>
          )}
          {matchedPr && (
            <span className="shrink-0">
              <PullRequestBadge pr={matchedPr} compact />
            </span>
          )}
        </span>

        {preview && (
          <span className="line-clamp-1 pl-[16px] text-micro text-muted-foreground-3">
            {preview}
          </span>
        )}
      </AppLink>

      <Tooltip>
        <TooltipTrigger
          render={
            <button
              type="button"
              onClick={onRelease}
              disabled={releasing}
              aria-label="Release from crew"
              className="absolute top-1.5 right-1.5 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 opacity-0 transition-opacity group-hover/crew:opacity-100 hover:bg-card-hover hover:text-foreground focus-visible:opacity-100 disabled:opacity-50 pointer-coarse:opacity-100"
            />
          }
        >
          <UserMinus className="size-3.5" />
        </TooltipTrigger>
        <TooltipContent side="left">Release from crew</TooltipContent>
      </Tooltip>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Bot workspace artifact cards                                               */
/* -------------------------------------------------------------------------- */

function BotArtifactCard({
  file,
  onOpen,
}: {
  file: BotFileEntry;
  onOpen: (path: string) => void;
}): React.JSX.Element {
  const excerpt = file.excerpt?.trim() || "(empty)";
  return (
    <button
      type="button"
      onClick={() => onOpen(file.path)}
      data-slot="bot-artifact-card"
      className="group/art flex min-w-0 cursor-pointer flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card p-2.5 text-left outline-none transition-colors hover:border-border-2 hover:bg-card-hover focus-visible:border-border-3"
    >
      <div className="flex min-w-0 items-center justify-between gap-1.5">
        <span className="flex min-w-0 items-center gap-1 truncate font-mono text-[11px] font-medium text-foreground">
          <FileText className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
          <span className="truncate" title={file.path}>
            {file.path}
          </span>
        </span>
        <span className="shrink-0 rounded-[4px] bg-secondary px-1 py-0.5 text-[9.5px] leading-none font-medium text-muted-foreground-2">
          {categoryBadgeLabel(file.category)}
        </span>
      </div>
      <p className="line-clamp-4 font-mono text-[10.5px] leading-[15px] break-words whitespace-pre-wrap text-muted-foreground-2 group-hover/art:text-muted-foreground-1">
        {excerpt}
      </p>
    </button>
  );
}

/* -------------------------------------------------------------------------- */
/* Overview Tab                                                               */
/* -------------------------------------------------------------------------- */

export function OverviewTab({
  threadId,
  thread,
  isBot,
  stream,
  pendingNeedsYou,
  onOpenTab,
  onOpenBotFile,
  onOpenSubagent,
  onOpenWorkspaceChanges,
  onOpenWorkspaceFiles,
  onNavigateThread,
  className,
}: OverviewTabProps): React.JSX.Element {
  const [artifactsOpen, setArtifactsOpen] = React.useState(true);

  const crewQuery = useCaptainCrew(isBot ? threadId : undefined, {
    enabled: isBot,
    refetchInterval: 5_000,
  });
  const fleetQuery = useFleetSummary({ enabled: isBot });
  const release = useReleaseCaptainCrew();

  const botPRsQuery = useBotPRs(isBot ? threadId : undefined, { enabled: isBot });
  const threadPRsQuery = useThreadPRs(!isBot ? threadId : undefined, { enabled: !isBot });
  const projectPRsQuery = useProjectPRs(
    !isBot && thread?.projectId ? thread.projectId : undefined,
    { enabled: !isBot && Boolean(thread?.projectId) },
  );

  const botFilesQuery = useBotFiles(isBot ? threadId : undefined, { enabled: isBot });
  const effectiveCwd = thread?.worktreePath || thread?.cwd;
  const gitQuery = useTargetGit(
    !isBot ? thread?.targetId : undefined,
    !isBot ? effectiveCwd : undefined,
    { enabled: !isBot && Boolean(thread?.targetId && effectiveCwd) },
  );

  const crew = React.useMemo(() => {
    return [...(crewQuery.data ?? [])].sort((a, b) => {
      const aa = needsAttention(a.status) ? 0 : a.status === "running" ? 1 : 2;
      const bb = needsAttention(b.status) ? 0 : b.status === "running" ? 1 : 2;
      if (aa !== bb) return aa - bb;
      return Date.parse(b.lastActivityAt) - Date.parse(a.lastActivityAt);
    });
  }, [crewQuery.data]);

  const fleetById = React.useMemo(() => {
    const map = new Map<string, FleetThreadStatus>();
    for (const item of fleetQuery.data?.threads ?? []) map.set(item.threadId, item);
    return map;
  }, [fleetQuery.data]);

  const counts = React.useMemo(() => {
    const c = { working: 0, waiting: 0, attention: 0, idle: 0 };
    for (const t of crew) {
      const b = fleetBucketOf(t.status);
      c[b] += 1;
      if (b === "waiting") c.attention += 1;
    }
    return c;
  }, [crew]);

  const crewNeedingAttention = React.useMemo(
    () => crew.filter((t) => needsAttention(t.status)),
    [crew],
  );

  const subagents = React.useMemo(() => {
    if (isBot) return [];
    return collapseSubagentLineages(
      collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"),
    );
  }, [isBot, stream]);

  const pullRequests = React.useMemo<PullRequestInfo[]>(() => {
    if (isBot) return botPRsQuery.data?.pullRequests ?? [];
    const list: PullRequestInfo[] = [];
    if (threadPRsQuery.data?.branchPr) list.push(threadPRsQuery.data.branchPr);
    if (threadPRsQuery.data?.pullRequests) list.push(...threadPRsQuery.data.pullRequests);
    if (projectPRsQuery.data?.pullRequests) list.push(...projectPRsQuery.data.pullRequests);
    return list;
  }, [isBot, botPRsQuery.data, threadPRsQuery.data, projectPRsQuery.data]);

  const prsLoading = isBot
    ? botPRsQuery.isLoading
    : threadPRsQuery.isLoading && (!thread?.projectId || projectPRsQuery.isLoading);
  const prsError = isBot
    ? botPRsQuery.error
    : threadPRsQuery.error ?? projectPRsQuery.error;

  const botArtifacts = React.useMemo(() => {
    const files = botFilesQuery.data?.files ?? [];
    const priorityOrder = (f: BotFileEntry): number => {
      if (f.path === "SOUL.md") return 0;
      if (f.path === "CREW.md") return 1;
      if (f.path === "NOTES.md") return 2;
      if (f.path === "MEMORY.md") return 3;
      if (f.category === "report" || f.category === "render") return 4;
      return 5;
    };
    return [...files].sort((a, b) => {
      const diff = priorityOrder(a) - priorityOrder(b);
      if (diff !== 0) return diff;
      return a.path.localeCompare(b.path);
    });
  }, [botFilesQuery.data?.files]);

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

  const showNeedsYou =
    Boolean(inferredThreadNeedsYou) || (isBot && crewNeedingAttention.length > 0);

  const handleRelease = (t: Thread) => {
    release.mutate(
      { captainId: threadId, threadId: t.id },
      {
        onSuccess: () => toast.success("Removed from crew", { description: t.title }),
        onError: (err) => toast.error(err.message || "Could not remove from crew"),
      },
    );
  };

  const findPrForCrew = (t: Thread, branch?: string): PullRequestInfo | undefined => {
    const byMatched = pullRequests.find((pr) => pr.matchedThreadIds?.includes(t.id));
    if (byMatched) return byMatched;
    return findPRForBranch(pullRequests, branch);
  };

  return (
    <div
      data-slot="workspace-overview-tab"
      className={cn("flex flex-col gap-4 px-3 py-3", className)}
    >
      {/* 1. Needs you strip */}
      {showNeedsYou && (
        <section
          data-slot="needs-you-strip"
          className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-3 bg-card p-2.5"
        >
          <div className="flex items-center gap-1.5 text-micro font-medium text-foreground">
            <span className="size-2 shrink-0 rounded-full bg-foreground" />
            <span>Needs you</span>
            <span className="ml-auto text-muted-foreground-2 tabular-nums">
              {(inferredThreadNeedsYou ? 1 : 0) + crewNeedingAttention.length}
            </span>
          </div>

          {inferredThreadNeedsYou && (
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
          )}

          {isBot &&
            crewNeedingAttention.slice(0, 4).map((member) => {
              const meta = getThreadStatusMeta(member.status);
              return (
                <AppLink
                  key={member.id}
                  to={`/threads/${member.id}`}
                  onClick={(e) => {
                    if (onNavigateThread) {
                      e.preventDefault();
                      onNavigateThread(member.id);
                    }
                  }}
                  className="flex min-w-0 items-center gap-1.5 rounded-md px-2 py-1 text-caption transition-colors hover:bg-secondary"
                >
                  <FleetStatusGlyph status={member.status} size={9} />
                  {member.code && (
                    <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums">
                      {member.code}
                    </span>
                  )}
                  <span className="min-w-0 flex-1 truncate text-foreground">
                    {member.title || "Untitled thread"}
                  </span>
                  <span className="shrink-0 text-[11px] font-medium text-muted-foreground-1">
                    {meta.label}
                  </span>
                </AppLink>
              );
            })}
        </section>
      )}

      {/* 2. Active work: Crew (Bots) or Subagents (Threads) */}
      {isBot ? (
        <section data-slot="bot-crew-section" className="flex flex-col gap-2.5">
          {/* 4-cell FleetStat strip */}
          {crewQuery.isLoading ? (
            <div
              className="grid grid-cols-4 divide-x-[0.5px] divide-border-1 rounded-lg border-[0.5px] border-border-1 bg-card/60"
              aria-hidden="true"
            >
              {Array.from({ length: 4 }, (_, i) => (
                <div key={i} className="flex flex-col items-center gap-1 px-1 py-2">
                  <Skeleton className="h-4 w-5 rounded-[3px]" />
                  <Skeleton className="h-2.5 w-10 rounded-[3px]" />
                </div>
              ))}
            </div>
          ) : (
            <div className="grid grid-cols-4 divide-x-[0.5px] divide-border-1 rounded-lg border-[0.5px] border-border-1 bg-card/60">
              <FleetStat compact label="Working" value={counts.working} />
              <FleetStat compact label="Waiting" value={counts.waiting} />
              <FleetStat compact label="Need you" value={counts.attention} emphasis />
              <FleetStat compact label="Idle" value={counts.idle} />
            </div>
          )}

          {/* Crew header */}
          <div className="flex items-center justify-between gap-1.5">
            <span className="flex items-center gap-1.5 text-micro font-medium text-muted-foreground-1">
              <span>Crew</span>
              {crewQuery.isLoading ? (
                <Skeleton className="h-3.5 w-5 rounded-[4px]" />
              ) : (
                <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
                  {crew.length}
                </span>
              )}
            </span>
            <div className="flex items-center gap-1">
              <RecruitPopover captainId={threadId} crew={crew} />
              <SpawnCrewPopover
                captainId={threadId}
                botThread={thread}
                onSpawned={onNavigateThread}
              />
            </div>
          </div>

          {/* Crew list */}
          {crewQuery.isLoading ? (
            <div className="flex flex-col gap-1.5" aria-hidden="true">
              {Array.from({ length: 3 }, (_, i) => (
                <div
                  key={i}
                  className="flex flex-col gap-1.5 rounded-md border-[0.5px] border-border-1 bg-card/40 px-2.5 py-2"
                >
                  <div className="flex items-center gap-1.5">
                    <Skeleton className="size-2.5 rounded-full" />
                    <Skeleton className="h-3 w-10 rounded-[3px]" />
                    <Skeleton className="h-3 flex-1 rounded-[3px]" />
                  </div>
                  <Skeleton className="ml-4 h-2.5 w-32 rounded-[3px]" />
                </div>
              ))}
            </div>
          ) : crew.length === 0 ? (
            <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-4 text-center">
              <p className="text-caption text-foreground/85">No crew threads yet</p>
              <p className="mt-0.5 text-micro text-muted-foreground-2">
                Spawn a new crew thread or recruit an existing one.
              </p>
            </div>
          ) : (
            <div className="flex flex-col gap-0.5">
              {crew.map((member) => {
                const fleet = fleetById.get(member.id);
                const branch = fleet?.branch || member.branch;
                return (
                  <CrewRow
                    key={member.id}
                    thread={member}
                    fleet={fleet}
                    matchedPr={findPrForCrew(member, branch)}
                    onRelease={() => handleRelease(member)}
                    onNavigate={onNavigateThread}
                    releasing={
                      release.isPending && release.variables?.threadId === member.id
                    }
                  />
                );
              })}
            </div>
          )}
        </section>
      ) : (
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
                            status === "error"
                              ? "text-destructive"
                              : "text-muted-foreground-2",
                          )}
                        >
                          {running ? (
                            <TextShimmer tone="tertiary">{excerpt}</TextShimmer>
                          ) : (
                            excerpt
                          )}
                        </span>
                      )}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </section>
      )}

      {/* 3. Pull requests with stacks */}
      <div className="border-t-[0.5px] border-border-1 pt-3">
        <PRStacksSection
          pullRequests={pullRequests}
          isLoading={prsLoading}
          error={prsError}
          onRetry={() => {
            if (isBot) {
              void botPRsQuery.refetch();
            } else {
              void threadPRsQuery.refetch();
              if (thread?.projectId) void projectPRsQuery.refetch();
            }
          }}
        />
      </div>

      {/* 4. Workspace files / Artifacts */}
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
              <span>{isBot ? "Workspace files" : "Changed files"}</span>
              {isBot ? (
                botFilesQuery.isLoading ? (
                  <Skeleton className="h-3.5 w-6 rounded-[4px]" />
                ) : (
                  <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
                    {botArtifacts.length}
                  </span>
                )
              ) : gitQuery.isLoading ? (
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
            {isBot ? (
              botFilesQuery.isLoading ? (
                <div className="grid grid-cols-2 gap-1.5" aria-hidden="true">
                  {Array.from({ length: 4 }, (_, i) => (
                    <div
                      key={i}
                      className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card/50 p-2.5"
                    >
                      <Skeleton className="h-3 w-20 rounded-[3px]" />
                      <Skeleton className="h-2.5 w-full rounded-[3px]" />
                      <Skeleton className="h-2.5 w-4/5 rounded-[3px]" />
                      <Skeleton className="h-2.5 w-3/5 rounded-[3px]" />
                    </div>
                  ))}
                </div>
              ) : botArtifacts.length === 0 ? (
                <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-3 text-center text-micro text-muted-foreground-2">
                  No workspace artifacts yet.
                </div>
              ) : (
                <div className="grid grid-cols-2 gap-1.5">
                  {botArtifacts.slice(0, 8).map((file) => (
                    <BotArtifactCard
                      key={file.path}
                      file={file}
                      onOpen={onOpenBotFile}
                    />
                  ))}
                </div>
              )
            ) : gitQuery.isLoading ? (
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
                    (gitQuery.data.totalAdditions > 0 ||
                      gitQuery.data.totalDeletions > 0) && (
                      <span className="shrink-0 font-mono tabular-nums">
                        <span className="text-diff-add">
                          +{gitQuery.data.totalAdditions}
                        </span>{" "}
                        <span className="text-diff-del">
                          −{gitQuery.data.totalDeletions}
                        </span>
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
                          onOpenWorkspaceChanges
                            ? onOpenWorkspaceChanges()
                            : onOpenTab("changes")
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
                  <p className="text-micro text-muted-foreground-2">
                    Working tree is clean.
                  </p>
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
                      onOpenWorkspaceChanges
                        ? onOpenWorkspaceChanges()
                        : onOpenTab("changes")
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
      </div>

      {/* Subtle footer shortcut for Bots to jump to Setup */}
      {isBot && (
        <div className="flex items-center justify-between border-t-[0.5px] border-border-1 pt-2.5 text-micro text-muted-foreground-2">
          <span className="flex items-center gap-1.5 truncate">
            <Sparkles className="size-3 shrink-0 text-muted-foreground-3" />
            <span className="truncate">Runtime, crew defaults &amp; rules</span>
          </span>
          <button
            type="button"
            onClick={() => onOpenTab("setup")}
            className="shrink-0 cursor-pointer rounded-md px-1.5 py-0.5 font-medium text-foreground/85 transition-colors hover:bg-secondary hover:text-foreground"
          >
            Setup →
          </button>
        </div>
      )}
    </div>
  );
}
