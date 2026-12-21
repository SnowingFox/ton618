import * as React from "react";
import { Search, SlidersHorizontal, X } from "lucide-react";
import {
  useAllIssues,
  useCaptainCrew,
  useCaptains,
  type Issue,
  type IssuePriority,
  type IssueStatus,
  type ListIssuesParams,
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
import { nextShowMoreLimit, showMoreWindow } from "../common/show-more-paging";
import { AppLink } from "../navigation";
import { useDebouncedValue } from "../projects/combobox";
import {
  ISSUE_STATUS_LABEL,
  ISSUE_STATUS_ORDER,
  groupIssues,
  isIssueAssignedToBot,
  isStatusCollapsedByDefault,
  issueGroupStatus,
  normalizeIssuePriority,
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
import { readIssuesTabView, type IssuesTabViewState } from "./issues-tab-view-cache";
import { useIssuesTabViewMemory } from "./use-issues-tab-view-memory";

export interface IssuesTabProps {
  threadId: string;
  thread?: Thread;
  isBot: boolean;
  /** Opens an issue as its own panel tab. */
  onOpenIssue: (issue: Issue) => void;
  onNavigateThread?: (threadId: string) => void;
  className?: string;
}

type Scope = "all" | "assigned" | "mentioned";

/**
 * Issue list params: bots are scoped to their own issues, never the project's. No row limit: the
 * Issues tab reads every page (TON-338), so counts, paging and search cover all of them.
 */
export function issueListParamsFor(
  threadId: string,
  thread: Thread | undefined,
  isBot: boolean,
): Omit<ListIssuesParams, "limit"> {
  if (isBot) return { captainId: threadId };
  if (thread?.projectId) return { projectId: thread.projectId };
  return { threadId };
}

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

  const baseParams = React.useMemo(
    () => issueListParamsFor(threadId, thread, isBot),
    [threadId, thread, isBot],
  );
  const issuesQuery = useAllIssues(baseParams);
  const mentionsQuery = useAllIssues({ mentions: threadId }, { enabled: scope === "mentioned" });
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

  // Past the client cap a search runs on the server, so it still covers every issue (L2).
  const truncated = Boolean(issuesQuery.data?.truncated);
  const serverSearch = useDebouncedValue(truncated ? search.trim() : "", 250);
  const searchQuery = useAllIssues({ ...baseParams, q: serverSearch }, { enabled: Boolean(serverSearch) });
  const allIssues = issuesQuery.data?.issues ?? [];
  const assignedCount = React.useMemo(
    () => (isBot ? allIssues.filter((i) => isIssueAssignedToBot(i, threadId)).length : 0),
    [allIssues, isBot, threadId],
  );

  const scopedIssues: Issue[] = React.useMemo(() => {
    if (scope === "mentioned") return mentionsQuery.data?.issues ?? [];
    const pool = serverSearch && searchQuery.data ? searchQuery.data.issues : allIssues;
    if (scope === "assigned") return pool.filter((i) => isIssueAssignedToBot(i, threadId));
    return pool;
  }, [scope, mentionsQuery.data, allIssues, serverSearch, searchQuery.data, threadId]);

  const labelOptions = React.useMemo(() => {
    const set = new Set<string>();
    for (const i of allIssues) for (const l of i.labels ?? []) set.add(l);
    return [...set].sort((a, b) => a.localeCompare(b));
  }, [allIssues]);

  const { visible, childrenByParent } = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    const matches = (i: Issue): boolean => {
      if (q) {
        const hay = `${i.code} ${i.title} ${(i.labels ?? []).join(" ")} ${i.activeAsk?.question ?? ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      if (filters.statuses.size > 0 && !filters.statuses.has(issueGroupStatus(i))) return false;
      if (filters.priorities.size > 0 && !filters.priorities.has(normalizeIssuePriority(i.priority)))
        return false;
      if (filters.labels.size > 0 && !(i.labels ?? []).some((l) => filters.labels.has(l)))
        return false;
      return true;
    };
    const tree = splitIssueTree(scopedIssues);
    const base = showSubIssues ? scopedIssues : tree.roots;
    return { visible: base.filter(matches), childrenByParent: tree.childrenByParent };
  }, [scopedIssues, search, filters, showSubIssues]);

  const groups = React.useMemo(() => groupIssues(visible), [visible]);

  // Paging restarts from the first page whenever the list itself changes shape (scope, search,
  // filters, display options); "Show more" only grows the group it belongs to.
  const pagingKey = JSON.stringify([
    threadId,
    scope,
    search.trim().toLowerCase(),
    [...filters.statuses],
    [...filters.priorities],
    [...filters.labels],
    showSubIssues,
    groupByStatus,
  ]);
  const [paging, setPaging] = React.useState<{ key: string; limits: Partial<Record<PageKey, number>> }>(
    () => ({
      key: pagingKey,
      limits: restored?.pagingKey === pagingKey ? (restored.limits as Partial<Record<PageKey, number>>) : {},
    }),
  );
  const limits = paging.key === pagingKey ? paging.limits : {};
  const showMore = (page: PageKey, total: number) =>
    setPaging({
      key: pagingKey,
      limits: { ...limits, [page]: nextShowMoreLimit(limits[page], total, ISSUES_TAB_PAGE_SIZE) },
    });

  const rowCtx: IssueRowContext = React.useMemo(
    () => ({ bot, botsById, crew: crewLookup, onOpenIssue, readOnly: true }),
    [bot, botsById, crewLookup, onOpenIssue],
  );

  const loading =
    issuesQuery.isLoading ||
    (scope === "mentioned" && mentionsQuery.isLoading) ||
    (Boolean(serverSearch) && searchQuery.isLoading);

  const rootRef = useIssuesTabViewMemory(
    threadId,
    {
      pagingKey,
      limits: limits as Record<string, number>,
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

  const renderRows = (list: readonly Issue[], page: PageKey) => {
    const shown = showMoreWindow(list, limits[page], ISSUES_TAB_PAGE_SIZE);
    return (
      <>
        {shown.visible.map((issue) => (
          <IssueListRow
            key={issue.id}
            issue={issue}
            ctx={rowCtx}
            childrenIssues={showSubIssues ? [] : childrenByParent.get(issue.id)}
            childrenByParent={childrenByParent}
          />
        ))}
        {shown.nextCount > 0 && (
          <ShowMoreButton
            data-slot="issues-show-more"
            data-page={page}
            count={shown.nextCount}
            onClick={() => showMore(page, list.length)}
          />
        )}
      </>
    );
  };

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
                {pill.id === "assigned" && !issuesQuery.isLoading && assignedCount > 0 && (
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

      {truncated && !serverSearch && (
        <p data-slot="issues-truncated" className="px-1.5 text-micro text-muted-foreground-2">
          Showing the newest {allIssues.length.toLocaleString()} issues. Search reaches all of them, or open{" "}
          <AppLink to="/issues" className="underline underline-offset-2 hover:text-foreground">
            Issues
          </AppLink>
          .
        </p>
      )}

      {loading ? (
        <div className="flex flex-col gap-2" aria-hidden="true">
          {[3, 2].map((n, gi) => (
            <div key={gi} className="flex flex-col gap-1">
              <div className="flex h-8 items-center rounded-lg bg-transparent px-2.5">
                <span className="h-3 w-20 animate-skeleton rounded-[3px] bg-muted" />
              </div>
              {Array.from({ length: n }, (_, i) => (
                <IssueListRowSkeleton key={i} />
              ))}
            </div>
          ))}
        </div>
      ) : visible.length === 0 ? (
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
                  count={group.issues.length}
                  open={open}
                  onToggle={() => toggleGroup(group.status)}
                />
                <CollapsibleGroup open={open}>
                  <div className="flex flex-col pt-0.5">{renderRows(group.issues, group.status)}</div>
                </CollapsibleGroup>
              </section>
            );
          })}
        </div>
      ) : (
        <div className="flex flex-col">{renderRows(visible, FLAT_PAGE)}</div>
      )}
    </div>
  );
}
