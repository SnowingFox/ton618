import * as React from "react";
import { ChevronRight, MoreHorizontal, Pencil, Plus, Radar, Workflow } from "lucide-react";
import {
  useCaptains,
  type CaptainCard,
  type Thread,
} from "@ton618/core";
import { Pressable,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Skeleton,
  TextShimmer,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { ThreadEntityChip } from "../entities";
import { ThreadGlyph } from "../entities/thread-glyph";
import { AppLink, captainRoutePath, useNavigation } from "../navigation";
import { CaptainAvatar } from "./captain-avatar";
import { plainPreview } from "./fleet-shared";
import {
  openEditCaptainDialog,
  openNewCaptainDialog,
} from "./captain-dialog-store";

const EXPANDED_STORAGE_KEY = "ton618.sidebar.captains.expanded";

function readExpanded(): Record<string, boolean> {
  if (typeof window === "undefined") return {};
  try {
    const raw = window.localStorage.getItem(EXPANDED_STORAGE_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : {};
    return parsed && typeof parsed === "object"
      ? (parsed as Record<string, boolean>)
      : {};
  } catch {
    return {};
  }
}

function useExpandedCaptains() {
  const [expanded, setExpanded] = React.useState<Record<string, boolean>>(() =>
    readExpanded(),
  );
  const toggle = React.useCallback((id: string) => {
    setExpanded((prev) => {
      const next = { ...prev, [id]: !prev[id] };
      try {
        window.localStorage.setItem(EXPANDED_STORAGE_KEY, JSON.stringify(next));
      } catch {
        // ignore
      }
      return next;
    });
  }, []);
  return { expanded, toggle };
}

/* -------------------------------------------------------------------------- */
/* Captain row                                                                 */
/* -------------------------------------------------------------------------- */

export interface CaptainRowProps {
  captain: CaptainCard;
  crew: Thread[];
  active: boolean;
  activeThreadPath: string;
  expanded: boolean;
  onToggleExpanded: () => void;
  onNavigate?: () => void;
}

export function CaptainRow({
  captain,
  crew,
  active,
  activeThreadPath,
  expanded,
  onToggleExpanded,
  onNavigate,
}: CaptainRowProps): React.JSX.Element {
  const working = captain.status === "running";
  const waitingOnYou =
    captain.status === "awaiting_approval" ||
    captain.status === "awaiting_plan" ||
    captain.status === "awaiting_question";
  const needsYou = captain.needsYou || waitingOnYou;
  const crewCount = Math.max(captain.crewCount ?? 0, crew.length);
  const openCrew = Math.max(
    captain.openCrewCount ?? 0,
    crew.filter((t) => t.status !== "idle" && t.status !== "archived").length,
  );
  const canExpand = crew.length > 0;
  const name = captain.title || "Captain";
  const preview = plainPreview(captain.preview);

  let secondary: React.ReactNode;
  if (needsYou) {
    secondary = (
      <span className="min-w-0 flex-1 truncate font-medium text-foreground">
        {waitingOnYou ? getThreadStatusMeta(captain.status).label : "Crew needs you"}
      </span>
    );
  } else if (working) {
    secondary = (
      <TextShimmer tone="secondary" className="min-w-0 flex-1 truncate">
        {preview || "Working…"}
      </TextShimmer>
    );
  } else if (preview) {
    secondary = <span className="min-w-0 flex-1 truncate">{preview}</span>;
  } else {
    secondary = (
      <span className="min-w-0 flex-1 truncate text-muted-foreground-3">
        No messages yet
      </span>
    );
  }

  return (
    <div className="flex min-w-0 flex-col">
      <div
        className={cn(
          "group/captain relative flex min-w-0 items-center overflow-hidden rounded-md transition-colors",
          active ? "bg-foreground/[0.055] dark:bg-white/[0.085]" : "hover:bg-row-hover",
        )}
      >
        <AppLink
          to={captainRoutePath(captain)}
          aria-current={active ? "page" : undefined}
          onClick={onNavigate}
          className="flex min-w-0 flex-1 items-center h-[52px] gap-2.5 pr-2 pl-1.5 outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring/40"
        >
          <span className="relative flex shrink-0">
            <CaptainAvatar
              avatar={captain.captainAvatar}
              name={name}
              seed={captain.id}
              size={32}
            />
            {needsYou && (
              <span
                title="Needs you"
                className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-foreground ring-2 ring-chrome"
              />
            )}
            {working && !needsYou && (
              <span className="absolute -right-1 -bottom-1 grid size-3.5 place-items-center rounded-[4px] bg-chrome text-foreground/80 shadow-plate">
                <DotGridLoader size={8} label="Working" />
              </span>
            )}
          </span>
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="flex min-w-0 items-center gap-1">
              <span
                className={cn(
                  "mask-fade-r min-w-0 flex-1 overflow-hidden text-[13px] leading-4 whitespace-nowrap",
                  active || needsYou
                    ? "font-medium text-foreground"
                    : "text-foreground/85",
                )}
              >
                {name}
              </span>
              {/* Fixed slot shared with the hover actions (absolute, top-right) */}
              <span className="w-[44px] shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums transition-opacity duration-100 group-hover/captain:opacity-0 group-has-[:focus-visible]/captain:opacity-0">
                {formatRelativeTime(captain.lastActivityAt)}
              </span>
            </span>
            <span className="flex min-w-0 items-center gap-1 text-[11.5px] leading-4 text-muted-foreground-2">
              {secondary}
              {crewCount > 0 && (
                <span className="ml-auto shrink-0 pl-1 text-muted-foreground-3 tabular-nums">
                  {openCrew > 0 ? `${openCrew}/${crewCount}` : crewCount} crew
                </span>
              )}
            </span>
          </span>
        </AppLink>

        {/* Hover actions */}
        <div className="absolute top-2 right-2 flex w-[44px] items-center justify-end gap-0.5 pointer-events-none opacity-0 transition-opacity duration-100 group-hover/captain:pointer-events-auto group-hover/captain:opacity-100 group-has-[:focus-visible]/captain:pointer-events-auto group-has-[:focus-visible]/captain:opacity-100">
          {canExpand && (
            <Pressable
              type="button"
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                onToggleExpanded();
              }}
              aria-expanded={expanded}
              aria-label={expanded ? "Hide crew threads" : "Show crew threads"}
              className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary-hover hover:text-foreground"
            >
              <ChevronRight
                className={cn(
                  "size-3 transition-transform duration-150",
                  expanded && "rotate-90",
                )}
              />
            </Pressable>
          )}
          <Pressable
            type="button"
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              openEditCaptainDialog(captain.id);
            }}
            aria-label="Edit Captain"
            className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary-hover hover:text-foreground"
          >
            <Pencil className="size-3" />
          </Pressable>
        </div>
      </div>

      {expanded && crew.length > 0 && (
        <div className="animate-rise-in ml-[22px] flex flex-col gap-px border-l border-border-1 py-0.5 pl-2">
          {crew.map((t) => {
            const meta = getThreadStatusMeta(t.status);
            const isActive = activeThreadPath === `/threads/${t.id}`;
            return (
              <ThreadEntityChip
                key={t.id}
                thread={t}
                variant="reference"
                linkProps={{ onClick: onNavigate }}
                className={cn(
                  "flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-1 text-micro transition-colors",
                  isActive
                    ? "bg-row-active text-foreground"
                    : "text-foreground/80 hover:bg-row-hover",
                )}
              >
                <ThreadGlyph threadId={t.id} status={t.status} size={12} />
                {meta.tone === "working" ? (
                  <TextShimmer tone="primary" className="min-w-0 flex-1 truncate">
                    {t.title || "Untitled thread"}
                  </TextShimmer>
                ) : (
                  <span className="min-w-0 flex-1 truncate">
                    {t.title || "Untitled thread"}
                  </span>
                )}
                <span
                  title={meta.label}
                  className={cn(
                    "size-1.5 shrink-0 rounded-full",
                    meta.dotClass,
                    meta.pulse && "animate-pulse",
                  )}
                />
                <span className="shrink-0 text-muted-foreground-3 tabular-nums">
                  {formatRelativeTime(t.lastActivityAt)}
                </span>
              </ThreadEntityChip>
            );
          })}
        </div>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Loading skeleton                                                            */
/* -------------------------------------------------------------------------- */

/** Bar widths per placeholder row, staggered so the list reads as natural text. */
const CAPTAIN_SKELETON_ROWS = [
  { name: "46%", preview: "78%", crew: true },
  { name: "30%", preview: "62%", crew: true },
] as const;

/** Same 52px footprint and 32px avatar as CaptainRow and WorkstreamRow. */
export function CaptainRowSkeleton({
  nameWidth = "40%",
  previewWidth = "70%",
  showCrew = true,
}: {
  nameWidth?: string;
  previewWidth?: string;
  showCrew?: boolean;
}): React.JSX.Element {
  return (
    <div
      data-slot="captain-row-skeleton"
      aria-hidden="true"
      className="flex min-w-0 items-center h-[52px] gap-2.5 pr-2 pl-1.5"
    >
      <span className="relative flex shrink-0">
        <Skeleton className="block size-8 rounded-[7px]" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex h-4 min-w-0 items-center gap-1">
          <span className="min-w-0 flex-1">
            <Skeleton className="h-3 rounded-[3px]" style={{ width: nameWidth }} />
          </span>
          <span className="flex w-[44px] shrink-0 justify-end">
            <Skeleton className="h-2.5 w-5 rounded-[3px]" />
          </span>
        </span>
        <span className="flex h-[15px] min-w-0 items-center gap-1">
          <span className="min-w-0 flex-1">
            <Skeleton className="h-2.5 rounded-[3px]" style={{ width: previewWidth }} />
          </span>
          {showCrew && <Skeleton className="h-2.5 w-9 shrink-0 rounded-[3px]" />}
        </span>
      </span>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Section                                                                     */
/* -------------------------------------------------------------------------- */

export interface SidebarCaptainsSectionProps {
  /** Threads already loaded by the sidebar (used for live crew status). */
  threads: Thread[];
  onNavigate?: () => void;
}

/** Sidebar "Bots" section listing active bots (captain threads) and their crew threads. */
export function SidebarCaptainsSection({
  threads,
  onNavigate,
}: SidebarCaptainsSectionProps): React.JSX.Element {
  const nav = useNavigation();
  const captainsQuery = useCaptains();
  const { expanded, toggle } = useExpandedCaptains();

  const threadById = React.useMemo(() => {
    const map = new Map<string, Thread>();
    for (const t of threads) map.set(t.id, t);
    return map;
  }, [threads]);

  const captains = React.useMemo(() => {
    // Workstreams (team captains) live in their own section below (TON-228).
    const list = (captainsQuery.data ?? []).filter((c) => !c.archived && c.captainKind !== "workstream");
    // Prefer the live thread row (ws-updated) for status/title.
    return list
      .map((c) => {
        const live = threadById.get(c.id);
        return live
          ? {
              ...c,
              status: live.status,
              title: live.title || c.title,
              lastActivityAt: live.lastActivityAt || c.lastActivityAt,
            }
          : c;
      })
      .sort((a, b) => {
        if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
        return Date.parse(b.lastActivityAt) - Date.parse(a.lastActivityAt);
      });
  }, [captainsQuery.data, threadById]);

  const crewByCaptain = React.useMemo(() => {
    const map = new Map<string, Thread[]>();
    for (const t of threads) {
      if (!t.captainId || t.archived || t.integrationBotId) continue;
      const list = map.get(t.captainId) ?? [];
      list.push(t);
      map.set(t.captainId, list);
    }
    return map;
  }, [threads]);

  const needsYouCount = captains.filter((c) => c.needsYou).length;

  return (
    <div data-slot="sidebar-captains" className="flex flex-col gap-0.5">
      <div className="group/heading flex h-8 items-center justify-between pr-1 pl-2 text-caption font-medium text-foreground">
        <AppLink to="/captains" onClick={onNavigate} className="flex items-center gap-1.5 rounded-sm hover:underline focus-visible:ring-1 focus-visible:ring-ring">
          Captains
          {needsYouCount > 0 && (
            <span className="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-foreground px-1 text-[10px] leading-none font-medium text-background tabular-nums">
              {needsYouCount}
            </span>
          )}
        </AppLink>
        <span className="flex items-center gap-0.5">
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={openNewCaptainDialog}
                  aria-label="New Captain"
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <Plus className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="bottom">New Captain</TooltipContent>
          </Tooltip>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Pressable
                  type="button"
                  aria-label="Captain options"
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <MoreHorizontal className="size-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-44 flat-overlay">
              <DropdownMenuItem onClick={openNewCaptainDialog}>
                <Plus className="size-3.5" />
                New Captain
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={() => { nav.push("/workstreams"); onNavigate?.(); }}>
                <Workflow className="size-3.5" />
                Workstreams
              </DropdownMenuItem>
              <DropdownMenuItem
                onClick={() => {
                  nav.push("/fleet");
                  onNavigate?.();
                }}
              >
                <Radar className="size-3.5" />
                Fleet overview
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </span>
      </div>

      {captainsQuery.isPending ? (
        // First load only: `isPending` means no data yet; background refetches keep the
        // rows already on screen.
        <div data-slot="sidebar-captains-loading" className="flex flex-col gap-0.5">
          <span className="sr-only">Loading captains</span>
          {CAPTAIN_SKELETON_ROWS.map((row, i) => (
            <CaptainRowSkeleton
              key={i}
              nameWidth={row.name}
              previewWidth={row.preview}
              showCrew={row.crew}
            />
          ))}
        </div>
      ) : captains.length === 0 ? (
        <Pressable
          type="button"
          onClick={openNewCaptainDialog}
          className="group/new flex cursor-pointer items-center gap-2 rounded-md py-1.5 pr-2 pl-1.5 text-left transition-colors hover:bg-secondary"
        >
          <span className="grid size-7 shrink-0 place-items-center rounded-[7px] border border-dashed border-border-3 text-muted-foreground-2 transition-colors group-hover/new:text-foreground">
            <Plus className="size-3.5" />
          </span>
          <span className="flex min-w-0 flex-col">
            <span className="text-caption text-foreground/85">New Captain</span>
            <span className="truncate text-micro text-muted-foreground-3">
              Coordinates crew, keeps its own notes
            </span>
          </span>
        </Pressable>
      ) : (
        captains.map((captain) => (
          <CaptainRow
            key={captain.id}
            captain={captain}
            crew={crewByCaptain.get(captain.id) ?? []}
            active={nav.pathname === captainRoutePath(captain)}
            activeThreadPath={nav.pathname}
            expanded={Boolean(expanded[captain.id])}
            onToggleExpanded={() => toggle(captain.id)}
            onNavigate={onNavigate}
          />
        ))
      )}
    </div>
  );
}
