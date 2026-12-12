import * as React from "react";
import { useSearchParams } from "react-router-dom";
import {
  Check,
  CircleDashed,
  ListFilter,
  Maximize2,
  Minimize2,
  Plus,
  Search,
  SlidersHorizontal,
  X,
} from "lucide-react";
import {
  useCaptains,
  useCreateThread,
  useIssue,
  useIssues,
  useThreads,
  type EffortLevel,
  type Issue,
  type IssuePriority,
  type IssueStatus,
} from "@ton618/core";
import {
  Button,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  Switch,
  cn,
  toast,
} from "@ton618/ui";
import { ThreadEntityResolverProvider } from "../entities";
import { useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { InlineIssueComposer } from "../workspace-panel/issue-composer";
import { IssueDetailTab } from "../workspace-panel/issue-detail/issue-detail-tab";
import {
  ISSUE_PRIORITY_LABEL,
  ISSUE_PRIORITY_ORDER,
  ISSUE_STATUS_LABEL,
  groupIssues,
  isIssueClosed,
  isStatusCollapsedByDefault,
  issueGroupStatus,
  issueNeedsYou,
  normalizeIssuePriority,
  splitIssueTree,
} from "../workspace-panel/issue-model";
import {
  CollapsibleGroup,
  IssueStatusIcon,
  PanelIconButton,
  PriorityBars,
  SectionHeader,
  type BotIdentity,
} from "../workspace-panel/issue-primitives";
import {
  IssueListRow,
  IssueListRowSkeleton,
  type IssueRowContext,
} from "../workspace-panel/issue-row";

export type GlobalIssuesScope =
  | "for_you"
  | "assigned"
  | "created"
  | "mentioned"
  | "all";

export const GLOBAL_ISSUE_STATUS_ORDER: readonly IssueStatus[] = [
  "needs_you",
  "in_progress",
  "in_review",
  "todo",
  "done",
  "cancelled",
];

const SCOPE_PILLS: readonly { id: GlobalIssuesScope; label: string }[] = [
  { id: "for_you", label: "For you" },
  { id: "assigned", label: "Assigned to me" },
  { id: "created", label: "Created by me" },
  { id: "mentioned", label: "Mentioned" },
  { id: "all", label: "All" },
];

export interface GlobalIssueFilters {
  statuses: Set<IssueStatus>;
  priorities: Set<IssuePriority>;
  labels: Set<string>;
}

const EMPTY_FILTERS: GlobalIssueFilters = {
  statuses: new Set(),
  priorities: new Set(),
  labels: new Set(),
};

function toggleIn<T>(set: Set<T>, value: T): Set<T> {
  const next = new Set(set);
  if (next.has(value)) next.delete(value);
  else next.add(value);
  return next;
}

function activeFilterCount(f: GlobalIssueFilters): number {
  return f.statuses.size + f.priorities.size + f.labels.size;
}

/** Parse `?pane=issue:<CODE>` search param into the issue code/id, or null. */
export function parseIssuePaneParam(pane: string | null | undefined): string | null {
  if (!pane) return null;
  const trimmed = pane.trim();
  if (!trimmed.startsWith("issue:")) return null;
  const code = trimmed.slice("issue:".length).trim();
  return code || null;
}

/** Build the `?pane=...` value for an issue code/id. */
export function formatIssuePaneParam(codeOrId: string): string {
  return `issue:${codeOrId.trim()}`;
}

/** Filter global workspace issues by scope pill. */
export function filterIssuesByScope(
  issues: readonly Issue[],
  scope: GlobalIssuesScope,
): Issue[] {
  switch (scope) {
    case "for_you":
      return issues.filter(
        (i) =>
          !isIssueClosed(i) &&
          (issueNeedsYou(i) ||
            i.status === "in_progress" ||
            i.status === "in_review"),
      );
    case "assigned":
      return issues.filter((i) => !isIssueClosed(i) && Boolean(i.assignedThreadId));
    case "mentioned":
      return issues.filter((i) => {
        const desc = i.description ?? "";
        return /@[A-Za-z0-9_.-]+/.test(desc) || issueNeedsYou(i);
      });
    case "created":
    case "all":
    default:
      return [...issues];
  }
}

const SCOPE_CHIP =
  "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-2.5 text-caption font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/25";

function SplitPaneHeader({
  issueCodeOrId,
  expanded,
  onToggleExpand,
  onClose,
}: {
  issueCodeOrId: string;
  expanded: boolean;
  onToggleExpand: () => void;
  onClose: () => void;
}): React.JSX.Element {
  const detailQuery = useIssue(issueCodeOrId);
  const issue = detailQuery.data?.issue;

  return (
    <div
      data-slot="issues-pane-header"
      className="flex h-11 shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 bg-panel px-3"
    >
      {issue ? (
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <IssueStatusIcon
            status={issueNeedsYou(issue) ? "needs_you" : issue.status}
            size={14}
          />
          <span className="shrink-0 font-mono text-caption text-muted-foreground-2 tabular-nums">
            {issue.code}
          </span>
          <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
            {issue.title}
          </span>
        </div>
      ) : (
        <div className="flex min-w-0 flex-1 items-center gap-2" aria-hidden="true">
          <Skeleton className="size-3.5 rounded-full" />
          <Skeleton className="h-3 w-14 rounded-[3px]" />
          <Skeleton className="h-3 w-40 rounded-[3px]" />
        </div>
      )}
      <div className="flex shrink-0 items-center gap-0.5">
        <PanelIconButton
          aria-label={expanded ? "Restore detail width" : "Expand detail pane"}
          title={expanded ? "Restore width" : "Expand"}
          onClick={onToggleExpand}
          className="hidden lg:inline-flex"
        >
          {expanded ? <Minimize2 /> : <Maximize2 />}
        </PanelIconButton>
        <PanelIconButton
          aria-label="Close issue detail"
          title="Close (Esc)"
          onClick={onClose}
        >
          <X />
        </PanelIconButton>
      </div>
    </div>
  );
}

/** `/issues` — Capy-inspired flat split-pane issue workspace. */
export function IssuesPage(): React.JSX.Element {
  const nav = useNavigation();
  const [searchParams, setSearchParams] = useSearchParams();
  const paneIssueCode = parseIssuePaneParam(searchParams.get("pane"));

  const [scope, setScope] = React.useState<GlobalIssuesScope>("for_you");
  const [searchOpen, setSearchOpen] = React.useState(false);
  const [search, setSearch] = React.useState("");
  const [filters, setFilters] = React.useState<GlobalIssueFilters>(EMPTY_FILTERS);
  const [groupByStatus, setGroupByStatus] = React.useState(true);
  const [showSubIssues, setShowSubIssues] = React.useState(false);
  const [composerOpen, setComposerOpen] = React.useState(false);
  const [paneExpanded, setPaneExpanded] = React.useState(false);
  const [spawningIssueId, setSpawningIssueId] = React.useState<string | null>(null);
  const [collapsed, setCollapsed] = React.useState<Set<IssueStatus>>(
    () => new Set(GLOBAL_ISSUE_STATUS_ORDER.filter(isStatusCollapsedByDefault)),
  );

  const issuesQuery = useIssues({ limit: 300 });
  const captainsQuery = useCaptains();
  const threadsQuery = useThreads({ archived: false, limit: 200 });
  const createThread = useCreateThread();

  const captains = React.useMemo(() => captainsQuery.data ?? [], [captainsQuery.data]);
  const botsById = React.useMemo(() => {
    const map = new Map<string, BotIdentity>();
    for (const c of captains) {
      map.set(c.id, {
        id: c.id,
        name: c.title || "Captain",
        avatar: c.captainAvatar,
      });
    }
    return map;
  }, [captains]);

  const crewLookup = React.useMemo(
    () => new Map((threadsQuery.data ?? []).map((t) => [t.id, t])),
    [threadsQuery.data],
  );

  const allIssues = React.useMemo(() => issuesQuery.data ?? [], [issuesQuery.data]);
  const forYouCount = React.useMemo(
    () => filterIssuesByScope(allIssues, "for_you").length,
    [allIssues],
  );

  // If "For you" is empty once loaded and user hasn't explicitly narrowed, keep it clean & offer switching to All.
  const scopedIssues = React.useMemo(
    () => filterIssuesByScope(allIssues, scope),
    [allIssues, scope],
  );

  const labelOptions = React.useMemo(() => {
    const set = new Set<string>();
    for (const i of allIssues) for (const l of i.labels ?? []) set.add(l);
    return [...set].sort((a, b) => a.localeCompare(b));
  }, [allIssues]);

  const { visible, childrenByParent } = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    const matches = (i: Issue): boolean => {
      if (q) {
        const hay = `${i.code} ${i.title} ${(i.labels ?? []).join(" ")}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      if (filters.statuses.size > 0 && !filters.statuses.has(issueGroupStatus(i))) {
        return false;
      }
      if (
        filters.priorities.size > 0 &&
        !filters.priorities.has(normalizeIssuePriority(i.priority))
      ) {
        return false;
      }
      if (
        filters.labels.size > 0 &&
        !(i.labels ?? []).some((l) => filters.labels.has(l))
      ) {
        return false;
      }
      return true;
    };
    const tree = splitIssueTree(scopedIssues);
    const base = showSubIssues ? scopedIssues : tree.roots;
    return { visible: base.filter(matches), childrenByParent: tree.childrenByParent };
  }, [scopedIssues, search, filters, showSubIssues]);

  const groups = React.useMemo(
    () => groupIssues(visible, { order: GLOBAL_ISSUE_STATUS_ORDER }),
    [visible],
  );

  const setPaneIssue = React.useCallback(
    (codeOrNull: string | null) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (codeOrNull) next.set("pane", formatIssuePaneParam(codeOrNull));
          else next.delete("pane");
          return next;
        },
        { replace: false },
      );
    },
    [setSearchParams],
  );

  React.useEffect(() => {
    if (!paneIssueCode) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      setPaneIssue(null);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [paneIssueCode, setPaneIssue]);

  const handleOpenIssue = React.useCallback(
    (issue: Issue) => setPaneIssue(issue.code),
    [setPaneIssue],
  );

  const handleSpawnCrew = React.useCallback(
    (issue: Issue) => {
      setSpawningIssueId(issue.id);
      const ownerCaptain = issue.captainId
        ? captains.find((c) => c.id === issue.captainId)
        : undefined;
      const cfg = ownerCaptain?.botConfig;
      const initialMessage = [
        `Work on issue ${issue.code}: ${issue.title}`,
        issue.description?.trim() ? `\n${issue.description.trim()}` : "",
      ]
        .filter(Boolean)
        .join("\n");

      createThread.mutate(
        {
          captainId: issue.captainId,
          projectId: issue.projectId ?? ownerCaptain?.projectId,
          targetId: cfg?.crewTargetId ?? ownerCaptain?.targetId,
          machineId: cfg?.crewMachineId,
          cwd:
            issue.projectId || ownerCaptain?.projectId
              ? undefined
              : ownerCaptain?.cwd,
          createWorktree: Boolean(issue.projectId || ownerCaptain?.projectId),
          issueId: issue.id,
          title: issue.title,
          harness: cfg?.crewHarness ?? ownerCaptain?.harness,
          modelKey: cfg?.crewModelKey ?? ownerCaptain?.modelKey,
          routeId: cfg?.crewRouteId ?? ownerCaptain?.routeId,
          effort:
            (cfg?.crewEffort as EffortLevel | undefined) ?? ownerCaptain?.effort,
          initialMessage,
        },
        {
          onSuccess: (created) => {
            setSpawningIssueId(null);
            toast.success(`Started crew for ${issue.code}`);
            nav.push(`/threads/${created.id}`);
          },
          onError: (err) => {
            setSpawningIssueId(null);
            toast.error(err.message || "Couldn't spawn crew thread");
          },
        },
      );
    },
    [captains, createThread, nav],
  );

  const rowCtx: IssueRowContext = React.useMemo(
    () => ({
      bot: null,
      botsById,
      crew: crewLookup,
      onOpenIssue: handleOpenIssue,
      selectedIssueKey: paneIssueCode,
      prefetchByCode: true,
    }),
    [botsById, crewLookup, handleOpenIssue, paneIssueCode],
  );

  const activeFilters = activeFilterCount(filters);
  const narrowed = Boolean(search.trim()) || activeFilters > 0;
  const toggleGroup = (st: IssueStatus) => setCollapsed((prev) => toggleIn(prev, st));

  const renderRows = (list: readonly Issue[]) =>
    list.map((issue) => (
      <IssueListRow
        key={issue.id}
        issue={issue}
        ctx={rowCtx}
        showCode
        childrenIssues={showSubIssues ? [] : childrenByParent.get(issue.id)}
        childrenByParent={childrenByParent}
      />
    ));

  const activePaneIssue = React.useMemo(
    () =>
      paneIssueCode
        ? allIssues.find(
            (i) =>
              i.code.toLowerCase() === paneIssueCode.toLowerCase() ||
              i.id === paneIssueCode,
          )
        : undefined,
    [allIssues, paneIssueCode],
  );

  return (
    <div data-slot="issues-page" className="relative flex h-full min-h-0 w-full bg-panel">
      {/* Left list column */}
      <div
        className={cn(
          "flex min-h-0 min-w-0 flex-1 flex-col",
          paneIssueCode && paneExpanded && "hidden lg:flex lg:max-w-[36%]",
        )}
      >
        <TopBar
          title={
            <span className="flex items-center gap-2">
              <CircleDashed className="size-4 text-muted-foreground-1" />
              <span>Issues</span>
              {issuesQuery.isLoading ? (
                <Skeleton className="h-3.5 w-6 rounded-[3px]" />
              ) : (
                <span className="text-caption font-normal text-muted-foreground-2 tabular-nums">
                  {allIssues.length}
                </span>
              )}
            </span>
          }
          actions={
            <div className="flex items-center gap-1">
              <PanelIconButton
                aria-label="Search issues"
                title="Search"
                active={searchOpen || Boolean(search)}
                onClick={() => {
                  setSearchOpen((v) => !v);
                  if (searchOpen) setSearch("");
                }}
              >
                <Search />
              </PanelIconButton>

              <GlobalFilterPopover
                filters={filters}
                onChange={setFilters}
                labelOptions={labelOptions}
              />

              <Popover>
                <PopoverTrigger
                  render={
                    <PanelIconButton
                      aria-label="Display options"
                      title="Display options"
                    />
                  }
                >
                  <SlidersHorizontal />
                </PopoverTrigger>
                <PopoverContent align="end" className="w-56 gap-2 p-2.5">
                  <span className="text-caption font-medium text-foreground">
                    Display
                  </span>
                  <label className="flex cursor-pointer items-center justify-between gap-2 text-caption text-foreground/90">
                    Group by status
                    <Switch
                      size="sm"
                      checked={groupByStatus}
                      onCheckedChange={setGroupByStatus}
                    />
                  </label>
                  <label className="flex cursor-pointer items-center justify-between gap-2 text-caption text-foreground/90">
                    Show sub-issues
                    <Switch
                      size="sm"
                      checked={showSubIssues}
                      onCheckedChange={setShowSubIssues}
                    />
                  </label>
                </PopoverContent>
              </Popover>

              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => setComposerOpen((v) => !v)}
                className="ml-1"
              >
                <Plus className="size-3.5" />
                <span>New issue</span>
              </Button>
            </div>
          }
        />

        {/* Scope pill strip */}
        <div className="flex shrink-0 items-center gap-1.5 border-b-[0.5px] border-border-1 px-4 py-2">
          <div
            role="tablist"
            aria-label="Issue scope"
            className="no-scrollbar flex min-w-0 flex-1 items-center gap-1 overflow-x-auto"
          >
            {SCOPE_PILLS.map((pill) => {
              const active = scope === pill.id;
              return (
                <button
                  key={pill.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setScope(pill.id)}
                  className={cn(
                    SCOPE_CHIP,
                    active
                      ? "bg-secondary text-foreground shadow-[inset_0_0_0_0.5px_var(--border-2)]"
                      : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                  )}
                >
                  <span>{pill.label}</span>
                  {pill.id === "for_you" && (
                    <span className="min-w-[1ch] text-muted-foreground-2 tabular-nums">
                      {issuesQuery.isLoading ? "–" : forYouCount}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </div>

        {/* Scrollable list body */}
        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
          <div className="mx-auto flex w-full max-w-4xl flex-col gap-3">
            {searchOpen && (
              <div className="relative flex items-center">
                <Search className="pointer-events-none absolute left-2.5 size-3.5 text-muted-foreground-3" />
                <input
                  autoFocus
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") {
                      setSearch("");
                      setSearchOpen(false);
                    }
                  }}
                  placeholder="Search issues by code, title, or label…"
                  aria-label="Search issues"
                  className="h-8 w-full rounded-md border-[0.5px] border-border-1 bg-card pr-7 pl-8 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
                />
                {search && (
                  <button
                    type="button"
                    aria-label="Clear search"
                    onClick={() => setSearch("")}
                    className="absolute right-2 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
                  >
                    <X className="size-3" />
                  </button>
                )}
              </div>
            )}

            {composerOpen && (
              <InlineIssueComposer
                onCreated={(created) => setPaneIssue(created.code)}
                onCancel={() => setComposerOpen(false)}
              />
            )}

            {issuesQuery.isLoading ? (
              <div className="flex flex-col gap-2.5" aria-hidden="true">
                {[3, 4, 2].map((n, gi) => (
                  <div key={gi} className="flex flex-col gap-1">
                    <div className="flex h-8 items-center rounded-lg bg-secondary/65 px-2.5">
                      <Skeleton className="h-3 w-24 rounded-[3px]" />
                    </div>
                    {Array.from({ length: n }, (_, i) => (
                      <IssueListRowSkeleton key={i} />
                    ))}
                  </div>
                ))}
              </div>
            ) : visible.length === 0 ? (
              <div className="flex flex-col items-center gap-2 rounded-lg border-[0.5px] border-dashed border-border-2 px-4 py-8 text-center">
                <p className="text-caption font-medium text-foreground/85">
                  {narrowed
                    ? "No matching issues"
                    : scope === "for_you"
                      ? "All caught up"
                      : "No issues in this view"}
                </p>
                <p className="max-w-xs text-micro text-muted-foreground-2">
                  {narrowed
                    ? "Try clearing a filter or searching for another term."
                    : scope === "for_you" && allIssues.length > 0
                      ? "Nothing needs you or is actively in progress right now."
                      : "Create an issue to coordinate tasks across captains and crew threads."}
                </p>
                {scope === "for_you" && allIssues.length > 0 && !narrowed && (
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    onClick={() => setScope("all")}
                    className="mt-1"
                  >
                    View all {allIssues.length} issues
                  </Button>
                )}
              </div>
            ) : groupByStatus ? (
              <div className="flex flex-col gap-2.5">
                {groups.map((group) => {
                  const open = !collapsed.has(group.status);
                  return (
                    <section
                      key={group.status}
                      data-status={group.status}
                      className="flex flex-col gap-0.5"
                    >
                      <SectionHeader
                        data-section={group.status}
                        icon={<IssueStatusIcon status={group.status} size={13} />}
                        label={ISSUE_STATUS_LABEL[group.status]}
                        count={group.issues.length}
                        open={open}
                        onToggle={() => toggleGroup(group.status)}
                      />
                      <CollapsibleGroup open={open}>
                        <div className="flex flex-col pt-0.5">
                          {renderRows(group.issues)}
                        </div>
                      </CollapsibleGroup>
                    </section>
                  );
                })}
              </div>
            ) : (
              <div className="flex flex-col">{renderRows(visible)}</div>
            )}
          </div>
        </div>
      </div>

      {/* Right split detail pane when ?pane=issue:<CODE> */}
      {paneIssueCode && (
        <aside
          key={paneIssueCode}
          aria-label="Issue detail"
          data-slot="issues-detail-pane"
          className={cn(
            "ton-pane-enter flex min-h-0 flex-col border-l-[0.5px] border-border-1 bg-panel",
            "fixed inset-0 z-30 md:static md:inset-auto md:z-auto",
            paneExpanded
              ? "md:w-[64%] md:min-w-[480px] md:max-w-[920px]"
              : "md:w-[46%] md:min-w-[380px] md:max-w-[640px]",
          )}
        >
          <SplitPaneHeader
            issueCodeOrId={paneIssueCode}
            expanded={paneExpanded}
            onToggleExpand={() => setPaneExpanded((v) => !v)}
            onClose={() => setPaneIssue(null)}
          />
          <ThreadEntityResolverProvider
            projectId={activePaneIssue?.projectId}
            captainId={activePaneIssue?.captainId}
            onSelectIssue={(iss) => setPaneIssue(iss.code)}
          >
            <IssueDetailTab
              issueIdOrCode={paneIssueCode}
              bot={
                activePaneIssue?.captainId
                  ? (botsById.get(activePaneIssue.captainId) ?? null)
                  : null
              }
              onOpenIssue={(iss) => setPaneIssue(iss.code)}
              onClose={() => setPaneIssue(null)}
              onSpawnCrew={handleSpawnCrew}
              spawningIssueId={spawningIssueId}
            />
          </ThreadEntityResolverProvider>
        </aside>
      )}
    </div>
  );
}

function GlobalFilterPopover({
  filters,
  onChange,
  labelOptions,
}: {
  filters: GlobalIssueFilters;
  onChange: (next: GlobalIssueFilters) => void;
  labelOptions: readonly string[];
}): React.JSX.Element {
  const count = activeFilterCount(filters);
  const row =
    "flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1 text-left text-caption text-foreground/90 transition-colors hover:bg-popover-hover";
  return (
    <Popover>
      <PopoverTrigger
        render={
          <PanelIconButton
            aria-label={count > 0 ? `Filter (${count} active)` : "Filter"}
            title="Filter"
            active={count > 0}
            className="relative"
          />
        }
      >
        <ListFilter />
        {count > 0 && (
          <span className="absolute -top-0.5 -right-0.5 grid size-3 place-items-center rounded-full bg-foreground text-[8px] font-semibold text-background tabular-nums">
            {count}
          </span>
        )}
      </PopoverTrigger>
      <PopoverContent
        align="end"
        className="max-h-[min(28rem,var(--available-height))] w-60 gap-2 overflow-y-auto p-2"
      >
        <div className="flex items-center justify-between px-1">
          <span className="text-caption font-medium text-foreground">Filter</span>
          {count > 0 && (
            <button
              type="button"
              onClick={() => onChange(EMPTY_FILTERS)}
              className="cursor-pointer text-micro text-muted-foreground-2 hover:text-foreground"
            >
              Clear
            </button>
          )}
        </div>
        <div className="flex flex-col">
          <span className="px-1.5 pb-0.5 text-micro text-muted-foreground-3">Status</span>
          {GLOBAL_ISSUE_STATUS_ORDER.map((st) => (
            <button
              key={st}
              type="button"
              onClick={() =>
                onChange({ ...filters, statuses: toggleIn(filters.statuses, st) })
              }
              className={row}
            >
              <IssueStatusIcon status={st} size={13} />
              <span className="flex-1">{ISSUE_STATUS_LABEL[st]}</span>
              {filters.statuses.has(st) && (
                <Check className="size-3 text-muted-foreground-1" />
              )}
            </button>
          ))}
        </div>
        <div className="flex flex-col">
          <span className="px-1.5 pb-0.5 text-micro text-muted-foreground-3">Priority</span>
          {ISSUE_PRIORITY_ORDER.map((p) => (
            <button
              key={p}
              type="button"
              onClick={() =>
                onChange({ ...filters, priorities: toggleIn(filters.priorities, p) })
              }
              className={row}
            >
              <PriorityBars priority={p} />
              <span className="flex-1">{ISSUE_PRIORITY_LABEL[p]}</span>
              {filters.priorities.has(p) && (
                <Check className="size-3 text-muted-foreground-1" />
              )}
            </button>
          ))}
        </div>
        {labelOptions.length > 0 && (
          <div className="flex flex-col">
            <span className="px-1.5 pb-0.5 text-micro text-muted-foreground-3">Labels</span>
            {labelOptions.map((l) => (
              <button
                key={l}
                type="button"
                onClick={() =>
                  onChange({ ...filters, labels: toggleIn(filters.labels, l) })
                }
                className={row}
              >
                <span className="size-2 shrink-0 rounded-full bg-muted-foreground-3" />
                <span className="min-w-0 flex-1 truncate">{l}</span>
                {filters.labels.has(l) && (
                  <Check className="size-3 text-muted-foreground-1" />
                )}
              </button>
            ))}
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
