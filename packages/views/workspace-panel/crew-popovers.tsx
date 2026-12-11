import * as React from "react";
import { Plus, Search, UserPlus } from "lucide-react";
import {
  useCreateThread,
  useIssues,
  useRecruitCaptainCrew,
  useThreads,
  type EffortLevel,
  type Issue,
  type Thread,
} from "@ton618/core";
import {
  Button,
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
  Switch,
  toast,
} from "@ton618/ui";
import { FleetStatusGlyph } from "../captains/fleet-shared";
import { formatRelativeTime } from "../common/format";
import { crewRunsOnCloud } from "../machines/sandbox-model";
import { useNavigation } from "../navigation";
import { PanelIconButton } from "./issue-primitives";

const TEXT_TRIGGER_CLASS =
  "inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground";

/* -------------------------------------------------------------------------- */
/* Recruit an existing thread                                                 */
/* -------------------------------------------------------------------------- */

export function RecruitPopover({
  captainId,
  crew,
  iconOnly = false,
}: {
  captainId: string;
  crew: readonly Thread[];
  /** Square icon trigger (section header actions). */
  iconOnly?: boolean;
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

  const trigger = iconOnly ? (
    <PanelIconButton aria-label="Recruit a thread" title="Recruit a thread" />
  ) : (
    <button type="button" className={TEXT_TRIGGER_CLASS} />
  );

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={trigger}>
        <UserPlus className="size-3" />
        {!iconOnly && <span>Recruit</span>}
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
            <div className="px-2 py-3 text-micro text-muted-foreground-3">No threads to recruit</div>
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
/* Spawn a crew thread                                                        */
/* -------------------------------------------------------------------------- */

const NO_ISSUE = "__none__";

export function SpawnCrewPopover({
  captainId,
  botThread,
  onSpawned,
  iconOnly = false,
}: {
  captainId: string;
  botThread?: Thread;
  onSpawned?: (threadId: string) => void;
  iconOnly?: boolean;
}): React.JSX.Element {
  const nav = useNavigation();
  const [open, setOpen] = React.useState(false);
  const [title, setTitle] = React.useState("");
  const [branch, setBranch] = React.useState("");
  const [issueId, setIssueId] = React.useState<string>(NO_ISSUE);
  const [createWorktree, setCreateWorktree] = React.useState(true);
  const [prompt, setPrompt] = React.useState("");

  const createThread = useCreateThread();
  // Bots only offer their own issues, never the whole project's.
  const issuesQuery = useIssues({ captainId, status: "open" }, { enabled: open });
  const openIssues = issuesQuery.data ?? [];

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const pickedIssue = openIssues.find((i) => i.id === issueId);
    const resolvedTitle = title.trim() || pickedIssue?.title || "New crew thread";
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
          if (onSpawned) onSpawned(created.id);
          else nav.push(`/threads/${created.id}`);
        },
        onError: (err) => toast.error(err.message || "Could not start crew thread"),
      },
    );
  };

  const trigger = iconOnly ? (
    <PanelIconButton aria-label="Spawn crew thread" title="Spawn crew thread" />
  ) : (
    <button
      type="button"
      className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-button px-1.5 text-micro font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
    />
  );

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={trigger}>
        <Plus className="size-3" />
        {!iconOnly && <span>Spawn crew</span>}
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(20rem,calc(100vw-1.5rem))] p-3">
        <form onSubmit={handleSubmit} className="flex flex-col gap-2.5">
          <div className="flex items-center justify-between gap-2">
            <span className="text-caption font-medium text-foreground">Spawn crew thread</span>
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
                <Switch size="sm" checked={createWorktree} onCheckedChange={setCreateWorktree} />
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
            <Button type="button" variant="ghost" size="xs" onClick={() => setOpen(false)}>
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
/* Spawn crew straight from an issue                                          */
/* -------------------------------------------------------------------------- */

/**
 * Starts a crew thread working on `issue`, using the bot's crew defaults
 * (or the thread's own runtime for ordinary threads).
 */
export function useSpawnCrewForIssue({
  threadId,
  thread,
  isBot,
  onNavigateThread,
}: {
  threadId: string;
  thread?: Thread;
  isBot: boolean;
  onNavigateThread?: (threadId: string) => void;
}): { spawn: (issue: Issue) => void; spawningIssueId: string | null } {
  const nav = useNavigation();
  const createThread = useCreateThread();
  const [spawningIssueId, setSpawningIssueId] = React.useState<string | null>(null);

  const spawn = React.useCallback(
    (issue: Issue) => {
      setSpawningIssueId(issue.id);
      const cfg = thread?.botConfig;
      const initialMessage = [
        `Work on issue ${issue.code}: ${issue.title}`,
        issue.description?.trim() ? `\n${issue.description.trim()}` : "",
      ]
        .filter(Boolean)
        .join("\n");

      createThread.mutate(
        {
          captainId: isBot ? threadId : thread?.captainId,
          projectId: issue.projectId ?? thread?.projectId,
          // Crew on cloud: every crew thread gets its own sandbox.
          runOn: crewRunsOnCloud(cfg) ? "cloud" : undefined,
          targetId: crewRunsOnCloud(cfg) ? undefined : (cfg?.crewTargetId ?? thread?.targetId),
          cwd: issue.projectId || thread?.projectId ? undefined : thread?.cwd,
          issueId: issue.id,
          createWorktree: true,
          title: issue.title,
          harness: cfg?.crewHarness ?? thread?.harness,
          modelKey: cfg?.crewModelKey ?? thread?.modelKey,
          routeId: cfg?.crewRouteId ?? thread?.routeId,
          effort: (cfg?.crewEffort as EffortLevel | undefined) ?? thread?.effort,
          initialMessage,
        },
        {
          onSuccess: (created) => {
            setSpawningIssueId(null);
            toast.success(`Spawned crew for ${issue.code}`, { description: created.title });
            if (onNavigateThread) onNavigateThread(created.id);
            else nav.push(`/threads/${created.id}`);
          },
          onError: (err) => {
            setSpawningIssueId(null);
            toast.error(err.message || "Couldn't spawn crew thread");
          },
        },
      );
    },
    [createThread, isBot, nav, onNavigateThread, thread, threadId],
  );

  return { spawn, spawningIssueId };
}
