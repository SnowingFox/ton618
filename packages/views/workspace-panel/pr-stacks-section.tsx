import * as React from "react";
import {
  ChevronDown,
  ChevronRight,
  ExternalLink,
  GitMerge,
  GitPullRequest,
  GitPullRequestClosed,
  GitPullRequestDraft,
  Layers,
  RotateCw,
} from "lucide-react";
import {
  usePlatform,
  type PullRequestInfo,
  type PullRequestState,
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
import { formatPRLabel } from "../git/pr-refs";
import {
  effectivePullRequestState,
  formatStackLayerChip,
  groupPullRequestsWithStacks,
  type PullRequestSort,
  type PullRequestStackGroup,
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
  /** Placeholder cards while loading; match the usual number of rows (default 3). */
  skeletonCount?: number;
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

function PRRow({
  pr,
  layerChip,
  stacked = false,
  isFirstInStack = false,
  isLastInStack = false,
}: {
  pr: PullRequestInfo;
  layerChip?: string;
  stacked?: boolean;
  isFirstInStack?: boolean;
  isLastInStack?: boolean;
}): React.JSX.Element {
  const platform = usePlatform();
  const state = effectivePullRequestState(pr);
  const { Icon, iconClass, label: stateLabel } = prStateIconMeta(state);
  const checks = checksDotMeta(pr.checksState);
  const prLabel = formatPRLabel(pr, false);
  const hasDiffStats = (pr.additions ?? 0) > 0 || (pr.deletions ?? 0) > 0;

  const handleOpen = (e: React.MouseEvent) => {
    e.preventDefault();
    void platform.openExternal(pr.url);
  };

  return (
    <a
      href={pr.url}
      target="_blank"
      rel="noreferrer"
      onClick={handleOpen}
      data-slot="pr-stack-row"
      data-pr-state={state}
      className={cn(
        "group/pr relative flex min-w-0 items-start gap-2 rounded-md px-2 py-1.5 text-left outline-none transition-colors hover:bg-secondary/75 focus-visible:bg-secondary/75",
        stacked && "rounded-none first:rounded-t-md last:rounded-b-md",
      )}
    >
      {stacked && (
        <span
          aria-hidden="true"
          className="relative flex w-3 shrink-0 self-stretch justify-center"
        >
          {!isFirstInStack && (
            <span className="absolute top-0 bottom-1/2 w-px bg-border-2" />
          )}
          {!isLastInStack && (
            <span className="absolute top-1/2 bottom-0 w-px bg-border-2" />
          )}
          <span
            className={cn(
              "relative z-10 mt-[5px] size-1.5 rounded-full ring-2 ring-card",
              state === "open"
                ? "bg-success"
                : state === "merged"
                  ? "bg-purple-600 dark:bg-purple-400"
                  : state === "closed"
                    ? "bg-destructive"
                    : "bg-muted-foreground-2",
            )}
          />
        </span>
      )}

      <Tooltip>
        <TooltipTrigger
          render={
            <span className="mt-[2px] flex shrink-0 items-center justify-center" />
          }
        >
          <Icon className={cn("size-3.5 shrink-0", iconClass)} aria-hidden="true" />
        </TooltipTrigger>
        <TooltipContent side="left">{stateLabel}</TooltipContent>
      </Tooltip>

      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-1.5">
          {layerChip && (
            <span className="shrink-0 rounded-[4px] border-[0.5px] border-border-2 bg-secondary px-1 font-mono text-[10px] leading-[15px] font-medium text-muted-foreground-1 tabular-nums">
              {layerChip}
            </span>
          )}
          <span className="shrink-0 font-mono text-micro text-muted-foreground-2 tabular-nums">
            {prLabel}
          </span>
          <span className="min-w-0 flex-1 truncate text-caption font-medium text-foreground/90 group-hover/pr:text-foreground">
            {pr.title || `Pull request #${pr.number}`}
          </span>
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
          <ExternalLink
            aria-hidden="true"
            className="size-3 shrink-0 text-muted-foreground-3 opacity-0 transition-opacity group-hover/pr:opacity-100"
          />
        </span>

        {(pr.headBranch || hasDiffStats) && (
          <span className="flex min-w-0 items-center gap-2 text-[11px] leading-4 text-muted-foreground-3">
            {pr.headBranch && (
              <span className="min-w-0 truncate font-mono">
                {pr.baseBranch ? `${pr.baseBranch} ← ${pr.headBranch}` : pr.headBranch}
              </span>
            )}
            {hasDiffStats && (
              <span className="ml-auto shrink-0 font-mono tabular-nums">
                <span className="text-diff-add">+{pr.additions ?? 0}</span>{" "}
                <span className="text-diff-del">−{pr.deletions ?? 0}</span>
              </span>
            )}
          </span>
        )}
      </span>
    </a>
  );
}

function StackGroupCard({
  group,
}: {
  group: PullRequestStackGroup;
}): React.JSX.Element {
  return (
    <div
      data-slot="pr-stack-group"
      className="flex flex-col overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/65"
    >
      <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 bg-secondary/40 px-2.5 py-1 text-[10.5px] font-medium text-muted-foreground-2">
        <Layers className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
        <span className="truncate">
          Stack · <span className="tabular-nums">{group.layers.length}</span> PRs
        </span>
        {group.repo && (
          <span className="ml-auto truncate font-mono text-muted-foreground-3">
            {group.repo}
          </span>
        )}
      </div>
      <div className="flex flex-col divide-y-[0.5px] divide-border-1/70">
        {group.layers.map((pr, idx) => (
          <PRRow
            key={`${pr.fullRepo ?? pr.repo ?? ""}#${pr.number}`}
            pr={pr}
            layerChip={formatStackLayerChip(pr, idx, group.layers.length)}
            stacked
            isFirstInStack={idx === 0}
            isLastInStack={idx === group.layers.length - 1}
          />
        ))}
      </div>
    </div>
  );
}

export function PRStacksSectionSkeleton({
  count = 3,
}: {
  count?: number;
} = {}): React.JSX.Element {
  return (
    <div className="flex flex-col gap-1.5" aria-hidden="true">
      {Array.from({ length: count }, (_, i) => (
        <div
          key={i}
          className="flex items-start gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/50 px-2.5 py-2"
        >
          <Skeleton className="mt-0.5 size-3.5 shrink-0 rounded-full" />
          <div className="flex min-w-0 flex-1 flex-col gap-1.5">
            <div className="flex items-center gap-1.5">
              <Skeleton className="h-3 w-14 rounded-[3px]" />
              <Skeleton className="h-3 w-36 rounded-[3px]" />
            </div>
            <div className="flex items-center justify-between gap-2">
              <Skeleton className="h-2.5 w-28 rounded-[3px]" />
              <Skeleton className="h-2.5 w-12 rounded-[3px]" />
            </div>
          </div>
        </div>
      ))}
    </div>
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
  className,
}: PRStacksSectionProps): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen);
  const [showAll, setShowAll] = React.useState(false);

  const entries = React.useMemo(
    () => groupPullRequestsWithStacks(pullRequests ?? [], sort),
    [pullRequests, sort],
  );
  const totalCount = pullRequests?.length ?? 0;
  const openCount = React.useMemo(
    () =>
      (pullRequests ?? []).filter((pr) => {
        const st = effectivePullRequestState(pr);
        return st === "open" || st === "draft";
      }).length,
    [pullRequests],
  );

  const visibleEntries = showAll ? entries : entries.slice(0, defaultLimit);
  const hiddenCount = Math.max(0, entries.length - visibleEntries.length);

  const body = (
    <div className="flex flex-col gap-1.5">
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
      ) : entries.length === 0 ? (
        <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-3 text-center text-micro text-muted-foreground-2">
          {emptyMessage}
        </div>
      ) : (
        <>
          {visibleEntries.map((entry) =>
            entry.kind === "stack" ? (
              <StackGroupCard key={`stack:${entry.stackId}`} group={entry} />
            ) : (
              <div
                key={`pr:${entry.pr.fullRepo ?? entry.pr.repo ?? ""}#${entry.pr.number}`}
                className="rounded-lg border-[0.5px] border-border-1 bg-card/55"
              >
                <PRRow pr={entry.pr} />
              </div>
            ),
          )}

          {(hiddenCount > 0 || (showAll && entries.length > defaultLimit)) && (
            <button
              type="button"
              onClick={() => setShowAll((prev) => !prev)}
              className="inline-flex h-6 w-fit cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground tabular-nums"
            >
              <ChevronDown
                className={cn(
                  "size-3 transition-transform duration-150",
                  showAll && "rotate-180",
                )}
              />
              {showAll ? "Show less" : `Show ${hiddenCount} more`}
            </button>
          )}
        </>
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
