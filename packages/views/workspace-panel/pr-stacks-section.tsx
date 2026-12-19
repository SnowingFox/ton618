import * as React from "react";
import {
  ChevronDown,
  ChevronRight,
  GitMerge,
  GitPullRequest,
  GitPullRequestClosed,
  GitPullRequestDraft,
  RotateCw,
  Search,
  X,
} from "lucide-react";
import {
  useFleetSummary,
  usePlatform,
  useThreads,
  type FleetThreadStatus,
  type PullRequestInfo,
  type PullRequestState,
  type Thread,
} from "@ton618/core";
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { ThreadEntityChip } from "../entities";
import { PanelIconButton } from "./issue-primitives";
import {
  PULL_REQUEST_STATUS_GROUPS,
  countPullRequestsByStatus,
  effectivePullRequestState,
  formatStackLayerChip,
  groupPullRequestsByStatus,
  type PullRequestSort,
  type PullRequestStatusGroupId,
} from "./pr-stacks-model";

export interface PRStacksSectionProps {
  pullRequests: readonly PullRequestInfo[] | undefined;
  isLoading?: boolean;
  error?: Error | null;
  onRetry?: () => void;
  collapsible?: boolean;
  defaultOpen?: boolean;
  defaultLimit?: number;
  emptyMessage?: string;
  /** "status" (default): open/draft first; "recent": most recently updated first. */
  sort?: PullRequestSort;
  /** Hide the built-in header (the caller renders its own). */
  hideHeader?: boolean;
  /** Placeholder rows while loading; match the usual number of rows (default 3). */
  skeletonCount?: number;
  /** Status chips (All / Open / Merged / Closed) and search above the list. */
  showFilters?: boolean;
  className?: string;
}

function prStateIconMeta(state: PullRequestState): {
  label: string;
  iconClass: string;
  Icon: React.ComponentType<{ className?: string }>;
} {
  switch (state) {
    case "merged":
      return {
        label: "Merged",
        iconClass: "text-purple-600 dark:text-purple-400",
        Icon: GitMerge,
      };
    case "draft":
      return {
        label: "Draft",
        iconClass: "text-muted-foreground-2",
        Icon: GitPullRequestDraft,
      };
    case "closed":
      return {
        label: "Closed",
        iconClass: "text-destructive",
        Icon: GitPullRequestClosed,
      };
    case "open":
    default:
      return {
        label: "Open",
        iconClass: "text-success",
        Icon: GitPullRequest,
      };
  }
}

function checksDotMeta(state: string | undefined): {
  label: string;
  dotClass: string;
} | null {
  if (!state || state === "none") return null;
  switch (state.toLowerCase()) {
    case "passing":
    case "success":
      return { label: "Checks passing", dotClass: "bg-success" };
    case "failing":
    case "failure":
    case "error":
      return { label: "Checks failing", dotClass: "bg-destructive" };
    case "pending":
    case "in_progress":
    case "queued":
      return {
        label: "Checks pending",
        dotClass: "bg-warning-fg animate-pulse",
      };
    default:
      return null;
  }
}

/** Stack position chip (`2/3`) when the PR is one layer of a stack, else undefined. */
function stackChip(pr: PullRequestInfo): string | undefined {
  if (!pr.stackId || !pr.stackSize || pr.stackSize <= 1) return undefined;
  return formatStackLayerChip(pr, (pr.stackPosition ?? 1) - 1, pr.stackSize);
}

function PRLinkedThreadChip({ threadId }: { threadId: string }): React.JSX.Element {
  const fleet = useFleetSummary({ staleTime: 10_000 });
  const threads = useThreads({ archived: false, limit: 200 }, { staleTime: 30_000 });
  const resolved: Thread | FleetThreadStatus | undefined = React.useMemo(() => {
    const fromThreads = (threads.data ?? []).find((t) => t.id === threadId);
    if (fromThreads) return fromThreads;
    return (fleet.data?.threads ?? []).find((t) => t.threadId === threadId);
  }, [threads.data, fleet.data?.threads, threadId]);
  if (!resolved && (threads.isLoading || fleet.isLoading)) {
    return <Skeleton className="h-3.5 w-20 shrink-0 rounded-sm" aria-hidden="true" />;
  }
  return (
    <ThreadEntityChip
      variant="reference"
      thread={resolved ?? { id: threadId }}
      className="max-w-[140px] px-1 py-px text-caption text-muted-foreground-2 hover:text-foreground"
    />
  );
}

function PRRow({ pr }: { pr: PullRequestInfo }): React.JSX.Element {
  const platform = usePlatform();
  const state = effectivePullRequestState(pr);
  const { Icon, iconClass, label: stateLabel } = prStateIconMeta(state);
  const checks = checksDotMeta(pr.checksState);
  const hasDiffStats = (pr.additions ?? 0) > 0 || (pr.deletions ?? 0) > 0;
  const issueCodes = pr.matchedIssueCodes ?? [];
  const linkedThreadIds = (pr.matchedThreadIds ?? []).filter(Boolean);
  const layer = stackChip(pr);
  const age = formatRelativeTime(pr.updatedAt);

  const handleOpen = (e: React.MouseEvent) => {
    e.preventDefault();
    void platform.openExternal(pr.url);
  };

  const prTitle = pr.headBranch
    ? `${pr.baseBranch ? `${pr.baseBranch} ← ` : ""}${pr.headBranch}`
    : undefined;

  if (linkedThreadIds.length > 0) {
    return (
      <div
        title={prTitle}
        data-slot="pr-stack-row"
        data-pr-state={state}
        className="group/pr flex min-w-0 items-start gap-2.5 rounded-md px-2 py-1.5 text-left transition-colors hover:bg-secondary/60"
      >
        <Tooltip>
          <TooltipTrigger render={<span className="mt-px flex h-[18px] shrink-0 items-center" />}>
            <Icon className={cn("size-3.5 shrink-0", iconClass)} aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent side="left">{stateLabel}</TooltipContent>
        </Tooltip>

        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <a
            href={pr.url}
            target="_blank"
            rel="noreferrer"
            onClick={handleOpen}
            className="flex min-w-0 items-center gap-2 no-underline outline-none focus-visible:underline"
          >
            <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground/90 group-hover/pr:text-foreground">
              {pr.title || `Pull request #${pr.number}`}
            </span>
            {age && (
              <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">{age}</span>
            )}
          </a>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2 tabular-nums">
            <a
              href={pr.url}
              target="_blank"
              rel="noreferrer"
              onClick={handleOpen}
              className="shrink-0 text-muted-foreground-3 no-underline hover:underline"
            >
              #{pr.number}
            </a>
            {hasDiffStats && (
              <span className="shrink-0">
                <span className="text-diff-add">+{pr.additions ?? 0}</span>{" "}
                <span className="text-diff-del">−{pr.deletions ?? 0}</span>
              </span>
            )}
            {layer && (
              <span className="shrink-0 rounded-[4px] bg-secondary px-1 text-[10.5px] leading-4 font-medium text-muted-foreground-1">
                {layer}
              </span>
            )}
            {issueCodes.length > 0 && (
              <span className="min-w-0 truncate text-muted-foreground-1">{issueCodes.join(", ")}</span>
            )}
            <PRLinkedThreadChip threadId={linkedThreadIds[0]!} />
            {linkedThreadIds.length > 1 && (
              <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                +{linkedThreadIds.length - 1}
              </span>
            )}
            {checks && (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <span
                      aria-label={checks.label}
                      className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
                    />
                  }
                />
                <TooltipContent side="left">{checks.label}</TooltipContent>
              </Tooltip>
            )}
          </span>
        </span>
      </div>
    );
  }

  return (
    <a
      href={pr.url}
      target="_blank"
      rel="noreferrer"
      onClick={handleOpen}
      title={prTitle}
      data-slot="pr-stack-row"
      data-pr-state={state}
      className="group/pr flex min-w-0 items-start gap-2.5 rounded-md px-2 py-1.5 text-left outline-none transition-colors hover:bg-secondary/60 focus-visible:bg-secondary/60"
    >
      <Tooltip>
        <TooltipTrigger render={<span className="mt-px flex h-[18px] shrink-0 items-center" />}>
          <Icon className={cn("size-3.5 shrink-0", iconClass)} aria-hidden="true" />
        </TooltipTrigger>
        <TooltipContent side="left">{stateLabel}</TooltipContent>
      </Tooltip>

      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-2">
          <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground/90 group-hover/pr:text-foreground">
            {pr.title || `Pull request #${pr.number}`}
          </span>
          {age && (
            <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">{age}</span>
          )}
        </span>
        <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2 tabular-nums">
          <span className="shrink-0 text-muted-foreground-3">#{pr.number}</span>
          {hasDiffStats && (
            <span className="shrink-0">
              <span className="text-diff-add">+{pr.additions ?? 0}</span>{" "}
              <span className="text-diff-del">−{pr.deletions ?? 0}</span>
            </span>
          )}
          {layer && (
            <span className="shrink-0 rounded-[4px] bg-secondary px-1 text-[10.5px] leading-4 font-medium text-muted-foreground-1">
              {layer}
            </span>
          )}
          {issueCodes.length > 0 && (
            <span className="min-w-0 truncate text-muted-foreground-1">{issueCodes.join(", ")}</span>
          )}
          {checks && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <span
                    aria-label={checks.label}
                    className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
                  />
                }
              />
              <TooltipContent side="left">{checks.label}</TooltipContent>
            </Tooltip>
          )}
        </span>
      </span>
    </a>
  );
}

export function PRStacksSectionSkeleton({
  count = 3,
}: {
  count?: number;
} = {}): React.JSX.Element {
  return (
    <div className="flex flex-col gap-0.5" aria-hidden="true">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="flex items-start gap-2.5 px-2 py-1.5">
          <Skeleton className="mt-0.5 size-3.5 shrink-0 rounded-full" />
          <div className="flex min-w-0 flex-1 flex-col gap-1.5 py-0.5">
            <div className="flex items-center justify-between gap-2">
              <Skeleton className="h-3.5 w-48 rounded-[3px]" />
              <Skeleton className="h-3 w-5 rounded-[3px]" />
            </div>
            <Skeleton className="h-3 w-28 rounded-[3px]" />
          </div>
        </div>
      ))}
    </div>
  );
}

/** Rows without status sub-headers (embedded under a parent section header). */
function FlatList({
  pullRequests,
  limit,
}: {
  pullRequests: readonly PullRequestInfo[];
  limit: number;
}): React.JSX.Element {
  const [showAll, setShowAll] = React.useState(false);
  const visible = showAll ? pullRequests : pullRequests.slice(0, limit);
  const hidden = pullRequests.length - visible.length;
  return (
    <div className="flex flex-col">
      {visible.map((pr) => (
        <PRRow key={`${pr.fullRepo ?? pr.repo ?? ""}#${pr.number}`} pr={pr} />
      ))}
      {(hidden > 0 || (showAll && pullRequests.length > limit)) && (
        <button
          type="button"
          onClick={() => setShowAll((v) => !v)}
          className="ml-6 inline-flex h-7 w-fit cursor-pointer items-center rounded-md px-2 text-caption text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
        >
          {showAll ? "Show less" : `Show ${hidden} more`}
        </button>
      )}
    </div>
  );
}

const STATUS_CHIP =
  "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] px-2.5 text-caption font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/25";

/** Collapsible status group (Open / Merged / Closed) with its own "Show N more". */
function StatusGroup({
  label,
  pullRequests,
  limit,
}: {
  label: string;
  pullRequests: readonly PullRequestInfo[];
  limit: number;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(true);
  const [showAll, setShowAll] = React.useState(false);
  const visible = showAll ? pullRequests : pullRequests.slice(0, limit);
  const hidden = pullRequests.length - visible.length;
  return (
    <section data-slot="pr-status-group" className="flex flex-col gap-0.5">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex h-8 w-full cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/65 px-2.5 text-left text-label font-medium text-foreground outline-none transition-colors hover:bg-secondary/90 focus-visible:ring-2 focus-visible:ring-ring/25"
      >
        <span>{label}</span>
        <span className="text-caption text-muted-foreground-2 tabular-nums">{pullRequests.length}</span>
        <ChevronDown
          aria-hidden="true"
          className={cn(
            "size-3.5 shrink-0 text-muted-foreground-2 transition-transform duration-150",
            !open && "-rotate-90",
          )}
        />
      </button>
      {open && (
        <div className="flex flex-col">
          {visible.map((pr) => (
            <PRRow key={`${pr.fullRepo ?? pr.repo ?? ""}#${pr.number}`} pr={pr} />
          ))}
          {(hidden > 0 || (showAll && pullRequests.length > limit)) && (
            <button
              type="button"
              onClick={() => setShowAll((v) => !v)}
              className="ml-6 inline-flex h-7 w-fit cursor-pointer items-center rounded-md px-2 text-caption text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
            >
              {showAll ? "Show less" : `Show ${hidden} more`}
            </button>
          )}
        </div>
      )}
    </section>
  );
}

export function PRStacksSection({
  pullRequests,
  isLoading = false,
  error,
  onRetry,
  collapsible = true,
  defaultOpen = true,
  defaultLimit = 8,
  emptyMessage = "No pull requests linked yet.",
  sort = "status",
  hideHeader = false,
  skeletonCount,
  showFilters = false,
  className,
}: PRStacksSectionProps): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen);
  const [filter, setFilter] = React.useState<PullRequestStatusGroupId | "all">("all");
  const [searchOpen, setSearchOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");

  const counts = React.useMemo(
    () => countPullRequestsByStatus(pullRequests ?? []),
    [pullRequests],
  );
  const sections = React.useMemo(
    () => groupPullRequestsByStatus(pullRequests ?? [], { filter, query }),
    [pullRequests, filter, query],
  );
  const totalCount = counts.all;
  const openCount = counts.open;

  const chips = showFilters && totalCount > 0 && (
    <div className="flex items-center gap-1.5">
      <div className="no-scrollbar flex min-w-0 flex-1 items-center gap-1.5 overflow-x-auto">
        {(
          [{ id: "all", label: "All" }, ...PULL_REQUEST_STATUS_GROUPS] as {
            id: PullRequestStatusGroupId | "all";
            label: string;
          }[]
        )
          .filter((chip) => chip.id === "all" || counts[chip.id] > 0)
          .map((chip) => {
            const active = filter === chip.id;
            return (
              <button
                key={chip.id}
                type="button"
                aria-pressed={active}
                onClick={() => setFilter(chip.id)}
                className={cn(
                  STATUS_CHIP,
                  active
                    ? "border-border-2 bg-secondary text-foreground"
                    : "border-border-1 text-muted-foreground-1 hover:bg-secondary/50 hover:text-foreground",
                )}
              >
                <span>{chip.label}</span>
                <span className="text-muted-foreground-2 tabular-nums">{counts[chip.id]}</span>
              </button>
            );
          })}
      </div>
      <PanelIconButton
        aria-label="Search pull requests"
        title="Search"
        active={searchOpen || Boolean(query)}
        onClick={() => {
          setSearchOpen((v) => !v);
          if (searchOpen) setQuery("");
        }}
      >
        <Search />
      </PanelIconButton>
    </div>
  );

  const search = showFilters && searchOpen && (
    <div className="relative flex items-center">
      <Search className="pointer-events-none absolute left-2 size-3.5 text-muted-foreground-3" />
      <input
        autoFocus
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            setQuery("");
            setSearchOpen(false);
          }
        }}
        placeholder="Search pull requests…"
        aria-label="Search pull requests"
        className="h-7 w-full rounded-md border-[0.5px] border-border-1 bg-card/60 pr-6 pl-7 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
      />
      {query && (
        <button
          type="button"
          aria-label="Clear search"
          onClick={() => setQuery("")}
          className="absolute right-1.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
        >
          <X className="size-3" />
        </button>
      )}
    </div>
  );

  const body = (
    <div className="flex flex-col gap-2">
      {chips}
      {search}
      {isLoading ? (
        <PRStacksSectionSkeleton count={skeletonCount} />
      ) : error && totalCount === 0 ? (
        <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-2.5">
          <p className="text-micro text-muted-foreground-2">
            Couldn&apos;t load pull requests.
          </p>
          {onRetry && (
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={onRetry}
              className="self-start"
            >
              <RotateCw className="size-3" />
              Retry
            </Button>
          )}
        </div>
      ) : totalCount === 0 ? (
        <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-3 text-center text-micro text-muted-foreground-2">
          {emptyMessage}
        </div>
      ) : sections.length === 0 ? (
        <p className="px-2 py-2 text-caption text-muted-foreground-3">No pull requests match.</p>
      ) : showFilters ? (
        sections.map((section) => (
          <StatusGroup
            key={section.id}
            label={section.label}
            pullRequests={section.pullRequests}
            limit={defaultLimit}
          />
        ))
      ) : (
        <FlatList
          pullRequests={
            sort === "recent"
              ? sections
                  .flatMap((section) => section.pullRequests)
                  .sort((a, b) => (Date.parse(b.updatedAt ?? "") || 0) - (Date.parse(a.updatedAt ?? "") || 0))
              : sections.flatMap((section) => section.pullRequests)
          }
          limit={defaultLimit}
        />
      )}
    </div>
  );

  if (hideHeader) {
    return (
      <section data-slot="pr-stacks-section" className={cn("flex flex-col", className)}>
        {body}
      </section>
    );
  }

  if (!collapsible) {
    return (
      <section data-slot="pr-stacks-section" className={cn("flex flex-col gap-2", className)}>
        <div className="flex items-center justify-between gap-2">
          <span className="flex items-center gap-1.5 text-micro font-medium text-muted-foreground-1">
            <span>Pull requests</span>
            {isLoading ? (
              <Skeleton className="h-3.5 w-6 rounded-[4px]" />
            ) : (
              <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
                {totalCount}
              </span>
            )}
          </span>
          {!isLoading && openCount > 0 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              {openCount} open
            </span>
          )}
        </div>
        {body}
      </section>
    );
  }

  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      data-slot="pr-stacks-section"
      className={cn("flex flex-col gap-1.5", className)}
    >
      <div className="flex items-center justify-between gap-2">
        <CollapsibleTrigger
          render={
            <button
              type="button"
              className="group/prhead inline-flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-md py-0.5 text-left text-micro font-medium text-muted-foreground-1 outline-none transition-colors hover:text-foreground"
            />
          }
        >
          <ChevronRight
            className={cn(
              "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150",
              open && "rotate-90",
            )}
          />
          <span>Pull requests</span>
          {isLoading ? (
            <Skeleton className="h-3.5 w-6 rounded-[4px]" />
          ) : (
            <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
              {totalCount}
            </span>
          )}
        </CollapsibleTrigger>
        {!isLoading && openCount > 0 && (
          <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
            {openCount} open
          </span>
        )}
      </div>
      <CollapsibleContent>{body}</CollapsibleContent>
    </Collapsible>
  );
}
