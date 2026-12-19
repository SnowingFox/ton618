import * as React from "react";
import { useCaptainCrewUsage, type Thread } from "@ton618/core";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
  ModelName,
} from "@ton618/ui";
import { formatTokens } from "../common/format";
import {
  handleMiddleAuxClick,
  handleModifiedLinkClick,
  useThreadNavigation,
} from "../entities";
import { useNavigation } from "../navigation";
import {
  formatCompactCost,
  formatModelDisplayName,
  usageTotalTokens,
  type ModelUsageBreakdown,
  type ThreadUsageTotals,
} from "./thread-metrics";

export interface SubagentUsageItem {
  id: string;
  title: string;
  totalTokens: number;
  costUsd?: number;
  model?: string;
  status?: string;
}

export interface ThreadUsagePopoverProps {
  thread?: Thread;
  /** Totals shown at the top: the thread's own usage, or the whole team for a captain. */
  usage: ThreadUsageTotals;
  /** A captain's own thread usage (the "This thread" row); defaults to `usage`. */
  ownUsage?: ThreadUsageTotals;
  /** Crew usage totals are still loading (captain); hold the slot with a skeleton. */
  usageLoading?: boolean;
  subagents?: readonly SubagentUsageItem[];
  className?: string;
}

type UsageTab = "breakdown" | "secondary";
type DistributionKey = "cached" | "input" | "cacheWrite" | "output";

interface MemberUsageRow {
  id: string;
  title: string;
  totalTokens: number;
  costUsd?: number;
  archived?: boolean;
  isCurrent?: boolean;
  navigable?: boolean;
  dotClass: string;
}

const ROW_ACCENTS = [
  "bg-emerald-500/80",
  "bg-sky-500/80",
  "bg-amber-500/80",
  "bg-violet-500/80",
  "bg-rose-500/75",
  "bg-teal-500/80",
] as const;

export function ThreadUsagePopover({
  thread,
  usage,
  ownUsage,
  usageLoading,
  subagents,
  className,
}: ThreadUsagePopoverProps): React.JSX.Element | null {
  const nav = useNavigation();
  const openThreadInPane = useThreadNavigation();
  const [open, setOpen] = React.useState(false);
  const [tab, setTab] = React.useState<UsageTab>("breakdown");
  const [hoveredSeg, setHoveredSeg] = React.useState<DistributionKey | null>(
    null,
  );

  const threadId = thread?.id;
  React.useEffect(() => {
    setOpen(false);
    setTab("breakdown");
    setHoveredSeg(null);
  }, [threadId]);

  const isCaptain = Boolean(thread?.isCaptain);
  // Archived crew threads count too: they ran work for this captain and their usage belongs
  // to its totals. The server returns each member's all-turn usage summary.
  const crewQuery = useCaptainCrewUsage(isCaptain ? thread?.id : undefined, {
    enabled: open && isCaptain,
  });

  const crew = React.useMemo(
    () => (crewQuery.data ?? []).filter((c) => c.id !== thread?.id),
    [crewQuery.data, thread?.id],
  );

  const hasSubagents = !isCaptain && Boolean(subagents && subagents.length > 0);
  const hasSecondaryTab = isCaptain || hasSubagents;
  const activeTab: UsageTab = hasSecondaryTab ? tab : "breakdown";

  const models = React.useMemo<readonly ModelUsageBreakdown[]>(() => {
    if (usage.byModel.length > 0) return usage.byModel;
    if (thread?.modelKey && (usage.totalTokens > 0 || usage.totalCostUsd > 0)) {
      return [
        {
          modelKey: thread.modelKey,
          routeId: thread.routeId || undefined,
          totalTokens: usage.totalTokens,
          costUsd: usage.totalCostUsd,
          turnCount: Math.max(usage.turnCount, 1),
        },
      ];
    }
    return [];
  }, [
    usage.byModel,
    usage.totalTokens,
    usage.totalCostUsd,
    usage.turnCount,
    thread?.modelKey,
    thread?.routeId,
  ]);

  const memberRows = React.useMemo<MemberUsageRow[]>(() => {
    if (isCaptain) {
      const sortedCrew = [...crew]
        .map((c) => ({
          id: c.id,
          title: c.title?.trim() || "Untitled thread",
          totalTokens: c.usageSummary?.totalTokens ?? usageTotalTokens(c.lastUsage),
          costUsd: c.usageSummary?.totalCostUsd ?? c.totalCostUsd ?? 0,
          archived: Boolean(c.archived),
        }))
        .sort(
          (a, b) =>
            b.totalTokens - a.totalTokens ||
            b.costUsd - a.costUsd ||
            a.title.localeCompare(b.title),
        );

      const own = ownUsage ?? usage;
      const rows: MemberUsageRow[] = [
        {
          id: thread?.id ?? "current",
          title: "This thread",
          totalTokens: own.totalTokens,
          costUsd: own.totalCostUsd,
          isCurrent: true,
          navigable: false,
          dotClass: "bg-foreground/75",
        },
      ];

      sortedCrew.forEach((c, idx) => {
        rows.push({
          id: c.id,
          title: c.title,
          totalTokens: c.totalTokens,
          costUsd: c.costUsd,
          archived: c.archived,
          isCurrent: false,
          navigable: true,
          dotClass: ROW_ACCENTS[idx % ROW_ACCENTS.length]!,
        });
      });

      return rows;
    }

    if (subagents && subagents.length > 0) {
      return [...subagents]
        .sort(
          (a, b) =>
            b.totalTokens - a.totalTokens ||
            (b.costUsd ?? 0) - (a.costUsd ?? 0) ||
            a.title.localeCompare(b.title),
        )
        .map((s, idx) => ({
          id: s.id,
          title: s.title?.trim() || "Subagent",
          totalTokens: s.totalTokens,
          costUsd: s.costUsd,
          isCurrent: false,
          navigable: false,
          dotClass: ROW_ACCENTS[idx % ROW_ACCENTS.length]!,
        }));
    }

    return [];
  }, [
    isCaptain,
    crew,
    subagents,
    thread?.id,
    usage,
    ownUsage,
  ]);

  const hasUsage = usage.totalTokens > 0 || usage.totalCostUsd > 0;
  // While the thread (or its usage) is loading, hold the chip's slot so the header actions
  // don't shift when the numbers arrive (CLAUDE.md: no layout shift on load). A loaded
  // thread with no usage yet renders nothing.
  if (!hasUsage || usageLoading) {
    if (!usageLoading && thread && (thread.messageCount ?? 0) === 0) return null;
    return (
      <span
        data-slot="thread-usage-summary-skeleton"
        aria-hidden="true"
        className={cn("inline-flex h-7 items-center gap-1.5 rounded-md px-2", className)}
      >
        <Skeleton className="h-3 w-9" />
        <Skeleton className="h-3 w-7" />
      </span>
    );
  }

  const tokensLabel = formatTokens(usage.totalTokens);
  const costLabel = formatCompactCost(usage.totalCostUsd);

  const barSegments: readonly {
    key: DistributionKey;
    label: string;
    value: number;
    colorClass: string;
  }[] = [
    {
      key: "cached",
      label: "Cached",
      value: usage.cacheReadTokens,
      colorClass: "bg-emerald-500/85",
    },
    {
      key: "input",
      label: "Input",
      value: usage.inputTokens,
      colorClass: "bg-sky-500/85",
    },
    {
      key: "cacheWrite",
      label: "Cache write",
      value: usage.cacheWriteTokens,
      colorClass: "bg-amber-500/85",
    },
    {
      key: "output",
      label: "Output",
      value: usage.outputTokens,
      colorClass: "bg-violet-500/85",
    },
  ];

  const barTotal = barSegments.reduce(
    (sum, seg) => sum + Math.max(0, seg.value),
    0,
  );

  // 2×2 legend grid order: Cached / Cache write, Input / Output
  const legendItems = [
    barSegments[0]!,
    barSegments[2]!,
    barSegments[1]!,
    barSegments[3]!,
  ] as const;

  const anyModelCost = models.some((m) => m.costUsd > 0);
  const anyMemberCost = memberRows.some((r) => (r.costUsd ?? 0) > 0);
  const maxMemberTokens = Math.max(
    1,
    ...memberRows.map((r) => Math.max(0, r.totalTokens)),
  );

  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen);
    if (!nextOpen) {
      setHoveredSeg(null);
    }
  };

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        render={
          <button
            type="button"
            data-slot="thread-usage-summary"
            aria-label={
              usage.totalCostUsd > 0
                ? `Thread usage: ${tokensLabel} tokens, ${costLabel}`
                : `Thread usage: ${tokensLabel} tokens`
            }
            className={cn(
              "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption tabular-nums outline-none transition-colors hover:bg-secondary data-[popup-open]:bg-secondary focus-visible:ring-1 focus-visible:ring-ring/40",
              className,
            )}
          />
        }
      >
        <span className="font-medium text-foreground/85">{tokensLabel}</span>
        {usage.totalCostUsd > 0 && (
          <span className="text-muted-foreground-2">{costLabel}</span>
        )}
      </PopoverTrigger>

      <PopoverContent
        side="bottom"
        align="end"
        sideOffset={6}
        data-slot="thread-usage-popover"
        className="w-[332px] max-w-[calc(100vw-1.5rem)] gap-0 border border-border-1 bg-popover p-3.5 ring-0 flat-overlay"
      >
        {/* 1. Header row */}
        <div className="flex items-baseline justify-between gap-2">
          <div className="flex items-baseline gap-1.5 tabular-nums">
            <span
              title={`${usage.totalTokens.toLocaleString()} tokens`}
              className="text-[20px] leading-none font-semibold tracking-[-0.02em] text-foreground"
            >
              {tokensLabel}
            </span>
            <span className="text-[12px] text-muted-foreground-2">tokens</span>
          </div>
          {usage.cacheHitPercent !== undefined && (
            <span className="shrink-0 text-[12px] text-muted-foreground-2 tabular-nums">
              {usage.cacheHitPercent}% cache hit
            </span>
          )}
        </div>

        {/* 2. Stacked distribution bar */}
        <div
          data-slot="thread-usage-bar"
          onMouseLeave={() => setHoveredSeg(null)}
          className="mt-3 flex h-1.5 w-full gap-px overflow-hidden rounded-full bg-secondary"
        >
          {barTotal > 0 &&
            barSegments.map((seg) => {
              if (seg.value <= 0) return null;
              const pct = (seg.value / barTotal) * 100;
              const dimmed = hoveredSeg !== null && hoveredSeg !== seg.key;
              return (
                <div
                  key={seg.key}
                  data-segment={seg.key}
                  title={`${seg.label}: ${seg.value.toLocaleString()} tokens`}
                  onMouseEnter={() => setHoveredSeg(seg.key)}
                  style={{ width: `${pct}%` }}
                  className={cn(
                    "h-full min-w-[2px] first:rounded-l-full last:rounded-r-full transition-opacity duration-150",
                    seg.colorClass,
                    dimmed && "opacity-30",
                  )}
                />
              );
            })}
        </div>

        {/* 3. 2×2 Legend grid */}
        <div
          onMouseLeave={() => setHoveredSeg(null)}
          className="mt-2.5 grid grid-cols-2 gap-x-4 gap-y-1.5 text-[12px] tabular-nums"
        >
          {legendItems.map((item) => {
            const active = hoveredSeg === item.key;
            return (
              <div
                key={item.key}
                title={`${item.label}: ${item.value.toLocaleString()} tokens`}
                onMouseEnter={() => setHoveredSeg(item.key)}
                className={cn(
                  "flex min-w-0 items-center justify-between gap-2 rounded px-1 py-0.5 transition-colors",
                  active && "bg-popover-hover",
                )}
              >
                <span className="flex min-w-0 items-center gap-1.5 text-muted-foreground-1">
                  <span
                    aria-hidden="true"
                    className={cn(
                      "size-2 shrink-0 rounded-full",
                      item.colorClass,
                    )}
                  />
                  <span className="truncate">{item.label}</span>
                </span>
                <span
                  className={cn(
                    "shrink-0 font-medium",
                    item.value > 0
                      ? "text-foreground/90"
                      : "text-muted-foreground-3",
                  )}
                >
                  {formatTokens(item.value)}
                </span>
              </div>
            );
          })}
        </div>

        {/* 4. Cost summary row */}
        <div className="mt-3 flex items-center justify-between gap-2 border-t border-border-1 pt-2.5 text-[12px] tabular-nums">
          {usage.totalCostUsd > 0 ? (
            <>
              <span className="text-muted-foreground-1">Total cost</span>
              <span className="font-medium text-foreground">{costLabel}</span>
            </>
          ) : (
            <>
              <span className="text-muted-foreground-1">Turns</span>
              <span className="font-medium text-foreground">
                {usage.turnCount}
              </span>
            </>
          )}
        </div>

        {/* 5. Segmented tabs + tab panels */}
        {hasSecondaryTab && (
          <div
            role="tablist"
            aria-label="Usage breakdown views"
            className="mt-3 grid grid-cols-2 items-center gap-0.5 rounded-lg bg-secondary p-0.5"
          >
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === "breakdown"}
              onClick={() => setTab("breakdown")}
              className={cn(
                "inline-flex h-7 cursor-pointer items-center justify-center rounded-md px-2 text-[12px] font-medium transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
                activeTab === "breakdown"
                  ? "bg-card text-foreground shadow-plate"
                  : "text-muted-foreground-1 hover:text-foreground",
              )}
            >
              Breakdown
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === "secondary"}
              onClick={() => setTab("secondary")}
              className={cn(
                "inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-md px-2 text-[12px] font-medium tabular-nums transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
                activeTab === "secondary"
                  ? "bg-card text-foreground shadow-plate"
                  : "text-muted-foreground-1 hover:text-foreground",
              )}
            >
              <span>{isCaptain ? "Crew" : "Subagents"}</span>
              {isCaptain ? (
                crewQuery.data !== undefined && (
                  <span className="text-[11px] text-muted-foreground-2">
                    {crew.length}
                  </span>
                )
              ) : (
                <span className="text-[11px] text-muted-foreground-2">
                  {subagents?.length ?? 0}
                </span>
              )}
            </button>
          </div>
        )}

        {activeTab === "breakdown" ? (
          models.length > 0 ? (
            <div
              data-slot="thread-usage-models"
              className={cn(
                "flex flex-col gap-0.5",
                hasSecondaryTab
                  ? "mt-2.5"
                  : "mt-2.5 border-t border-border-1 pt-2.5",
              )}
            >
              {models.map((item) => (
                <div
                  key={item.modelKey}
                  title={item.modelKey}
                  className="flex min-w-0 items-center justify-between gap-2 rounded-md px-1 py-1 text-[12px] tabular-nums"
                >
                  <ModelName
                    name={formatModelDisplayName(item.modelKey)}
                    model={item.modelKey}
                    size={12}
                    className="flex-1 text-foreground/90"
                    logoClassName="text-muted-foreground-1"
                  />
                  <span className="shrink-0 text-muted-foreground-2">
                    {formatTokens(item.totalTokens)}
                  </span>
                  {anyModelCost && (
                    <span
                      className={cn(
                        "w-14 shrink-0 text-right font-medium",
                        item.costUsd > 0
                          ? "text-foreground"
                          : "text-muted-foreground-3",
                      )}
                    >
                      {item.costUsd > 0 ? formatCompactCost(item.costUsd) : "—"}
                    </span>
                  )}
                </div>
              ))}
            </div>
          ) : hasSecondaryTab ? (
            <p className="mt-2.5 px-1 py-2 text-center text-[12px] text-muted-foreground-3">
              No model breakdown available
            </p>
          ) : null
        ) : (
          <div
            data-slot="thread-usage-members"
            className="mt-2.5 flex max-h-[260px] flex-col gap-0.5 overflow-y-auto"
          >
            {memberRows.map((row) => {
              const barPct =
                row.totalTokens > 0
                  ? Math.max(
                      4,
                      Math.min(100, (row.totalTokens / maxMemberTokens) * 100),
                    )
                  : 0;
              const content = (
                <>
                  <span className="flex min-w-0 flex-1 items-center gap-1.5">
                    <span
                      aria-hidden="true"
                      className={cn(
                        "size-2 shrink-0 rounded-full",
                        row.dotClass,
                      )}
                    />
                    <span
                      className={cn(
                        "min-w-0 truncate text-[12px]",
                        row.isCurrent
                          ? "font-medium text-foreground"
                          : "text-foreground/90",
                      )}
                    >
                      {row.title}
                    </span>
                  </span>
                  <span className="flex shrink-0 items-center gap-1.5 text-[11.5px] tabular-nums">
                    <span
                      aria-hidden="true"
                      className="h-1.5 w-16 shrink-0 overflow-hidden rounded-full bg-secondary"
                    >
                      <span
                        className={cn(
                          "block h-full rounded-full transition-[width] duration-300 ease-out",
                          row.dotClass,
                        )}
                        style={{ width: `${barPct}%` }}
                      />
                    </span>
                    <span className="min-w-[42px] shrink-0 text-right text-muted-foreground-1">
                      {formatTokens(row.totalTokens)}
                    </span>
                    {anyMemberCost && (
                      <span
                        className={cn(
                          "min-w-[42px] shrink-0 text-right font-medium",
                          (row.costUsd ?? 0) > 0
                            ? "text-foreground"
                            : "text-muted-foreground-3",
                        )}
                      >
                        {(row.costUsd ?? 0) > 0
                          ? formatCompactCost(row.costUsd)
                          : "—"}
                      </span>
                    )}
                  </span>
                </>
              );

              if (row.navigable) {
                const rowHref = `/threads/${row.id}`;
                return (
                  <a
                    key={row.id}
                    href={rowHref}
                    title={row.archived ? `${row.title} (archived)` : row.title}
                    onClick={(e) => {
                      if (handleModifiedLinkClick(e, rowHref, nav)) return;
                      e.preventDefault();
                      setOpen(false);
                      if (openThreadInPane) openThreadInPane(row.id);
                      else nav.push(rowHref);
                    }}
                    onAuxClick={(e) => handleMiddleAuxClick(e, rowHref, nav)}
                    className="flex w-full min-w-0 cursor-pointer items-center justify-between gap-2 rounded-md px-1.5 py-1.5 text-left no-underline transition-colors outline-none hover:bg-popover-hover focus-visible:ring-1 focus-visible:ring-ring/40"
                  >
                    {content}
                  </a>
                );
              }

              return (
                <div
                  key={row.id}
                  title={row.archived ? `${row.title} (archived)` : row.title}
                  className="flex w-full min-w-0 items-center justify-between gap-2 rounded-md px-1.5 py-1.5"
                >
                  {content}
                </div>
              );
            })}

            {isCaptain && crewQuery.isLoading && (
              <div
                data-slot="thread-usage-crew-skeleton"
                aria-hidden="true"
                className="flex flex-col gap-1 pt-0.5"
              >
                {[0, 1].map((i) => (
                  <div
                    key={i}
                    className="flex items-center justify-between gap-2 px-1.5 py-1.5"
                  >
                    <div className="flex min-w-0 flex-1 items-center gap-1.5">
                      <Skeleton className="size-2 shrink-0 rounded-full" />
                      <Skeleton className="h-3.5 w-24 rounded-[3px]" />
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <Skeleton className="h-1.5 w-16 rounded-full" />
                      <Skeleton className="h-3.5 w-10 rounded-[3px]" />
                    </div>
                  </div>
                ))}
              </div>
            )}

            {isCaptain && !crewQuery.isLoading && crew.length === 0 && (
              <p className="px-1.5 py-1.5 text-[11.5px] text-muted-foreground-3">
                No crew threads yet
              </p>
            )}
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
