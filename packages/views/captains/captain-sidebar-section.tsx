import * as React from "react";
import { ChevronRight, MessageSquare, MoreHorizontal, Pencil, Plug, Plus, Radar } from "lucide-react";
import {
  useCaptains,
  type CaptainCard,
  type Thread,
} from "@ton618/core";
import {
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  TextShimmer,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { integrationThreadsByCaptain } from "../shell/sidebar-grouping";
import { AppLink, useNavigation } from "../navigation";
import { CaptainAvatar } from "./captain-avatar";
import { plainPreview } from "./fleet-shared";
import {
  openEditCaptainDialog,
  openNewCaptainDialog,
} from "./captain-dialog-store";

const EXPANDED_STORAGE_KEY = "ton618.sidebar.captains.expanded";
const INTEGRATIONS_EXPANDED_STORAGE_KEY = "ton618.sidebar.captains.integrations-expanded";

function readExpanded(key: string = EXPANDED_STORAGE_KEY): Record<string, boolean> {
  if (typeof window === "undefined") return {};
  try {
    const raw = window.localStorage.getItem(key);
    const parsed: unknown = raw ? JSON.parse(raw) : {};
    return parsed && typeof parsed === "object"
      ? (parsed as Record<string, boolean>)
      : {};
  } catch {
    return {};
  }
}

function useExpandedCaptains(key: string = EXPANDED_STORAGE_KEY) {
  const [expanded, setExpanded] = React.useState<Record<string, boolean>>(() =>
    readExpanded(key),
  );
  const toggle = React.useCallback((id: string) => {
    setExpanded((prev) => {
      const next = { ...prev, [id]: !prev[id] };
      try {
        window.localStorage.setItem(key, JSON.stringify(next));
      } catch {
        // ignore
      }
      return next;
    });
  }, [key]);
  return { expanded, toggle };
}

/* -------------------------------------------------------------------------- */
/* Captain row                                                                 */
/* -------------------------------------------------------------------------- */

export interface CaptainRowProps {
  captain: CaptainCard;
  crew: Thread[];
  /** Integration threads (Lark DMs, groups, topics) the captain answers off its main chat. */
  integrations?: Thread[];
  integrationsExpanded?: boolean;
  onToggleIntegrations?: () => void;
  active: boolean;
  activeThreadPath: string;
  expanded: boolean;
  onToggleExpanded: () => void;
  onNavigate?: () => void;
}

export function CaptainRow({
  captain,
  crew,
  integrations = [],
  integrationsExpanded = false,
  onToggleIntegrations,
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
          active ? "bg-row-active" : "hover:bg-row-hover",
        )}
      >
        <AppLink
          to={`/bots/${captain.id}`}
          onClick={onNavigate}
          className="flex min-w-0 flex-1 items-center gap-2 py-1.5 pr-2 pl-1.5 outline-none"
        >
          <span className="relative shrink-0">
            <CaptainAvatar
              avatar={captain.captainAvatar}
              name={name}
              seed={captain.id}
              size={28}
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
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="flex min-w-0 items-center gap-1">
              <span
                className={cn(
                  "mask-fade-r min-w-0 flex-1 overflow-hidden text-caption whitespace-nowrap",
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
            <span className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-2">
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
        <div className="absolute top-1.5 right-2 flex w-[44px] items-center justify-end gap-0.5 pointer-events-none opacity-0 transition-opacity duration-100 group-hover/captain:pointer-events-auto group-hover/captain:opacity-100 group-has-[:focus-visible]/captain:pointer-events-auto group-has-[:focus-visible]/captain:opacity-100">
          {canExpand && (
            <button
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
            </button>
          )}
          <button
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
          </button>
        </div>
      </div>

      {integrations.length > 0 && (
        <SidebarIntegrationsItem
          threads={integrations}
          expanded={integrationsExpanded}
          onToggle={() => onToggleIntegrations?.()}
          activeThreadPath={activeThreadPath}
          onNavigate={onNavigate}
        />
      )}

      {expanded && crew.length > 0 && (
        <div className="animate-rise-in ml-[22px] flex flex-col gap-px border-l border-border-1 py-0.5 pl-2">
          {crew.map((t) => {
            const meta = getThreadStatusMeta(t.status);
            const isActive = activeThreadPath === `/threads/${t.id}`;
            return (
              <AppLink
                key={t.id}
                to={`/threads/${t.id}`}
                onClick={onNavigate}
                className={cn(
                  "flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-1 text-micro transition-colors",
                  isActive
                    ? "bg-row-active text-foreground"
                    : "text-foreground/80 hover:bg-row-hover",
                )}
              >
                <span
                  title={meta.label}
                  className={cn(
                    "size-1.5 shrink-0 rounded-full",
                    meta.dotClass,
                    meta.pulse && "animate-pulse",
                  )}
                />
                {meta.tone === "working" ? (
                  <TextShimmer tone="primary" className="min-w-0 flex-1 truncate">
                    {t.title || "Untitled thread"}
                  </TextShimmer>
                ) : (
                  <span className="min-w-0 flex-1 truncate">
                    {t.title || "Untitled thread"}
                  </span>
                )}
                <span className="shrink-0 text-muted-foreground-3 tabular-nums">
                  {formatRelativeTime(t.lastActivityAt)}
                </span>
              </AppLink>
            );
          })}
        </div>
      )}
    </div>
  );
}

/**
 * ONE collapsible "Integrations" item under a captain: its integration threads (one per Lark
 * DM, group or topic) never flood the sidebar. Shows a count and a needs-you or working mark.
 */
function SidebarIntegrationsItem({
  threads,
  expanded,
  onToggle,
  activeThreadPath,
  onNavigate,
}: {
  threads: Thread[];
  expanded: boolean;
  onToggle: () => void;
  activeThreadPath: string;
  onNavigate?: () => void;
}): React.JSX.Element {
  const needsYou = threads.some(
    (t) =>
      t.status === "awaiting_approval" || t.status === "awaiting_question" || t.status === "awaiting_plan",
  );
  const working = threads.some((t) => t.status === "running");
  const ordered = React.useMemo(
    () =>
      [...threads].sort(
        (a, b) => Date.parse(b.lastActivityAt || "") - Date.parse(a.lastActivityAt || ""),
      ),
    [threads],
  );
  return (
    <div data-slot="sidebar-captain-integrations" className="ml-[22px] flex flex-col border-l border-border-1 pl-2">
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={expanded}
        className="flex min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-micro text-foreground/80 transition-colors hover:bg-row-hover"
      >
        <ChevronRight
          aria-hidden="true"
          className={cn("size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150", expanded && "rotate-90")}
        />
        <Plug aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-2" />
        <span className={cn("min-w-0 flex-1 truncate", needsYou && "font-medium text-foreground")}>Integrations</span>
        <span className="flex w-3 shrink-0 justify-center">
          {needsYou ? (
            <span title="Needs you" className="size-1.5 rounded-full bg-foreground" />
          ) : working ? (
            <DotGridLoader size={8} label="Working" className="text-foreground/70" />
          ) : null}
        </span>
        <span className="min-w-[2ch] shrink-0 text-right text-muted-foreground-3 tabular-nums">{threads.length}</span>
      </button>
      {expanded && (
        <div className="animate-rise-in flex flex-col gap-px pb-0.5 pl-3">
          {ordered.map((t) => {
            const meta = getThreadStatusMeta(t.status);
            const isActive = activeThreadPath === `/threads/${t.id}`;
            return (
              <AppLink
                key={t.id}
                to={`/threads/${t.id}`}
                onClick={onNavigate}
                className={cn(
                  "flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-1 text-micro transition-colors",
                  isActive ? "bg-row-active text-foreground" : "text-foreground/80 hover:bg-row-hover",
                )}
              >
                <MessageSquare aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-2" />
                {meta.tone === "working" ? (
                  <TextShimmer tone="primary" className="min-w-0 flex-1 truncate">
                    {t.title || "Lark chat"}
                  </TextShimmer>
                ) : (
                  <span className="min-w-0 flex-1 truncate">{t.title || "Lark chat"}</span>
                )}
                <span
                  title={meta.label}
                  className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass, meta.pulse && "animate-pulse")}
                />
                <span className="w-6 shrink-0 text-right text-muted-foreground-3 tabular-nums">
                  {formatRelativeTime(t.lastActivityAt)}
                </span>
              </AppLink>
            );
          })}
        </div>
      )}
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
  const integrationsExpansion = useExpandedCaptains(INTEGRATIONS_EXPANDED_STORAGE_KEY);

  const threadById = React.useMemo(() => {
    const map = new Map<string, Thread>();
    for (const t of threads) map.set(t.id, t);
    return map;
  }, [threads]);

  const captains = React.useMemo(() => {
    const list = (captainsQuery.data ?? []).filter((c) => !c.archived);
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

  const integrationsByCaptain = React.useMemo(() => integrationThreadsByCaptain(threads), [threads]);

  const needsYouCount = captains.filter((c) => c.needsYou).length;

  return (
    <div data-slot="sidebar-captains" className="flex flex-col gap-0.5">
      <div className="group/heading flex h-6 items-center justify-between pr-1 pl-2 text-micro font-medium text-muted-foreground-2">
        <span className="flex items-center gap-1.5">
          Captains
          {needsYouCount > 0 && (
            <span className="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-foreground px-1 text-[10px] leading-none font-medium text-background tabular-nums">
              {needsYouCount}
            </span>
          )}
        </span>
        <span className="flex items-center gap-0.5">
          <Tooltip>
            <TooltipTrigger
              render={
                <button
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
                <button
                  type="button"
                  aria-label="Captain options"
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <MoreHorizontal className="size-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-44">
              <DropdownMenuItem onClick={openNewCaptainDialog}>
                <Plus className="size-3.5" />
                New Captain
              </DropdownMenuItem>
              <DropdownMenuSeparator />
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

      {captains.length === 0 ? (
        <button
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
        </button>
      ) : (
        captains.map((captain) => (
          <CaptainRow
            key={captain.id}
            captain={captain}
            crew={crewByCaptain.get(captain.id) ?? []}
            integrations={integrationsByCaptain.get(captain.id) ?? []}
            integrationsExpanded={Boolean(integrationsExpansion.expanded[captain.id])}
            onToggleIntegrations={() => integrationsExpansion.toggle(captain.id)}
            active={nav.pathname === `/bots/${captain.id}`}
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
