import * as React from "react";
import {
  Archive,
  ArchiveRestore,
  Bot,
  CalendarClock,
  Check,
  ChevronRight,
  CircleDashed,
  Cloud,
  Cpu,
  Filter,
  FolderKanban,
  Laptop,
  Lock,
  Monitor,
  Pin,
  PinOff,
  Plus,
  Search,
  Trash2,
  UserRound,
  X,
} from "lucide-react";
import {
  isThreadWaiting,
  threadAccess,
  useAuthMe,
  useCaptains,
  useDeleteThread,
  useModels,
  useProjects,
  useTargets,
  useThreadLiveStatuses,
  useThreads,
  useUpdateThread,
  useWorkspaceMembers,
  type ExecutionTarget,
  type Project,
  type Thread,
  type ThreadStatus,
  type WorkspaceMember,
} from "@ton618/core";
import {
  AutoWidth,
  Collapse,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuHint,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  FILTER_CHIP_TRIGGER_CLASS,
  FilterChip as FilterChipFrame,
  FlipGroup,
  Kbd,
  ModelName,
  Skeleton,
  TextShimmer,
  Ton618Mark,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  ViewTabs,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { formatRelativeTime } from "../common/format";
import { isMachineTarget } from "../devboxes/devbox-utils";
import { ThreadGlyph } from "../entities/thread-glyph";
import { findModelEntry } from "../model-picker/model-compat";
import { AppLink, useNavigation } from "../navigation";
import { HeaderIconButton, TopBar } from "../shell/topbar";
import { ThreadRowContextMenu } from "../thread/thread-row-context-menu";
import { openNewThreadPalette } from "./new-thread-palette";
import { filterMyThreads } from "./thread-ownership";
import {
  THREADS_FILTER_KINDS,
  THREADS_FILTER_LABEL,
  THREADS_QUERY_HINT,
  THREADS_GROUPS_COLLAPSED_BY_DEFAULT,
  THREADS_GROUP_LABEL,
  THREADS_STATUS_FILTERS,
  THREADS_STATUS_LABEL,
  THREADS_VIEWS,
  THREADS_VIEW_LABEL,
  activeFilterKinds,
  automationsChipValue,
  effectiveParticipant,
  filterThreadsClient,
  filtersFromSearch,
  groupThreadsForPage,
  lastRemovableFilter,
  parseThreadsView,
  removeFilter,
  setParticipant,
  threadsPageHref,
  threadsQueryParams,
  type ThreadsFilterKind,
  type ThreadsFilters,
  type ThreadsGroupKey,
  type ThreadsView,
} from "./threads-page-model";

const COLLAPSED_GROUPS_KEY = "ton618.threads.groups.collapsed";
/** FLIP is skipped above this many visible rows (keeps long lists cheap). */
const FLIP_MAX_ROWS = 80;

function readCollapsedGroups(): Partial<Record<ThreadsGroupKey, boolean>> {
  if (typeof window === "undefined") return {};
  try {
    const raw = window.localStorage.getItem(COLLAPSED_GROUPS_KEY);
    const parsed = raw ? (JSON.parse(raw) as unknown) : null;
    return parsed && typeof parsed === "object" ? (parsed as Partial<Record<ThreadsGroupKey, boolean>>) : {};
  } catch {
    return {};
  }
}

function useCollapsedGroups() {
  const [state, setState] = React.useState(readCollapsedGroups);
  const isCollapsed = React.useCallback(
    (key: ThreadsGroupKey) => state[key] ?? THREADS_GROUPS_COLLAPSED_BY_DEFAULT.has(key),
    [state],
  );
  const toggle = (key: ThreadsGroupKey) => {
    setState((prev) => {
      const next = { ...prev, [key]: !(prev[key] ?? THREADS_GROUPS_COLLAPSED_BY_DEFAULT.has(key)) };
      try {
        window.localStorage.setItem(COLLAPSED_GROUPS_KEY, JSON.stringify(next));
      } catch {
        /* private mode */
      }
      return next;
    });
  };
  return { isCollapsed, toggle };
}

function memberLabel(m: Pick<WorkspaceMember, "name" | "email" | "githubLogin">): string {
  return m.name || m.githubLogin || m.email || "Member";
}

/** One flat line icon per filter field (menu rows and chips share it). */
const FILTER_ICON: Record<ThreadsFilterKind, React.ComponentType<{ className?: string }>> = {
  participant: UserRound,
  project: FolderKanban,
  device: Monitor,
  captain: Bot,
  model: Cpu,
  automations: CalendarClock,
  status: CircleDashed,
};

/* -------------------------------------------------------------------------- */
/* View tabs                                                                   */
/* -------------------------------------------------------------------------- */

/* -------------------------------------------------------------------------- */
/* Filter menus                                                                */
/* -------------------------------------------------------------------------- */

interface FilterSources {
  members: readonly WorkspaceMember[];
  myUserId?: string;
  projects: readonly Project[];
  devices: readonly ExecutionTarget[];
  captains: readonly Thread[];
  /** Models seen on the fetched threads, with display names. */
  models: readonly { key: string; name: string }[];
}

interface FilterChoice {
  value: string | undefined;
  label: React.ReactNode;
  selected: boolean;
}

function filterChoices(
  kind: ThreadsFilterKind,
  view: ThreadsView,
  filters: ThreadsFilters,
  src: FilterSources,
): FilterChoice[] {
  switch (kind) {
    case "participant": {
      const current = effectiveParticipant(view, filters);
      return [
        { value: "me", label: "Me", selected: current === "me" },
        ...src.members
          .filter((m) => m.userId !== src.myUserId)
          .map((m) => ({ value: m.userId, label: memberLabel(m), selected: current === m.userId })),
        { value: undefined, label: <span className="text-muted-foreground-1">Anyone</span>, selected: !current },
      ];
    }
    case "project":
      return src.projects.map((p) => ({ value: p.id, label: p.name, selected: filters.projectId === p.id }));
    case "device":
      return src.devices.map((t) => ({
        value: t.id,
        label: (
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="truncate">{t.name}</span>
            <span
              aria-label={t.status}
              className={cn(
                "size-1.5 shrink-0 rounded-full",
                t.status === "online" ? "bg-success" : "bg-muted-foreground-3",
              )}
            />
          </span>
        ),
        selected: filters.targetId === t.id,
      }));
    case "status":
      return THREADS_STATUS_FILTERS.map((s) => ({
        value: s,
        label: THREADS_STATUS_LABEL[s],
        selected: filters.status === s,
      }));
    case "captain":
      return src.captains.map((c) => ({
        value: c.id,
        label: (
          <span className="flex min-w-0 items-center gap-1.5">
            <CaptainAvatar avatar={c.captainAvatar} name={c.title} seed={c.id} size={14} />
            <span className="truncate">{c.title || "Captain"}</span>
          </span>
        ),
        selected: filters.captainId === c.id,
      }));
    case "model":
      return src.models.map((m) => ({ value: m.key, label: m.name, selected: filters.modelKey === m.key }));
    case "automations": {
      const cur = filters.automationId ? "one" : filters.automations ?? "hidden";
      return [
        { value: "hidden", label: "Hidden", selected: cur === "hidden" },
        { value: "shown", label: "Shown", selected: cur === "shown" },
        { value: "only", label: "Only automation runs", selected: cur === "only" },
      ];
    }
  }
}

function chipValueLabel(
  kind: ThreadsFilterKind,
  view: ThreadsView,
  filters: ThreadsFilters,
  src: FilterSources,
): string {
  switch (kind) {
    case "participant": {
      const p = effectiveParticipant(view, filters);
      if (p === "me") return "Me";
      const m = src.members.find((x) => x.userId === p);
      return m ? memberLabel(m) : "Member";
    }
    case "project":
      return src.projects.find((p) => p.id === filters.projectId)?.name ?? "Project";
    case "device":
      return src.devices.find((t) => t.id === filters.targetId)?.name ?? "Device";
    case "status":
      return filters.status ? THREADS_STATUS_LABEL[filters.status] : "";
    case "captain":
      return src.captains.find((c) => c.id === filters.captainId)?.title || "Captain";
    case "model":
      return src.models.find((m) => m.key === filters.modelKey)?.name || filters.modelKey || "Model";
    case "automations":
      return automationsChipValue(filters);
  }
}

function ChoiceItems({
  choices,
  onPick,
}: {
  choices: FilterChoice[];
  onPick: (value: string | undefined) => void;
}): React.JSX.Element {
  if (choices.length === 0) {
    return <DropdownMenuLabel>Nothing to pick</DropdownMenuLabel>;
  }
  return (
    <>
      {choices.map((c, i) => (
        <DropdownMenuItem key={c.value ?? `__none_${i}`} onClick={() => onPick(c.value)}>
          <span className="min-w-0 flex-1 truncate">{c.label}</span>
          <Check className={cn("size-3.5 shrink-0", c.selected ? "text-foreground" : "invisible")} />
        </DropdownMenuItem>
      ))}
    </>
  );
}

/** "<Field> is <value> ×": the value cell reopens its picker (Capy ref-10). */
function FilterChip({
  kind,
  value,
  choices,
  onPick,
  onRemove,
}: {
  kind: ThreadsFilterKind;
  value: string;
  choices: FilterChoice[];
  onPick: (value: string | undefined) => void;
  onRemove: () => void;
}): React.JSX.Element {
  const Icon = FILTER_ICON[kind];
  return (
    <FilterChipFrame
      data-flip-key={`chip:${kind}`}
      data-slot="threads-filter-chip"
      icon={<Icon />}
      field={THREADS_FILTER_LABEL[kind]}
      op={kind === "automations" ? "are" : "is"}
      value={value}
      removeLabel={`Remove ${THREADS_FILTER_LABEL[kind]} filter`}
      onRemove={onRemove}
      renderValue={({ className, children }) => (
        <DropdownMenu>
          <DropdownMenuTrigger render={<button type="button" className={cn(className, FILTER_CHIP_TRIGGER_CLASS)} />}>
            <AutoWidth className="max-w-[160px]" innerClassName="truncate">
              {children}
            </AutoWidth>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-56">
            <ChoiceItems choices={choices} onPick={onPick} />
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    />
  );
}

/* -------------------------------------------------------------------------- */
/* Rows                                                                        */
/* -------------------------------------------------------------------------- */

interface RowContext {
  projectsById: ReadonlyMap<string, Project>;
  targetsById: ReadonlyMap<string, ExecutionTarget>;
  modelName: (thread: Thread) => string;
  me: ReturnType<typeof useAuthMe>["data"];
  onTogglePin: (thread: Thread) => void;
  onToggleArchive: (thread: Thread) => void;
  onDelete: (thread: Thread) => void;
}

function ThreadsPageRow({
  thread,
  liveStatus,
  ctx,
  tabStop,
  onFocusRow,
}: {
  thread: Thread;
  liveStatus: ThreadStatus | undefined;
  ctx: RowContext;
  /** The list's one Tab stop (roving focus); ↑/↓ move it. */
  tabStop: boolean;
  onFocusRow: () => void;
}): React.JSX.Element {
  const status = liveStatus ?? thread.status;
  const working = status === "running";
  const needsYou = status === "awaiting_approval" || status === "awaiting_plan" || status === "awaiting_question";
  const title = thread.title || (thread.isCaptain ? "Captain" : "Untitled thread");
  const project = thread.projectId ? ctx.projectsById.get(thread.projectId) : undefined;
  const target = ctx.targetsById.get(thread.targetId);
  // Where the thread runs: a cloud machine (or container) vs. a device.
  const onCloud = Boolean(target && (isMachineTarget(target) || target.kind === "docker"));
  const EnvIcon = onCloud ? Cloud : Laptop;
  const access = threadAccess(thread, ctx.me);
  const href = thread.isCaptain ? `/bots/${thread.id}` : `/threads/${thread.id}`;
  const model = ctx.modelName(thread);

  return (
    <ThreadRowContextMenu thread={thread} onDelete={ctx.onDelete}>
    <div
      data-flip-key={thread.id}
      data-slot="threads-page-row"
      className="group/trow relative flex min-w-0 items-center gap-2 rounded-md pr-1.5 transition-colors hover:bg-row-hover has-[:focus-visible]:bg-row-active data-[popup-open]:bg-row-hover"
    >
      <AppLink
        to={href}
        data-row-link
        tabIndex={tabStop ? 0 : -1}
        onFocus={onFocusRow}
        className="flex min-w-0 flex-1 items-center gap-2.5 rounded-md py-1.5 pl-2 outline-none"
      >
        <span className="flex size-[18px] shrink-0 items-center justify-center self-start pt-px">
          {thread.isCaptain ? (
            <CaptainAvatar avatar={thread.captainAvatar} name={title} seed={thread.id} size={18} />
          ) : (
            <ThreadGlyph
              threadId={thread.id}
              status={thread.status}
              waiting={isThreadWaiting(thread)}
              showFailed
              size={14}
              title={onCloud ? "Cloud machine" : (target?.name ?? "Device")}
              restIcon={
                <EnvIcon
                  aria-label={onCloud ? "Cloud machine" : "Device"}
                  strokeWidth={1.75}
                  className="size-3.5 text-muted-foreground-2"
                />
              }
            />
          )}
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="flex min-w-0 items-center gap-1.5 text-caption">
            {/* Plain truncate: a fade mask dims the tail of titles that fit. */}
            {working ? (
              <TextShimmer tone="primary" className="min-w-0 truncate font-medium">
                {title}
              </TextShimmer>
            ) : (
              <span className={cn("min-w-0 truncate", needsYou || thread.unread ? "font-medium text-foreground" : "text-foreground/90")}>
                {title}
              </span>
            )}
            {thread.visibility === "private" && (
              <Lock aria-label="Private" className="size-2.5 shrink-0 text-muted-foreground-2" />
            )}
            {thread.pinned && <Pin aria-label="Pinned" className="size-2.5 shrink-0 text-muted-foreground-2" />}
            {needsYou && <span title="Needs you" className="size-1.5 shrink-0 rounded-full bg-foreground" />}
            {thread.unread && !needsYou && (
              <span title="Unread" className="size-1.5 shrink-0 rounded-full ring-1 ring-foreground/60 ring-inset" />
            )}
          </span>
          <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
            {thread.code && <span className="shrink-0 font-mono tabular-nums">{thread.code}</span>}
            {model && (
              <ModelName name={model} model={thread.modelKey} size={10} className="min-w-0 shrink" />
            )}
            {project && (
              <>
                <span aria-hidden className="text-muted-foreground-3">·</span>
                <span className="min-w-0 shrink truncate">{project.name}</span>
              </>
            )}
            {target && !target.machineId && (
              <>
                <span aria-hidden className="text-muted-foreground-3 max-sm:hidden">·</span>
                <span className="min-w-0 shrink truncate max-sm:hidden">{target.name}</span>
              </>
            )}
          </span>
        </span>
      </AppLink>

      {/* One fixed slot: age at rest, actions on hover/focus. Nothing shifts. */}
      <div className="relative flex h-6 w-[76px] shrink-0 items-center justify-end">
        <span className="pointer-events-none text-micro text-muted-foreground-3 tabular-nums transition-opacity duration-100 group-hover/trow:opacity-0 group-has-[:focus-visible]/trow:opacity-0">
          {formatRelativeTime(thread.lastActivityAt)}
        </span>
        <div className="pointer-events-none absolute inset-y-0 right-0 flex items-center gap-0.5 opacity-0 transition-opacity duration-100 group-hover/trow:pointer-events-auto group-hover/trow:opacity-100 group-has-[:focus-visible]/trow:pointer-events-auto group-has-[:focus-visible]/trow:opacity-100">
          {access.canEdit && !thread.archived && (
            <RowAction
              label={thread.pinned ? "Unpin" : "Pin"}
              onClick={() => ctx.onTogglePin(thread)}
              icon={thread.pinned ? <PinOff className="size-3" /> : <Pin className="size-3" />}
            />
          )}
          {access.canArchive && (
            <RowAction
              label={thread.archived ? "Restore" : "Archive"}
              onClick={() => ctx.onToggleArchive(thread)}
              icon={thread.archived ? <ArchiveRestore className="size-3" /> : <Archive className="size-3" />}
            />
          )}
          {access.canDelete && (
            <RowAction
              label="Delete"
              destructive
              onClick={() => ctx.onDelete(thread)}
              icon={<Trash2 className="size-3" />}
            />
          )}
        </div>
      </div>
    </div>
    </ThreadRowContextMenu>
  );
}

function RowAction({
  label,
  icon,
  onClick,
  destructive = false,
}: {
  label: string;
  icon: React.ReactNode;
  onClick: () => void;
  destructive?: boolean;
}): React.JSX.Element {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <button
            type="button"
            aria-label={label}
            tabIndex={-1}
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              onClick();
            }}
            className={cn(
              "inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2",
              destructive
                ? "hover:bg-destructive-soft hover:text-destructive"
                : "hover:bg-secondary-hover hover:text-foreground",
            )}
          />
        }
      >
        {icon}
      </TooltipTrigger>
      <TooltipContent side="top">{label}</TooltipContent>
    </Tooltip>
  );
}

/* -------------------------------------------------------------------------- */
/* Skeleton                                                                    */
/* -------------------------------------------------------------------------- */

const SKELETON_ROWS = ["52%", "38%", "64%", "45%", "58%"] as const;

/** Same footprint as one group header + rows (header h-7, rows py-1.5 with two text lines). */
export function ThreadsPageSkeleton(): React.JSX.Element {
  return (
    <div data-slot="threads-page-loading" className="flex flex-col gap-0.5">
      <span className="sr-only">Loading threads</span>
      <div className="flex h-7 items-center gap-2 px-2">
        <Skeleton className="h-3 w-3 rounded-sm" />
        <Skeleton className="h-3 w-16" />
      </div>
      {SKELETON_ROWS.map((w, i) => (
        <div key={i} data-slot="threads-page-row-skeleton" className="flex items-center gap-2.5 py-1.5 pr-1.5 pl-2">
          <Skeleton className="size-[14px] shrink-0 self-start rounded-sm" />
          {/* Same two line boxes as a row: caption (16px) + micro (15px). */}
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="flex h-4 items-center">
              <Skeleton className="h-3" style={{ width: w }} />
            </span>
            <span className="flex h-[15px] items-center">
              <Skeleton className="h-2.5 w-28" />
            </span>
          </span>
          <span className="flex h-6 w-[76px] items-center justify-end">
            <Skeleton className="h-2.5 w-8" />
          </span>
        </div>
      ))}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Page                                                                        */
/* -------------------------------------------------------------------------- */

export function ThreadsListPage(): React.JSX.Element {
  const nav = useNavigation();
  const view = parseThreadsView(nav.searchParams.get("view"));
  const filters = React.useMemo(() => filtersFromSearch(nav.searchParams), [nav.searchParams]);
  const [query, setQuery] = React.useState("");
  const [searchOpen, setSearchOpen] = React.useState(false);
  const searchRef = React.useRef<HTMLInputElement>(null);
  const openSearch = React.useCallback(() => {
    setSearchOpen(true);
    requestAnimationFrame(() => {
      searchRef.current?.focus();
      searchRef.current?.select();
    });
  }, []);
  const closeSearch = React.useCallback(() => {
    setQuery("");
    setSearchOpen(false);
  }, []);
  const listRef = React.useRef<HTMLDivElement>(null);
  const [focusedId, setFocusedId] = React.useState<string | null>(null);
  const { isCollapsed, toggle } = useCollapsedGroups();

  const me = useAuthMe().data;
  const threadsQuery = useThreads(threadsQueryParams(view, filters));
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const captainsQuery = useCaptains();
  const modelsQuery = useModels();
  const membersQuery = useWorkspaceMembers(me?.workspaceId || me?.activeWorkspaceId);
  const updateThread = useUpdateThread();
  const deleteThread = useDeleteThread();

  const go = React.useCallback(
    (nextView: ThreadsView, nextFilters: ThreadsFilters) => nav.replace(threadsPageHref(nextView, nextFilters)),
    [nav],
  );

  const projects = React.useMemo(() => (projectsQuery.data ?? []).filter((p) => !p.archived), [projectsQuery.data]);
  const projectsById = React.useMemo(() => new Map((projectsQuery.data ?? []).map((p) => [p.id, p])), [projectsQuery.data]);
  const targets = React.useMemo(() => targetsQuery.data ?? [], [targetsQuery.data]);
  const targetsById = React.useMemo(() => new Map(targets.map((t) => [t.id, t])), [targets]);
  const devices = React.useMemo(() => targets.filter((t) => !isMachineTarget(t) && t.kind !== "docker"), [targets]);
  const captains = React.useMemo(() => (captainsQuery.data ?? []).filter((c) => !c.archived), [captainsQuery.data]);
  const members = membersQuery.data ?? [];

  const models = modelsQuery.data;
  const modelName = React.useCallback(
    (t: Thread) => findModelEntry(models ?? [], t.modelKey, t.routeId)?.name || t.modelKey,
    [models],
  );

  const fetched = React.useMemo(() => {
    const list = threadsQuery.data ?? [];
    // Realtime patches insert any new thread into every list cache until the refetch lands.
    return effectiveParticipant(view, filters) === "me" ? filterMyThreads(list, me) : list;
  }, [threadsQuery.data, view, filters, me]);
  const ids = React.useMemo(() => fetched.map((t) => t.id), [fetched]);
  // Model choices: the models on the threads in view (a model nobody used is not a filter).
  const modelChoices = React.useMemo(() => {
    const seen = new Map<string, string>();
    for (const t of fetched) {
      if (t.modelKey && !seen.has(t.modelKey)) seen.set(t.modelKey, modelName(t));
    }
    return [...seen].map(([key, name]) => ({ key, name })).sort((a, b) => a.name.localeCompare(b.name));
  }, [fetched, modelName]);
  const sources: FilterSources = { members, myUserId: me?.userId, projects, devices, captains, models: modelChoices };
  const captainsById = React.useMemo(() => new Map(captains.map((c) => [c.id, c])), [captains]);
  const live = useThreadLiveStatuses(ids);

  const visible = React.useMemo(
    () =>
      filterThreadsClient(fetched, {
        view,
        status: filters.status,
        modelKey: filters.modelKey,
        query,
        liveStatus: (t) => live.get(t.id),
        names: {
          project: (t) => (t.projectId ? projectsById.get(t.projectId)?.name ?? "" : ""),
          device: (t) => targetsById.get(t.targetId)?.name ?? "",
          captain: (t) => (t.captainId ? captainsById.get(t.captainId)?.title ?? "" : ""),
          model: modelName,
        },
      }),
    [fetched, view, filters.status, filters.modelKey, query, live, projectsById, targetsById, captainsById, modelName],
  );
  const groups = React.useMemo(() => groupThreadsForPage(visible), [visible]);
  // Rows in order as they appear (collapsed groups excluded), for ↑/↓.
  const navigable = React.useMemo(
    () => groups.flatMap((g) => (isCollapsed(g.key) ? [] : g.threads)),
    [groups, isCollapsed],
  );
  // The FLIP signature changes only when rows are added, removed or reordered: never when a
  // row's status ticks inside it, and never on collapse (Collapse animates that itself).
  const signature = React.useMemo(
    () => groups.map((g) => `${g.key}:${g.threads.map((t) => t.id).join(",")}`).join("|"),
    [groups],
  );

  const chips = activeFilterKinds(view, filters);
  const loading = threadsQuery.isPending;

  const applyFilter = (kind: ThreadsFilterKind, value: string | undefined) => {
    if (kind === "participant") {
      const next = setParticipant(view, filters, value);
      go(next.view, next.filters);
      return;
    }
    if (value === undefined) {
      const next = removeFilter(view, filters, kind);
      go(next.view, next.filters);
      return;
    }
    const next: ThreadsFilters = { ...filters };
    if (kind === "project") next.projectId = value;
    if (kind === "device") next.targetId = value;
    if (kind === "status") next.status = value as ThreadsFilters["status"];
    if (kind === "captain") next.captainId = value;
    if (kind === "model") next.modelKey = value;
    if (kind === "automations") {
      delete next.automationId;
      if (value === "shown" || value === "only") next.automations = value;
      else delete next.automations;
    }
    go(view, next);
  };

  const dropFilter = (kind: ThreadsFilterKind) => {
    const next = removeFilter(view, filters, kind);
    go(next.view, next.filters);
  };

  const clearAll = () => {
    setQuery("");
    go(view === "archived" ? "archived" : "all", {});
  };

  const handleTogglePin = (thread: Thread) =>
    updateThread.mutate(
      { id: thread.id, patch: { pinned: !thread.pinned } },
      { onError: (err) => toast.error(err.message) },
    );
  const handleToggleArchive = (thread: Thread) =>
    updateThread.mutate(
      { id: thread.id, patch: { archived: !thread.archived } },
      {
        onSuccess: () => toast.success(thread.archived ? "Restored" : "Archived"),
        onError: (err) => toast.error(err.message),
      },
    );
  const handleDelete = (thread: Thread) =>
    deleteThread.mutate(thread.id, {
      onSuccess: () => toast.success("Thread deleted"),
      onError: (err) => toast.error(err.message),
    });

  const rowCtx: RowContext = {
    projectsById,
    targetsById,
    modelName,
    me,
    onTogglePin: handleTogglePin,
    onToggleArchive: handleToggleArchive,
    onDelete: handleDelete,
  };

  // The focused row stays valid as the list changes; default to the first row.
  const focusIndex = Math.max(0, navigable.findIndex((t) => t.id === focusedId));
  const focusedRowId = navigable[focusIndex]?.id ?? null;

  const focusRow = (index: number) => {
    const target = navigable[Math.min(Math.max(index, 0), navigable.length - 1)];
    if (!target) return;
    setFocusedId(target.id);
    requestAnimationFrame(() => {
      const el = listRef.current?.querySelector<HTMLElement>(
        `[data-flip-key="${CSS.escape(target.id)}"] [data-row-link]`,
      );
      el?.focus({ preventScroll: false });
      el?.scrollIntoView({ block: "nearest" });
    });
  };

  // "/" focuses search; Esc clears search, then the last filter.
  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      const typing = t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable);
      if (e.key === "/" && !typing && !e.metaKey && !e.ctrlKey) {
        e.preventDefault();
        openSearch();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [openSearch]);

  const handleEscape = (): boolean => {
    if (query) {
      setQuery("");
      return true;
    }
    const kind = lastRemovableFilter(view, filters);
    if (kind) {
      dropFilter(kind);
      return true;
    }
    return false;
  };

  const handleListKey = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      focusRow(focusIndex + 1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      if (focusIndex === 0) searchRef.current?.focus();
      else focusRow(focusIndex - 1);
    } else if (e.key === "Escape") {
      if (handleEscape()) e.preventDefault();
    }
  };

  const addable = THREADS_FILTER_KINDS.filter((k) => !chips.includes(k));

  return (
    <div data-slot="threads-list-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar
        title="Threads"
        actions={
          <>
            <HeaderIconButton
              label="Search"
              shortcut="/"
              pressed={searchOpen}
              onClick={() => (searchOpen ? closeSearch() : openSearch())}
              data-slot="threads-search-toggle"
            >
              <Search />
            </HeaderIconButton>
            <HeaderIconButton
              label="New thread"
              shortcut="⌘N"
              onClick={() => openNewThreadPalette({ projectId: filters.projectId })}
              data-slot="threads-new"
            >
              <Plus />
            </HeaderIconButton>
          </>
        }
      />

      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-4 sm:px-6 sm:py-5">
        <div className="mx-auto flex w-full max-w-3xl flex-col gap-3">
          {/* View tabs, filter on the right (flat, owner follow-up 2) */}
          <div className="flex items-center gap-2">
            <ViewTabs
              label="Threads"
              items={THREADS_VIEWS.map((v) => ({ id: v, label: THREADS_VIEW_LABEL[v] }))}
              value={view}
              onValueChange={(v) => go(v, v === "mine" ? { ...filters, participant: undefined } : filters)}
              className="min-w-0 flex-1"
            />
            <div className="ml-auto flex items-center gap-0.5">
              {addable.length > 0 && (
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={
                      <button
                        type="button"
                        aria-label="Filter"
                        data-slot="threads-filter"
                        className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-1 outline-none transition-colors duration-100 hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 aria-expanded:bg-secondary aria-expanded:text-foreground [&_svg]:size-(--icon-sm)"
                      />
                    }
                  >
                    <Filter />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="w-56" data-slot="threads-filter-menu">
                    {addable.map((kind) => {
                      const Icon = FILTER_ICON[kind];
                      const hint = THREADS_QUERY_HINT[kind];
                      return (
                        <DropdownMenuSub key={kind}>
                          <DropdownMenuSubTrigger data-filter={kind}>
                            <Icon />
                            <span className="min-w-0 flex-1 truncate">{THREADS_FILTER_LABEL[kind]}</span>
                            {hint && <DropdownMenuHint className="ml-0">{hint}</DropdownMenuHint>}
                          </DropdownMenuSubTrigger>
                          <DropdownMenuSubContent className="max-h-72 w-56 overflow-y-auto">
                            <ChoiceItems
                              choices={filterChoices(kind, view, filters, sources)}
                              onPick={(value) => applyFilter(kind, value)}
                            />
                          </DropdownMenuSubContent>
                        </DropdownMenuSub>
                      );
                    })}
                    {chips.some((k) => !(k === "participant" && view === "mine")) && (
                      <>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem onClick={clearAll}>
                          <X />
                          <span>Clear filters</span>
                        </DropdownMenuItem>
                      </>
                    )}
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </div>
          </div>

          <Collapse open={searchOpen || Boolean(query)}>
            <label className="flex h-8 items-center gap-2 border-b-[0.5px] border-border-1 px-1 text-caption">
              <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
              <input
                ref={searchRef}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    focusRow(0);
                  } else if (e.key === "Escape") {
                    e.preventDefault();
                    if (!handleEscape()) closeSearch();
                  } else if (e.key === "Enter" && navigable[0]) {
                    e.preventDefault();
                    const first = navigable[0];
                    nav.push(first.isCaptain ? `/bots/${first.id}` : `/threads/${first.id}`);
                  }
                }}
                placeholder="Search, or status: model: project:"
                aria-label="Search threads"
                className="h-full min-w-0 flex-1 bg-transparent text-foreground outline-none placeholder:text-muted-foreground-2 max-sm:text-[16px]"
              />
              {query && (
                <button
                  type="button"
                  aria-label="Clear search"
                  onClick={() => setQuery("")}
                  className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
                >
                  <X className="size-3" />
                </button>
              )}
            </label>
          </Collapse>

          {/* Filter chips, each with × (owner follow-up 2) */}
          {chips.length > 0 && (
            <FlipGroup
              signature={chips.join(",")}
              className="no-scrollbar -mx-1 flex items-center gap-1.5 overflow-x-auto px-1 py-0.5"
            >
              {chips.map((kind) => (
                <FilterChip
                  key={kind}
                  kind={kind}
                  value={chipValueLabel(kind, view, filters, sources)}
                  choices={filterChoices(kind, view, filters, sources)}
                  onPick={(value) => applyFilter(kind, value)}
                  onRemove={() => dropFilter(kind)}
                />
              ))}
            </FlipGroup>
          )}

          {/* Groups */}
          {loading ? (
            <ThreadsPageSkeleton />
          ) : groups.length === 0 ? (
            <div data-slot="threads-page-empty" className="flex flex-col items-center gap-2 py-14 text-center">
              <Ton618Mark size={20} className="text-muted-foreground-3" />
              <span className="text-caption text-muted-foreground-2">
                {fetched.length === 0 && chips.length <= 1 && !query
                  ? view === "archived"
                    ? "Nothing archived"
                    : "No threads yet"
                  : "No threads match"}
              </span>
              {(query || chips.some((k) => !(k === "participant" && view === "mine"))) && (
                <button
                  type="button"
                  onClick={clearAll}
                  className="cursor-pointer rounded-sm text-caption font-medium text-muted-foreground-1 underline-offset-2 hover:text-foreground hover:underline"
                >
                  Clear filters
                </button>
              )}
              <span className="mt-2 flex items-center gap-3 text-micro text-muted-foreground-3 pointer-coarse:hidden">
                <span className="flex items-center gap-1">
                  <Kbd>/</Kbd> Search
                </span>
                <span className="flex items-center gap-1">
                  <Kbd>↑↓</Kbd> Move
                </span>
                <span className="flex items-center gap-1">
                  <Kbd>↵</Kbd> Open
                </span>
                <span className="flex items-center gap-1">
                  <Kbd>Esc</Kbd> Clear
                </span>
              </span>
            </div>
          ) : (
            <div ref={listRef} onKeyDown={handleListKey}>
              <FlipGroup
                signature={signature}
                disabled={visible.length > FLIP_MAX_ROWS}
                className="flex flex-col gap-3"
              >
                {groups.map((group) => {
                  const collapsed = isCollapsed(group.key);
                  return (
                    <section key={group.key} data-flip-key={`group:${group.key}`} data-slot="threads-page-group">
                      <button
                        type="button"
                        onClick={() => toggle(group.key)}
                        aria-expanded={!collapsed}
                        className="flex h-7 w-full cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-caption font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-row-hover focus-visible:ring-2 focus-visible:ring-ring/25"
                      >
                        <ChevronRight
                          className={cn(
                            "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150",
                            !collapsed && "rotate-90",
                          )}
                        />
                        <span>{THREADS_GROUP_LABEL[group.key]}</span>
                        <span className="text-micro text-muted-foreground-3 tabular-nums">{group.threads.length}</span>
                      </button>
                      <Collapse open={!collapsed} unmountWhenClosed>
                        <div className="flex flex-col gap-px pt-0.5">
                          {group.threads.map((thread) => (
                            <ThreadsPageRow
                              key={thread.id}
                              thread={thread}
                              liveStatus={live.get(thread.id)}
                              ctx={rowCtx}
                              tabStop={thread.id === focusedRowId}
                              onFocusRow={() => setFocusedId(thread.id)}
                            />
                          ))}
                        </div>
                      </Collapse>
                    </section>
                  );
                })}
              </FlipGroup>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
