import * as React from "react";
import { Search, SlidersHorizontal, X } from "lucide-react";
import {
  useCaptainCrew,
  useCaptains,
  useIssueCounts,
  useIssueFlatList,
  useIssueGroups,
  type Issue,
  type IssuePriority,
  type IssueStatus,
  type Thread,
} from "@ton618/core";
import {
  Input,
  Pressable,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Switch,
  cn,
} from "@ton618/ui";
import { ShowMoreButton } from "../common/show-more-button";
import { useDebouncedValue } from "../projects/combobox";
import {
  ISSUE_STATUS_LABEL,
  ISSUE_STATUS_ORDER,
  isStatusCollapsedByDefault,
  splitIssueTree,
} from "./issue-model";
import {
  CollapsibleGroup,
  IssueStatusIcon,
  PanelIconButton,
  SectionHeader,
  type BotIdentity,
} from "./issue-primitives";
import { IssueListRow, IssueListRowSkeleton, type IssueRowContext } from "./issue-row";
import {
  EMPTY_FILTERS,
  FilterPopover,
  filterCount,
  toggleIn,
  type IssueFilters,
} from "./issues-filter-popover";
import { listEndRow, type ListEndRow } from "./issues-list-end-model";
import { issuesTabQuery, type IssuesTabScope } from "./issues-tab-model";
import { readIssuesTabView, type IssuesTabViewState } from "./issues-tab-view-cache";
import { useIssuesTabViewMemory } from "./use-issues-tab-view-memory";
import { SECTION_BAR } from "./section-bar";

export interface IssuesTabProps {
  threadId: string;
  thread?: Thread;
  isBot: boolean;
  /** Opens an issue as its own panel tab. */
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
  className?: string;
}

type Scope = IssuesTabScope;

export function useBotIdentity(
  threadId: string,
  thread: Thread | undefined,
  isBot: boolean,
): BotIdentity | null {
  return React.useMemo(() => {
    if (isBot) {
      return {
        id: threadId,
        name: thread?.title || "Captain",
        avatar: thread?.captainAvatar,
      };
    }
    return null;
  }, [isBot, threadId, thread?.title, thread?.captainAvatar]);
}

/** Rows per page in the Issues tab: each status group (or the flat list) shows this many, then "Show N more". */
export const ISSUES_TAB_PAGE_SIZE = 30;

/** Paging key for the flat (ungrouped) list. */
const FLAT_PAGE = "flat";
type PageKey = IssueStatus | typeof FLAT_PAGE;

const CHIP =
  "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-2.5 text-caption font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/25";

export function IssuesTab({
  threadId,
  thread,
  isBot,
  onOpenIssue,
  className,
}: IssuesTabProps): React.JSX.Element {
  // Returning from an issue remounts this tab: start from the view the reader left (L1).
  const [restored] = React.useState<IssuesTabViewState | undefined>(() => readIssuesTabView(threadId));
  const [scope, setScope] = React.useState<Scope>(() => (restored?.scope as Scope | undefined) ?? "all");
  const [searchOpen, setSearchOpen] = React.useState(restored?.searchOpen ?? false);
  const [search, setSearch] = React.useState(restored?.search ?? "");
  const [filters, setFilters] = React.useState<IssueFilters>(() =>
    restored
      ? {
          statuses: new Set(restored.statuses as IssueStatus[]),
          priorities: new Set(restored.priorities as IssuePriority[]),
          labels: new Set(restored.labels),
        }
      : EMPTY_FILTERS,
  );
  const [groupByStatus, setGroupByStatus] = React.useState(restored?.groupByStatus ?? true);
  const [showSubIssues, setShowSubIssues] = React.useState(restored?.showSubIssues ?? false);
  const [collapsed, setCollapsed] = React.useState<Set<IssueStatus>>(
    () =>
      new Set(
        (restored?.collapsed as IssueStatus[] | undefined) ??
          ISSUE_STATUS_ORDER.filter(isStatusCollapsedByDefault),
      ),
  );

  // Search and filters run on the server (L2): the query below is the whole view.
  const debouncedSearch = useDebouncedValue(search.trim(), 250);
  const query = React.useMemo(
    () => issuesTabQuery({ threadId, thread, isBot, scope, search: debouncedSearch, filters, showSubIssues }),
    [threadId, thread, isBot, scope, debouncedSearch, filters, showSubIssues],
  );
  const queryKey = JSON.stringify(query);
  const restoreRows = restored?.pagingKey === queryKey ? restored.limits : undefined;
  const grouped = useIssueGroups(query, {
    enabled: groupByStatus,
    initialWindows: restoreRows as Partial<Record<IssueStatus, number>> | undefined,
  });
  const flat = useIssueFlatList(query, { enabled: !groupByStatus, initialRows: restoreRows?.[FLAT_PAGE] });
  const flatCounts = useIssueCounts(query, { enabled: !groupByStatus, labels: true });
  const assignedCounts = useIssueCounts(
    issuesTabQuery({ threadId, thread, isBot, scope: "assigned", search: "", filters: EMPTY_FILTERS, showSubIssues }),
    { enabled: isBot },
  );
  const crewQuery = useCaptainCrew(isBot ? threadId : undefined, { enabled: isBot });
  const captainsQuery = useCaptains({ enabled: scope === "mentioned" });

  const bot = useBotIdentity(threadId, thread, isBot);
  const crewLookup = React.useMemo(
    () => new Map((crewQuery.data ?? []).map((t) => [t.id, t])),
    [crewQuery.data],
  );
  const botsById = React.useMemo(
    () =>
      new Map(
        (captainsQuery.data ?? []).map((c) => [
          c.id,
          { id: c.id, name: c.title || "Captain", avatar: c.captainAvatar },
        ]),
      ),
    [captainsQuery.data],
  );

  const assignedCount = assignedCounts.data?.total ?? 0;
  const labelOptions = (groupByStatus ? grouped.data?.labels : flatCounts.data?.labels) ?? [];
  const groups = grouped.data?.groups ?? [];
  const flatIssues = flat.data?.issues ?? [];
  const total = groupByStatus ? (grouped.data?.total ?? 0) : (flatCounts.data?.total ?? flatIssues.length);
  const childrenByParent = React.useMemo(() => {
    const all = groupByStatus ? groups.flatMap((g) => g.issues) : flatIssues;
    return splitIssueTree(all).childrenByParent;
  }, [groupByStatus, groups, flatIssues]);

  const rowCtx: IssueRowContext = React.useMemo(
    () => ({ bot, botsById, crew: crewLookup, onOpenIssue, readOnly: true }),
    [bot, botsById, crewLookup, onOpenIssue],
  );

  const loading = groupByStatus ? grouped.isLoading : flat.isLoading;

  // Rows revealed per group, remembered with the view so a return re-reads the same rows.
  const revealed: Record<string, number> = {};
  if (groupByStatus) {
    for (const g of groups) if (g.issues.length > ISSUES_TAB_PAGE_SIZE) revealed[g.status] = g.issues.length;
  } else if (flatIssues.length > ISSUES_TAB_PAGE_SIZE) {
    revealed[FLAT_PAGE] = flatIssues.length;
  }
  const rootRef = useIssuesTabViewMemory(
    threadId,
    {
      pagingKey: queryKey,
      limits: revealed,
      scope,
      search,
      searchOpen,
      statuses: [...filters.statuses],
      priorities: [...filters.priorities],
      labels: [...filters.labels],
      groupByStatus,
      showSubIssues,
      collapsed: [...collapsed],
    },
    restored,
    !loading,
  );
  const activeFilters = filterCount(filters);
  const narrowed = Boolean(search.trim()) || activeFilters > 0;

  const toggleGroup = (st: IssueStatus) => setCollapsed((prev) => toggleIn(prev, st));

  const renderRows = (list: readonly Issue[], page: PageKey, end: ListEndRow, onEnd: () => void) => (
    <>
      {list.map((issue) => (
        <IssueListRow
          key={issue.id}
          issue={issue}
          ctx={rowCtx}
          childrenIssues={showSubIssues ? [] : childrenByParent.get(issue.id)}
          childrenByParent={childrenByParent}
        />
      ))}
      {end.kind === "more" && (
        <ShowMoreButton
          data-slot="issues-show-more"
          data-page={page}
          count={end.count}
          disabled={end.loading}
          onClick={onEnd}
        />
      )}
      {end.kind === "retry" && (
        <Pressable
          type="button"
          data-slot="issues-show-more-retry"
          data-page={page}
          disabled={end.loading}
          onClick={onEnd}
          className="mt-0.5 w-fit rounded-md px-1.5 py-1 text-caption text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          Couldn't load more. Try again
        </Pressable>
      )}
    </>
  );

  return (
    <div ref={rootRef} data-slot="workspace-issues-tab" className={cn("flex flex-col gap-3 px-3 py-3", className)}>
      {/* Scope pills + tools */}
      <div className="flex items-center gap-1">
        <div className="no-scrollbar flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
          {(
            [
              { id: "all", label: "All" },
              ...(isBot ? [{ id: "assigned", label: "Assigned to me" }] : []),
              { id: "mentioned", label: "Mentioned" },
            ] as { id: Scope; label: string }[]
          ).map((pill) => {
            const active = scope === pill.id;
            return (
              <Pressable
                key={pill.id}
                type="button"
                aria-pressed={active}
                onClick={() => setScope(pill.id)}
                className={cn(
                  CHIP,
                  active
                    ? "bg-secondary text-foreground shadow-[inset_0_0_0_0.5px_var(--border-2)]"
                    : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                )}
              >
                <span>{pill.label}</span>
                {/* No zero counts (captain panel rule); the count only appears once there is one. */}
                {pill.id === "assigned" && assignedCount > 0 && (
                  <span className="min-w-[1ch] text-muted-foreground-2 tabular-nums">
                    {assignedCount}
                  </span>
                )}
              </Pressable>
            );
          })}
        </div>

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

        <FilterPopover filters={filters} onChange={setFilters} labelOptions={labelOptions} />

        <Popover>
          <PopoverTrigger
            render={<PanelIconButton aria-label="Display options" title="Display options" />}
          >
            <SlidersHorizontal />
          </PopoverTrigger>
          <PopoverContent align="end" className="w-56 gap-2 p-2.5 flat-overlay">
            <span className="text-caption font-medium text-foreground">Display</span>
            <label className="flex cursor-pointer items-center justify-between gap-2 text-caption text-foreground/90">
              Group by status
              <Switch size="sm" checked={groupByStatus} onCheckedChange={setGroupByStatus} />
            </label>
            <label className="flex cursor-pointer items-center justify-between gap-2 text-caption text-foreground/90">
              Show sub-issues
              <Switch size="sm" checked={showSubIssues} onCheckedChange={setShowSubIssues} />
            </label>
          </PopoverContent>
        </Popover>
      </div>

      {searchOpen && (
        <div className="relative flex items-center">
          <Search className="pointer-events-none absolute left-2 size-3.5 text-muted-foreground-3" />
          <Input
            autoFocus
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                setSearch("");
                setSearchOpen(false);
              }
            }}
            placeholder="Search issues…"
            aria-label="Search issues"
            className="h-7 border-border-1 bg-card/60 py-0 pr-6 pl-7 text-caption placeholder:text-muted-foreground-3"
          />
          {search && (
            <Pressable
              type="button"
              aria-label="Clear search"
              onClick={() => setSearch("")}
              className="absolute right-1.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
            >
              <X className="size-3" />
            </Pressable>
          )}
        </div>
      )}

      {(groupByStatus ? grouped.isError : flat.isError) ? (
        <div data-slot="issues-load-error" className="flex items-center justify-between gap-2 px-1.5 py-2">
          <span className="text-caption text-muted-foreground-2">Couldn't load issues.</span>
          <Pressable
            type="button"
            onClick={groupByStatus ? grouped.refetch : flat.refetch}
            className="rounded-md px-1.5 py-1 text-caption text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
          >
            Try again
          </Pressable>
        </div>
      ) : loading ? (
        <div className="flex flex-col gap-2" aria-hidden="true">
          {[3, 2].map((n, gi) => (
            <div key={gi} className="flex flex-col gap-1">
              <div className={cn("flex h-8 items-center rounded-lg px-2.5", SECTION_BAR)}>
                <span className="h-3 w-20 animate-skeleton rounded-[3px] bg-muted" />
              </div>
              {Array.from({ length: n }, (_, i) => (
                <IssueListRowSkeleton key={i} />
              ))}
            </div>
          ))}
        </div>
      ) : total === 0 ? (
        <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-5 text-center">
          <p className="text-caption text-foreground/85">
            {narrowed
              ? "No matching issues"
              : scope === "assigned"
                ? "Nothing assigned to this captain"
                : scope === "mentioned"
                  ? "No issues mention this captain"
                  : "No issues here yet"}
          </p>
          <p className="mt-0.5 text-micro text-muted-foreground-2">
            {narrowed
              ? "Try a different filter or search term."
              : "Issues the captain and crew file show up here."}
          </p>
        </div>
      ) : groupByStatus ? (
        <div className="flex flex-col gap-2">
          {groups.map((group) => {
            const open = !collapsed.has(group.status);
            return (
              <section key={group.status} data-status={group.status} className="flex flex-col gap-0.5">
                <SectionHeader
                  data-section={group.status}
                  icon={<IssueStatusIcon status={group.status} size={13} />}
                  label={ISSUE_STATUS_LABEL[group.status]}
                  count={group.count}
                  open={open}
                  onToggle={() => toggleGroup(group.status)}
                />
                <CollapsibleGroup open={open}>
                  <div className="flex flex-col pt-0.5">
                    {renderRows(
                      group.issues,
                      group.status,
                      listEndRow({
                        nextCursor: group.nextCursor,
                        total: group.count,
                        shown: group.issues.length,
                        pageSize: ISSUES_TAB_PAGE_SIZE,
                        // Show more waits while the windows refetch (one generation at a time).
                        loading: grouped.isLoadingMore(group.status) || grouped.refreshing,
                        failed: grouped.isMoreFailed(group.status),
                      }),
                      () => grouped.showMore(group.status),
                    )}
                  </div>
                </CollapsibleGroup>
              </section>
            );
          })}
        </div>
      ) : (
        <div className="flex flex-col">
          {renderRows(
            flatIssues,
            FLAT_PAGE,
            listEndRow({
              nextCursor: flat.data?.nextCursor,
              total,
              shown: flatIssues.length,
              pageSize: ISSUES_TAB_PAGE_SIZE,
              loading: flat.loadingMore || flat.refreshing,
              failed: flat.moreFailed,
            }),
            flat.showMore,
          )}
        </div>
      )}
    </div>
  );
}
