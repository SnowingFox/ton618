import * as React from "react";
import { useParams } from "react-router-dom";
import {
  ChevronLeft,
  PanelRightClose,
  PanelRightOpen,
  Pencil,
  Radar,
  Search,
  UserMinus,
  UserPlus,
  Users,
  X,
} from "lucide-react";
import {
  useCaptainCrew,
  useCaptains,
  useFleetSummary,
  useRecruitCaptainCrew,
  useReleaseCaptainCrew,
  useThread,
  useThreads,
  type FleetThreadStatus,
  type Thread,
} from "@ton618/core";
import {
  HarnessLogo,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Sheet,
  SheetContent,
  SheetTitle,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { AppLink } from "../navigation";
import { RouteErrorBoundary } from "../shell/route-error-boundary";
import { TopBarTrailing } from "../shell/topbar";
import { ThreadPage } from "../thread/thread-page";
import { BotSoulMemory } from "./bot-soul-panel";
import { CaptainAvatar } from "./captain-avatar";
import { openEditCaptainDialog } from "./captain-dialog-store";
import {
  FleetStat,
  FleetStatusGlyph,
  fleetBucketOf,
  needsAttention,
  plainPreview,
} from "./fleet-shared";

const PANEL_STORAGE_KEY = "ton618.captain.crewPanelOpen";
const PANEL_VIEW_STORAGE_KEY = "ton618.bot.panelView";

type PanelView = "crew" | "soul";

function usePanelView(): [PanelView, (view: PanelView) => void] {
  const [view, setViewState] = React.useState<PanelView>(() => {
    if (typeof window === "undefined") return "crew";
    return window.localStorage.getItem(PANEL_VIEW_STORAGE_KEY) === "soul" ? "soul" : "crew";
  });
  const setView = React.useCallback((next: PanelView) => {
    setViewState(next);
    try {
      window.localStorage.setItem(PANEL_VIEW_STORAGE_KEY, next);
    } catch {
      // ignore
    }
  }, []);
  return [view, setView];
}

function usePanelOpen(): [boolean, (open: boolean) => void] {
  const [open, setOpenState] = React.useState(() => {
    if (typeof window === "undefined") return true;
    return window.localStorage.getItem(PANEL_STORAGE_KEY) !== "false";
  });
  const setOpen = React.useCallback((next: boolean) => {
    setOpenState(next);
    try {
      window.localStorage.setItem(PANEL_STORAGE_KEY, String(next));
    } catch {
      // ignore
    }
  }, []);
  return [open, setOpen];
}

/**
 * `/bots/:threadId` — a bot (captain thread) IS a thread: its own conversation on the
 * left (the regular thread page) and the crew / soul & memory panel on the right.
 */
const LG_QUERY = "(min-width: 1024px)";

export function CaptainPage(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const [panelOpen, setPanelOpen] = usePanelOpen();
  // Below `lg` the crew panel is a pushed view (phones) / right sheet (tablets).
  const [crewSheetOpen, setCrewSheetOpen] = React.useState(false);

  // Close the sheet when switching captains or growing past `lg` (docked panel takes over).
  React.useEffect(() => {
    setCrewSheetOpen(false);
  }, [threadId]);
  React.useEffect(() => {
    if (typeof window === "undefined" || !window.matchMedia) return;
    const mql = window.matchMedia(LG_QUERY);
    const onChange = () => {
      if (mql.matches) setCrewSheetOpen(false);
    };
    mql.addEventListener("change", onChange);
    return () => mql.removeEventListener("change", onChange);
  }, []);

  return (
    <div className="flex h-full min-h-0 w-full">
      <div className="relative flex min-w-0 flex-1 flex-col">
        <RouteErrorBoundary resetKey={threadId}>
          <TopBarTrailing
            value={
              threadId ? (
                <CrewSheetButton
                  captainId={threadId}
                  onClick={() => setCrewSheetOpen(true)}
                />
              ) : null
            }
          >
            <ThreadPage />
          </TopBarTrailing>
        </RouteErrorBoundary>
      </div>
      {threadId && (
        <RouteErrorBoundary resetKey={`crew:${threadId}`}>
          {panelOpen ? (
            <CrewPanel captainId={threadId} onCollapse={() => setPanelOpen(false)} />
          ) : (
            <CollapsedCrewRail captainId={threadId} onExpand={() => setPanelOpen(true)} />
          )}
          <Sheet open={crewSheetOpen} onOpenChange={setCrewSheetOpen}>
            <SheetContent
              side="right"
              showCloseButton={false}
              className="gap-0 bg-panel p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-[380px] max-sm:data-[side=right]:border-l-0 lg:hidden"
            >
              <CrewPanel
                variant="sheet"
                captainId={threadId}
                onCollapse={() => setCrewSheetOpen(false)}
              />
            </SheetContent>
          </Sheet>
        </RouteErrorBoundary>
      )}
    </div>
  );
}

/** Thread TopBar button (below `lg`) that opens the crew view. */
function CrewSheetButton({
  captainId,
  onClick,
}: {
  captainId: string;
  onClick: () => void;
}): React.JSX.Element {
  const crewQuery = useCaptainCrew(captainId);
  const crew = crewQuery.data ?? [];
  const attention = crew.filter((t) => needsAttention(t.status)).length;
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={`Crew (${crew.length})${attention > 0 ? `, ${attention} need you` : ""}`}
      className="relative inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md border border-border-1 bg-card px-2 text-micro font-medium text-foreground transition-colors hover:bg-card-hover lg:hidden"
    >
      <Users className="size-3.5 text-muted-foreground-1" />
      <span className="tabular-nums">{crew.length}</span>
      {attention > 0 && (
        <span className="absolute -top-0.5 -right-0.5 size-2 rounded-full bg-foreground ring-2 ring-panel" />
      )}
    </button>
  );
}

/* -------------------------------------------------------------------------- */
/* Collapsed rail                                                              */
/* -------------------------------------------------------------------------- */

function CollapsedCrewRail({
  captainId,
  onExpand,
}: {
  captainId: string;
  onExpand: () => void;
}): React.JSX.Element {
  const crewQuery = useCaptainCrew(captainId);
  const crew = crewQuery.data ?? [];
  const attention = crew.filter((t) => needsAttention(t.status)).length;
  return (
    <aside className="hidden w-11 shrink-0 flex-col items-center gap-2 border-l border-border-1 bg-panel py-2 lg:flex">
      <Tooltip>
        <TooltipTrigger
          render={
            <button
              type="button"
              onClick={onExpand}
              aria-label="Show panel"
              className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
            />
          }
        >
          <PanelRightOpen className="size-4" />
        </TooltipTrigger>
        <TooltipContent side="left">Show panel</TooltipContent>
      </Tooltip>
      <span className="text-micro text-muted-foreground-2 tabular-nums">{crew.length}</span>
      {attention > 0 && (
        <span
          title={`${attention} need you`}
          className="size-2 rounded-full bg-foreground"
        />
      )}
    </aside>
  );
}

/* -------------------------------------------------------------------------- */
/* Crew panel                                                                  */
/* -------------------------------------------------------------------------- */

function CrewPanel({
  captainId,
  onCollapse,
  variant = "docked",
}: {
  captainId: string;
  onCollapse: () => void;
  /** `docked`: right column at `lg+`. `sheet`: full-screen pushed view / right sheet below `lg`. */
  variant?: "docked" | "sheet";
}): React.JSX.Element {
  const isSheet = variant === "sheet";
  const [view, setView] = usePanelView();
  const captainsQuery = useCaptains();
  const threadQuery = useThread(captainId);
  const crewQuery = useCaptainCrew(captainId, { refetchInterval: 5_000 });
  const fleetQuery = useFleetSummary();
  const release = useReleaseCaptainCrew();

  const card = (captainsQuery.data ?? []).find((c) => c.id === captainId);
  const thread = threadQuery.data?.thread;
  const isCaptain = Boolean(card || thread?.isCaptain);
  const name = card?.title || thread?.title || "Bot";
  const avatar = card?.captainAvatar ?? thread?.captainAvatar;
  const mission = card?.captainDescription ?? thread?.captainDescription;

  const crew = React.useMemo(
    () =>
      [...(crewQuery.data ?? [])].sort((a, b) => {
        const aa = needsAttention(a.status) ? 0 : a.status === "running" ? 1 : 2;
        const bb = needsAttention(b.status) ? 0 : b.status === "running" ? 1 : 2;
        if (aa !== bb) return aa - bb;
        return Date.parse(b.lastActivityAt) - Date.parse(a.lastActivityAt);
      }),
    [crewQuery.data],
  );

  const fleetById = React.useMemo(() => {
    const map = new Map<string, FleetThreadStatus>();
    for (const t of fleetQuery.data?.threads ?? []) map.set(t.threadId, t);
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

  const handleRelease = (t: Thread) => {
    release.mutate(
      { captainId, threadId: t.id },
      {
        onSuccess: () => toast.success("Removed from crew", { description: t.title }),
        onError: (err) => toast.error(err.message || "Could not remove from crew"),
      },
    );
  };

  return (
    <aside
      data-slot="crew-panel"
      data-variant={variant}
      className={cn(
        "flex-col bg-panel",
        isSheet
          ? "flex h-full w-full pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)]"
          : "hidden w-[288px] shrink-0 border-l border-border-1 lg:flex",
      )}
    >
      {/* Header */}
      {isSheet ? (
        <div className="flex h-12 shrink-0 items-center gap-1 border-b border-border-1 px-2">
          <button
            type="button"
            onClick={onCollapse}
            aria-label="Back to Bot"
            className="inline-flex size-8 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 hover:bg-secondary hover:text-foreground sm:hidden"
          >
            <ChevronLeft className="size-4" />
          </button>
          <SheetTitle className="min-w-0 flex-1 truncate pl-1 text-label font-medium text-foreground sm:pl-1.5">
            {name}
          </SheetTitle>
          <button
            type="button"
            onClick={onCollapse}
            aria-label="Close panel"
            className="hidden size-8 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 hover:bg-secondary hover:text-foreground sm:inline-flex"
          >
            <X className="size-4" />
          </button>
        </div>
      ) : (
      <div className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border-1 px-3">
        <span className="text-caption font-medium text-foreground">Bot</span>
        <span className="flex items-center gap-0.5">
          <Tooltip>
            <TooltipTrigger
              render={
                <button
                  type="button"
                  onClick={onCollapse}
                  aria-label="Hide panel"
                  className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <PanelRightClose className="size-4" />
            </TooltipTrigger>
            <TooltipContent side="bottom">Hide panel</TooltipContent>
          </Tooltip>
        </span>
      </div>
      )}

      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
        {/* Identity */}
        <div className="flex items-start gap-2.5 px-3 pt-3 pb-2">
          <CaptainAvatar avatar={avatar} name={name} size={36} />
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <div className="flex items-center gap-1">
              <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
                {name}
              </span>
              {isCaptain && (
                <button
                  type="button"
                  onClick={() => openEditCaptainDialog(captainId)}
                  aria-label="Edit Bot"
                  className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
                >
                  <Pencil className="size-3" />
                </button>
              )}
            </div>
            <p className="line-clamp-3 text-micro text-muted-foreground-1">
              {isCaptain
                ? mission || "No description yet. Tell your bot what it is for."
                : "This thread isn’t a bot."}
            </p>
          </div>
        </div>

        {isCaptain && (
          <div className="mx-3 mb-3 flex items-center gap-1 rounded-md bg-secondary p-0.5">
            {(
              [
                { id: "crew", label: "Crew" },
                { id: "soul", label: "Soul & Memory" },
              ] as const
            ).map((t) => (
              <button
                key={t.id}
                type="button"
                aria-pressed={view === t.id}
                onClick={() => setView(t.id)}
                className={cn(
                  "h-6 flex-1 cursor-pointer rounded-[5px] text-micro font-medium tabular-nums transition-colors",
                  view === t.id
                    ? "bg-popover text-foreground shadow-plate"
                    : "text-muted-foreground-1 hover:text-foreground",
                )}
              >
                {t.label}
              </button>
            ))}
          </div>
        )}

        {isCaptain && view === "soul" ? (
          <BotSoulMemory botId={captainId} />
        ) : (
          <>
            {/* Crew stats */}
            <div className="mx-3 mb-3 grid grid-cols-4 divide-x divide-border-1 rounded-lg border border-border-1 bg-card/60">
              <FleetStat compact label="Working" value={counts.working} />
              <FleetStat compact label="Waiting" value={counts.waiting} />
              <FleetStat compact label="Need you" value={counts.attention} emphasis />
              <FleetStat compact label="Idle" value={counts.idle} />
            </div>

            {/* Crew list */}
            <div className="flex items-center justify-between border-t border-border-1 px-3 pt-2.5 pb-1">
              <span className="text-micro font-medium text-muted-foreground-2">
                Crew · {crew.length}
              </span>
              {isCaptain && <RecruitPopover captainId={captainId} crew={crew} />}
            </div>

            <div className="flex flex-col gap-0.5 px-1.5 pb-3">
              {crewQuery.isLoading ? (
                <div className="px-2 py-3 text-micro text-muted-foreground-3">Loading crew…</div>
              ) : crew.length === 0 ? (
                <div className="mx-1.5 mt-1 rounded-lg border border-dashed border-border-2 px-3 py-4 text-center">
                  <p className="text-caption text-foreground/85">No crew yet</p>
                  <p className="mt-0.5 text-micro text-muted-foreground-2">
                    Recruit existing threads, or ask the bot to start new ones.
                  </p>
                </div>
              ) : (
                crew.map((t) => (
                  <CrewRow
                    key={t.id}
                    thread={t}
                    fleet={fleetById.get(t.id)}
                    onRelease={() => handleRelease(t)}
                    onNavigate={isSheet ? onCollapse : undefined}
                    releasing={release.isPending && release.variables?.threadId === t.id}
                  />
                ))
              )}
            </div>
          </>
        )}
      </div>

      <div className="shrink-0 border-t border-border-1 p-2">
        <AppLink
          to="/fleet"
          onClick={isSheet ? onCollapse : undefined}
          className="flex h-7 items-center gap-1.5 rounded-md px-2 text-micro text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <Radar className="size-3.5" />
          Fleet overview
          {fleetQuery.data && (
            <span className="ml-auto tabular-nums text-muted-foreground-3">
              {fleetQuery.data.workingCount} working · {fleetQuery.data.needsAttentionCount} need you
            </span>
          )}
        </AppLink>
      </div>
    </aside>
  );
}

function CrewRow({
  thread,
  fleet,
  onRelease,
  onNavigate,
  releasing,
}: {
  thread: Thread;
  fleet?: FleetThreadStatus;
  onRelease: () => void;
  onNavigate?: () => void;
  releasing: boolean;
}): React.JSX.Element {
  const meta = getThreadStatusMeta(thread.status);
  const attention = needsAttention(thread.status);
  const preview = plainPreview(fleet?.lastPreview);
  const tasks = fleet?.activeTasksCount ?? 0;

  return (
    <div className="group/crew relative rounded-md transition-colors hover:bg-secondary">
      <AppLink
        to={`/threads/${thread.id}`}
        onClick={onNavigate}
        className="flex min-w-0 flex-col gap-0.5 px-2 py-1.5 pr-8 outline-none"
      >
        <span className="flex min-w-0 items-center gap-1.5">
          <FleetStatusGlyph status={thread.status} size={10} />
          <span
            className={cn(
              "min-w-0 flex-1 truncate text-caption",
              attention ? "font-medium text-foreground" : "text-foreground/85",
            )}
          >
            {thread.title || "Untitled thread"}
          </span>
          <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums transition-opacity group-hover/crew:opacity-0 pointer-coarse:opacity-0">
            {formatRelativeTime(thread.lastActivityAt)}
          </span>
        </span>
        <span className="flex min-w-0 items-center gap-1.5 pl-[16px] text-micro text-muted-foreground-2">
          <HarnessLogo harness={thread.harness} size={10} />
          <span className={cn("shrink-0", attention && "font-medium text-foreground")}>
            {meta.label}
          </span>
          {tasks > 0 && (
            <span className="shrink-0 text-muted-foreground-3">· {tasks} task{tasks === 1 ? "" : "s"}</span>
          )}
          {fleet?.branch && (
            <span className="min-w-0 truncate font-mono text-muted-foreground-3">· {fleet.branch}</span>
          )}
        </span>
        {preview && (
          <span className="line-clamp-2 pl-[16px] text-micro text-muted-foreground-2">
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

function RecruitPopover({
  captainId,
  crew,
}: {
  captainId: string;
  crew: Thread[];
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
      .filter((t) => !q || (t.title || "").toLowerCase().includes(q))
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
        <UserPlus className="size-3.5" />
        Recruit
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(18rem,calc(100vw-1.5rem))] gap-0 p-0">
        <div className="flex items-center gap-1.5 border-b border-border-1 px-2.5">
          <Search className="size-3.5 text-muted-foreground-2" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Recruit a thread…"
            className="h-9 min-w-0 flex-1 bg-transparent text-caption outline-none placeholder:text-muted-foreground-3"
          />
        </div>
        <div className="max-h-72 overflow-y-auto p-1">
          {threadsQuery.isLoading ? (
            <div className="px-2 py-3 text-micro text-muted-foreground-3">Loading threads…</div>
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
                <span className="min-w-0 flex-1 truncate text-caption text-foreground/90">
                  {t.title || "Untitled thread"}
                </span>
                {t.captainId ? (
                  <span className="shrink-0 text-micro text-muted-foreground-3">Other crew</span>
                ) : (
                  <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                    {formatRelativeTime(t.lastActivityAt)}
                  </span>
                )}
              </button>
            ))
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}
