import * as React from "react";
import { Plus, Radar, TerminalSquare, Bot as BotIcon } from "lucide-react";
import {
  useFleetSummary,
  type CaptainCard,
  type FleetBackgroundTask,
  type FleetThreadStatus,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  HarnessLogo,
  Skeleton,
  TextShimmer,
  cn,
} from "@ton618/ui";
import {
  formatCostUsd,
  formatRelativeTime,
  getThreadStatusMeta,
} from "../common/format";
import { AppLink } from "../navigation";
import { TopBar } from "../shell/topbar";
import { CaptainAvatar } from "./captain-avatar";
import { openNewCaptainDialog } from "./captain-dialog-store";
import {
  FleetStat,
  FleetStatusGlyph,
  fleetBucketOf,
  plainPreview,
  type FleetBucket,
} from "./fleet-shared";

type FleetFilter = "all" | FleetBucket | "needs-you";

const FILTERS: readonly { id: FleetFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "working", label: "Working" },
  { id: "needs-you", label: "Needs you" },
  { id: "waiting", label: "Waiting" },
  { id: "idle", label: "Idle" },
];

/** `/fleet` — Supervision board across every thread and bot. */
export function FleetPage(): React.JSX.Element {
  const fleetQuery = useFleetSummary();
  const [filter, setFilter] = React.useState<FleetFilter>("all");
  const summary = fleetQuery.data;

  const captainsById = React.useMemo(() => {
    const map = new Map<string, CaptainCard>();
    for (const c of summary?.captains ?? []) map.set(c.id, c);
    return map;
  }, [summary]);

  const threads = React.useMemo(() => {
    const list = [...(summary?.threads ?? [])];
    list.sort((a, b) => {
      const rank = (t: FleetThreadStatus) =>
        t.needsAttention ? 0 : t.status === "running" ? 1 : 2;
      const r = rank(a) - rank(b);
      if (r !== 0) return r;
      return Date.parse(b.lastActivityAt) - Date.parse(a.lastActivityAt);
    });
    return list.filter((t) => {
      if (filter === "all") return true;
      if (filter === "needs-you") return t.needsAttention;
      return fleetBucketOf(t.status) === filter;
    });
  }, [summary, filter]);

  const attention = (summary?.threads ?? []).filter((t) => t.needsAttention);
  const tasks = summary?.activeTasks ?? [];

  return (
    <div className="flex h-full min-h-0 flex-col">
      <TopBar
        title={
          <span className="flex items-center gap-2">
            <Radar className="size-4 text-muted-foreground-1" />
            Fleet
          </span>
        }
        actions={
          <Button size="sm" onClick={openNewCaptainDialog}>
            <Plus className="size-3.5" />
            New Captain
          </Button>
        }
      />

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-6 px-6 py-6">
          {/* Counts */}
          <section className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {fleetQuery.isLoading ? (
              Array.from({ length: 4 }, (_, i) => (
                <Skeleton key={i} className="h-[66px] rounded-lg" />
              ))
            ) : (
              <>
                <FleetStat
                  label="Working"
                  value={summary?.workingCount ?? 0}
                  icon={<DotGridLoader size={9} label="Working" className="text-foreground/70" />}
                  onClick={() => setFilter(filter === "working" ? "all" : "working")}
                  active={filter === "working"}
                />
                <FleetStat
                  label="Needs you"
                  value={summary?.needsAttentionCount ?? 0}
                  emphasis
                  icon={<span className="size-1.5 rounded-full bg-foreground" />}
                  onClick={() => setFilter(filter === "needs-you" ? "all" : "needs-you")}
                  active={filter === "needs-you"}
                />
                <FleetStat
                  label="Waiting"
                  value={summary?.waitingCount ?? 0}
                  icon={<span className="size-1.5 rounded-full bg-foreground/50" />}
                  onClick={() => setFilter(filter === "waiting" ? "all" : "waiting")}
                  active={filter === "waiting"}
                />
                <FleetStat
                  label="Idle"
                  value={summary?.idleCount ?? 0}
                  icon={<span className="size-1.5 rounded-full bg-muted-foreground-3" />}
                  onClick={() => setFilter(filter === "idle" ? "all" : "idle")}
                  active={filter === "idle"}
                />
              </>
            )}
          </section>

          {/* Needs you */}
          {attention.length > 0 && (
            <section className="flex flex-col gap-2">
              <SectionTitle title="Needs you" count={attention.length} />
              <div className="flex flex-col divide-y divide-border-1 overflow-hidden rounded-xl border border-border-1 bg-card">
                {attention.map((t) => (
                  <FleetThreadRow
                    key={t.threadId}
                    thread={t}
                    captain={t.captainId ? captainsById.get(t.captainId) : undefined}
                    showPreview
                  />
                ))}
              </div>
            </section>
          )}

          {/* Captains */}
          <section className="flex flex-col gap-2">
            <SectionTitle
              title="Captains"
              count={summary?.captains.length ?? 0}
              action={
                <button
                  type="button"
                  onClick={openNewCaptainDialog}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
                >
                  <Plus className="size-3" />
                  New
                </button>
              }
            />
            {(summary?.captains.length ?? 0) === 0 ? (
              <button
                type="button"
                onClick={openNewCaptainDialog}
                className="flex cursor-pointer items-center gap-3 rounded-xl border border-dashed border-border-2 px-4 py-4 text-left transition-colors hover:bg-card/60"
              >
                <span className="grid size-9 place-items-center rounded-[9px] border border-dashed border-border-3 text-muted-foreground-2">
                  <Plus className="size-4" />
                </span>
                <span className="flex flex-col">
                  <span className="text-label font-medium text-foreground">Create a Captain</span>
                  <span className="text-caption text-muted-foreground-2">
                    A captain keeps its own soul and memory, hands code to crew threads, and tells you when something needs you.
                  </span>
                </span>
              </button>
            ) : (
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {summary?.captains.map((c) => <CaptainCardTile key={c.id} captain={c} />)}
              </div>
            )}
          </section>

          {/* Background tasks */}
          <section className="flex flex-col gap-2">
            <SectionTitle title="Active background tasks" count={tasks.length} />
            {tasks.length === 0 ? (
              <EmptyLine>No subagents, shells or monitors running.</EmptyLine>
            ) : (
              <div className="flex flex-col divide-y divide-border-1 overflow-hidden rounded-xl border border-border-1 bg-card">
                {tasks.map((task, i) => (
                  <TaskRow
                    key={task.id ?? task.taskId ?? i}
                    task={task}
                    threadTitle={
                      summary?.threads.find((t) => t.threadId === task.threadId)?.title
                    }
                  />
                ))}
              </div>
            )}
          </section>

          {/* All threads */}
          <section className="flex flex-col gap-2">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5">
              <SectionTitle title="Threads" count={summary?.totalThreads ?? 0} />
              {/* Phones: the segmented filter takes its own row and scrolls if needed */}
              <div className="no-scrollbar flex max-w-full items-center gap-0.5 overflow-x-auto rounded-md bg-secondary p-0.5 max-sm:w-full">
                {FILTERS.map((f) => (
                  <button
                    key={f.id}
                    type="button"
                    onClick={() => setFilter(f.id)}
                    className={cn(
                      "h-6 shrink-0 cursor-pointer rounded-[5px] px-2 text-micro font-medium whitespace-nowrap transition-colors max-sm:flex-1",
                      filter === f.id
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    {f.label}
                  </button>
                ))}
              </div>
            </div>
            {threads.length === 0 ? (
              <EmptyLine>
                {fleetQuery.isLoading ? "Loading…" : "Nothing here right now."}
              </EmptyLine>
            ) : (
              <div className="flex flex-col divide-y divide-border-1 overflow-hidden rounded-xl border border-border-1 bg-card">
                {threads.map((t) => (
                  <FleetThreadRow
                    key={t.threadId}
                    thread={t}
                    captain={t.captainId ? captainsById.get(t.captainId) : undefined}
                    isCaptain={captainsById.has(t.threadId)}
                  />
                ))}
              </div>
            )}
          </section>
        </div>
      </div>
    </div>
  );
}

function SectionTitle({
  title,
  count,
  action,
}: {
  title: string;
  count?: number;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex items-center justify-between gap-2">
      <h2 className="flex items-center gap-1.5 text-caption font-medium text-muted-foreground-1">
        {title}
        {typeof count === "number" && (
          <span className="text-muted-foreground-3 tabular-nums">{count}</span>
        )}
      </h2>
      {action}
    </div>
  );
}

function EmptyLine({ children }: { children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="rounded-xl border border-dashed border-border-2 px-4 py-3 text-caption text-muted-foreground-2">
      {children}
    </div>
  );
}

function FleetThreadRow({
  thread,
  captain,
  isCaptain = false,
  showPreview = false,
}: {
  thread: FleetThreadStatus;
  captain?: CaptainCard;
  isCaptain?: boolean;
  showPreview?: boolean;
}): React.JSX.Element {
  const meta = getThreadStatusMeta(thread.status);
  const to = isCaptain ? `/bots/${thread.threadId}` : `/threads/${thread.threadId}`;
  return (
    <AppLink
      to={to}
      className="group/fleet flex min-w-0 items-start gap-3 px-3 py-2.5 transition-colors hover:bg-card-hover"
    >
      <span className="mt-1">
        <FleetStatusGlyph status={thread.status} size={11} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-2">
          {meta.tone === "working" ? (
            <TextShimmer tone="primary" className="min-w-0 truncate text-label font-medium">
              {thread.title || "Untitled thread"}
            </TextShimmer>
          ) : (
            <span className="min-w-0 truncate text-label font-medium text-foreground">
              {thread.title || "Untitled thread"}
            </span>
          )}
          {isCaptain && (
            <span className="shrink-0 rounded-sm bg-secondary px-1 text-[10px] leading-4 font-medium text-muted-foreground-1">
              Captain
            </span>
          )}
        </span>
        <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
          <HarnessLogo harness={thread.harness} size={10} />
          <span className={cn("shrink-0", thread.needsAttention && "font-medium text-foreground")}>
            {meta.label}
          </span>
          {thread.targetName && (
            <span className="min-w-0 truncate">· {thread.targetName}</span>
          )}
          {thread.branch && (
            <span className="min-w-0 truncate font-mono">· {thread.branch}</span>
          )}
          {thread.activeTasksCount > 0 && (
            <span className="shrink-0">
              · {thread.activeTasksCount} task{thread.activeTasksCount === 1 ? "" : "s"}
            </span>
          )}
        </span>
        {(showPreview || thread.needsAttention) && thread.lastPreview && (
          <span className="line-clamp-2 text-caption text-muted-foreground-1">
            {plainPreview(thread.lastPreview)}
          </span>
        )}
      </span>
      <span className="flex shrink-0 flex-col items-end gap-1">
        <span className="text-micro text-muted-foreground-3 tabular-nums">
          {formatRelativeTime(thread.lastActivityAt)}
        </span>
        {captain ? (
          <span className="flex items-center gap-1 text-micro text-muted-foreground-2" title={`Crew of ${captain.title}`}>
            <CaptainAvatar avatar={captain.captainAvatar} name={captain.title} seed={captain.id} size={14} />
            <span className="max-w-[90px] truncate">{captain.title}</span>
          </span>
        ) : thread.totalCostUsd > 0 ? (
          <span className="text-micro text-muted-foreground-3 tabular-nums">
            {formatCostUsd(thread.totalCostUsd)}
          </span>
        ) : null}
      </span>
    </AppLink>
  );
}

function CaptainCardTile({ captain }: { captain: CaptainCard }): React.JSX.Element {
  const working = captain.status === "running";
  return (
    <AppLink
      to={`/bots/${captain.id}`}
      className="group/cap flex min-w-0 items-start gap-3 rounded-xl border border-border-1 bg-card px-3 py-3 transition-colors hover:bg-card-hover"
    >
      <span className="relative shrink-0">
        <CaptainAvatar avatar={captain.captainAvatar} name={captain.title} seed={captain.id} size={36} />
        {captain.needsYou && (
          <span className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-foreground ring-2 ring-card" />
        )}
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-1.5">
          <span className="min-w-0 truncate text-label font-medium text-foreground">
            {captain.title || "Captain"}
          </span>
          {working && <DotGridLoader size={9} label="Working" className="text-foreground/70" />}
        </span>
        <span className="line-clamp-2 text-caption text-muted-foreground-1">
          {captain.captainDescription || plainPreview(captain.preview) || "No mission yet"}
        </span>
        <span className="mt-1 flex items-center gap-2 text-micro text-muted-foreground-2 tabular-nums">
          <span>{captain.crewCount} crew</span>
          {captain.openCrewCount > 0 && <span>· {captain.openCrewCount} active</span>}
          {captain.needsYou && <span className="font-medium text-foreground">· Needs you</span>}
          <span className="ml-auto text-muted-foreground-3">
            {formatRelativeTime(captain.lastActivityAt)}
          </span>
        </span>
      </span>
    </AppLink>
  );
}

function TaskRow({
  task,
  threadTitle,
}: {
  task: FleetBackgroundTask;
  threadTitle?: string;
}): React.JSX.Element {
  const Icon = task.kind === "shell" || String(task.kind) === "monitor" ? TerminalSquare : BotIcon;
  const content = (
    <>
      <Icon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1" />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-1.5">
          <span className="min-w-0 truncate text-caption font-medium text-foreground">
            {task.title || task.command || task.kind}
          </span>
          {task.status === "running" && (
            <DotGridLoader size={9} label="Running" className="text-foreground/70" />
          )}
        </span>
        <span className="min-w-0 truncate text-micro text-muted-foreground-2">
          {task.liveActivity ? (
            <TextShimmer tone="tertiary">{task.liveActivity}</TextShimmer>
          ) : (
            <span className="capitalize">{task.kind}</span>
          )}
          {threadTitle ? ` · ${threadTitle}` : ""}
        </span>
      </span>
      <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
        {formatRelativeTime(task.startedAt)}
      </span>
    </>
  );
  return task.threadId ? (
    <AppLink
      to={`/threads/${task.threadId}`}
      className="flex min-w-0 items-start gap-2.5 px-3 py-2 transition-colors hover:bg-card-hover"
    >
      {content}
    </AppLink>
  ) : (
    <div className="flex min-w-0 items-start gap-2.5 px-3 py-2">{content}</div>
  );
}
