import * as React from "react";
import { Pressable, Skeleton, cn, ModelName } from "@ton618/ui";
import { formatTokens } from "../common/format";
import { ShowMoreButton } from "../common/show-more-button";
import { nextShowMoreLimit, showMoreWindow } from "../common/show-more-paging";
import {
  formatCompactCost,
  formatModelDisplayName,
  type ModelUsageBreakdown,
  type ThreadUsageTotals,
} from "./thread-metrics";

export type UsageTab = "breakdown" | "secondary";
export type DistributionKey = "cached" | "input" | "cacheWrite" | "output";

/** Rows in the first page of the Crew / Subagents list; "Show N more" reveals the next page. */
export const USAGE_MEMBERS_PAGE_SIZE = 20;

export interface MemberUsageRow {
  id: string;
  title: string;
  totalTokens: number;
  costUsd?: number;
  archived?: boolean;
  isCurrent?: boolean;
  navigable?: boolean;
  dotClass: string;
}

export interface ThreadUsageBreakdownProps {
  usage: ThreadUsageTotals;
  tokensLabel: string;
  costLabel: string;
  isCaptain: boolean;
  hasSecondaryTab: boolean;
  activeTab: UsageTab;
  onTabChange: (tab: UsageTab) => void;
  hoveredSeg: DistributionKey | null;
  onHoverSeg: (seg: DistributionKey | null) => void;
  models: readonly ModelUsageBreakdown[];
  memberRows: readonly MemberUsageRow[];
  crewLoaded: boolean;
  crewLoading: boolean;
  crewCount: number;
  subagentCount: number;
  onNavigateThread: (threadId: string) => void;
}

export function ThreadUsageBreakdown({
  usage,
  tokensLabel,
  costLabel,
  isCaptain,
  hasSecondaryTab,
  activeTab,
  onTabChange,
  hoveredSeg,
  onHoverSeg,
  models,
  memberRows,
  crewLoaded,
  crewLoading,
  crewCount,
  subagentCount,
  onNavigateThread,
}: ThreadUsageBreakdownProps): React.JSX.Element {
  const barSegments: readonly {
    key: DistributionKey;
    label: string;
    value: number;
    colorClass: string;
  }[] = [
    { key: "cached", label: "Cached", value: usage.cacheReadTokens, colorClass: "bg-emerald-500/85" },
    { key: "input", label: "Input", value: usage.inputTokens, colorClass: "bg-sky-500/85" },
    { key: "cacheWrite", label: "Cache write", value: usage.cacheWriteTokens, colorClass: "bg-amber-500/85" },
    { key: "output", label: "Output", value: usage.outputTokens, colorClass: "bg-violet-500/85" },
  ];

  const barTotal = barSegments.reduce((sum, seg) => sum + Math.max(0, seg.value), 0);
  // 2×2 legend grid order: Cached / Cache write, Input / Output
  const legendItems = [barSegments[0]!, barSegments[2]!, barSegments[1]!, barSegments[3]!] as const;
  const anyModelCost = models.some((m) => m.costUsd > 0);
  const anyMemberCost = memberRows.some((r) => (r.costUsd ?? 0) > 0);
  const maxMemberTokens = Math.max(1, ...memberRows.map((r) => Math.max(0, r.totalTokens)));
  // Paging restarts when the list changes (another thread, crew reloaded); the popover keeps
  // its fixed-height scroll box, so revealing more rows never grows it.
  const membersKey = `${memberRows.length}:${memberRows[0]?.id ?? ""}`;
  const [membersPaging, setMembersPaging] = React.useState<{ key: string; limit?: number }>({
    key: membersKey,
  });
  const membersLimit = membersPaging.key === membersKey ? membersPaging.limit : undefined;
  const members = showMoreWindow(memberRows, membersLimit, USAGE_MEMBERS_PAGE_SIZE);

  return (
    <>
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
        onMouseLeave={() => onHoverSeg(null)}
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
                onMouseEnter={() => onHoverSeg(seg.key)}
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
        onMouseLeave={() => onHoverSeg(null)}
        className="mt-2.5 grid grid-cols-2 gap-x-4 gap-y-1.5 text-[12px] tabular-nums"
      >
        {legendItems.map((item) => {
          const active = hoveredSeg === item.key;
          return (
            <div
              key={item.key}
              title={`${item.label}: ${item.value.toLocaleString()} tokens`}
              onMouseEnter={() => onHoverSeg(item.key)}
              className={cn(
                "flex min-w-0 items-center justify-between gap-2 rounded px-1 py-0.5 transition-colors",
                active && "bg-popover-hover",
              )}
            >
              <span className="flex min-w-0 items-center gap-1.5 text-muted-foreground-1">
                <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-full", item.colorClass)} />
                <span className="truncate">{item.label}</span>
              </span>
              <span
                className={cn(
                  "shrink-0 font-medium",
                  item.value > 0 ? "text-foreground/90" : "text-muted-foreground-3",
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
            <span className="font-medium text-foreground">{usage.turnCount}</span>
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
          <Pressable
            type="button"
            role="tab"
            aria-selected={activeTab === "breakdown"}
            onClick={() => onTabChange("breakdown")}
            className={cn(
              "inline-flex h-7 cursor-pointer items-center justify-center rounded-md px-2 text-[12px] font-medium transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
              activeTab === "breakdown"
                ? "bg-card text-foreground shadow-plate"
                : "text-muted-foreground-1 hover:text-foreground",
            )}
          >
            Breakdown
          </Pressable>
          <Pressable
            type="button"
            role="tab"
            aria-selected={activeTab === "secondary"}
            onClick={() => onTabChange("secondary")}
            className={cn(
              "inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-md px-2 text-[12px] font-medium tabular-nums transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
              activeTab === "secondary"
                ? "bg-card text-foreground shadow-plate"
                : "text-muted-foreground-1 hover:text-foreground",
            )}
          >
            <span>{isCaptain ? "Crew" : "Subagents"}</span>
            {isCaptain ? (
              crewLoaded && (
                <span className="text-[11px] text-muted-foreground-2">{crewCount}</span>
              )
            ) : (
              <span className="text-[11px] text-muted-foreground-2">{subagentCount}</span>
            )}
          </Pressable>
        </div>
      )}

      {activeTab === "breakdown" ? (
        models.length > 0 ? (
          <div
            data-slot="thread-usage-models"
            className={cn(
              "flex flex-col gap-0.5",
              hasSecondaryTab ? "mt-2.5" : "mt-2.5 border-t border-border-1 pt-2.5",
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
                      item.costUsd > 0 ? "text-foreground" : "text-muted-foreground-3",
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
          className="mt-2.5 flex max-h-[260px] flex-col gap-0.5 overflow-y-auto overscroll-contain"
        >
          {members.visible.map((row) => {
            const barPct =
              row.totalTokens > 0
                ? Math.max(4, Math.min(100, (row.totalTokens / maxMemberTokens) * 100))
                : 0;
            const content = (
              <>
                <span className="flex min-w-0 flex-1 items-center gap-1.5">
                  <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-full", row.dotClass)} />
                  <span
                    className={cn(
                      "min-w-0 truncate text-[12px]",
                      row.isCurrent ? "font-medium text-foreground" : "text-foreground/90",
                    )}
                  >
                    {row.title}
                  </span>
                </span>
                <span className="flex shrink-0 items-center gap-1.5 text-[11.5px] tabular-nums">
                  <span aria-hidden="true" className="h-1.5 w-16 shrink-0 overflow-hidden rounded-full bg-secondary">
                    <span
                      className={cn("block h-full rounded-full transition-[width] duration-300 ease-out", row.dotClass)}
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
                        (row.costUsd ?? 0) > 0 ? "text-foreground" : "text-muted-foreground-3",
                      )}
                    >
                      {(row.costUsd ?? 0) > 0 ? formatCompactCost(row.costUsd) : "—"}
                    </span>
                  )}
                </span>
              </>
            );

            if (row.navigable) {
              return (
                <Pressable
                  key={row.id}
                  type="button"
                  title={row.archived ? `${row.title} (archived)` : row.title}
                  onClick={() => onNavigateThread(row.id)}
                  className="flex w-full min-w-0 cursor-pointer items-center justify-between gap-2 rounded-md px-1.5 py-1.5 text-left transition-colors outline-none hover:bg-popover-hover focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  {content}
                </Pressable>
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

          {members.nextCount > 0 && (
            <ShowMoreButton
              data-slot="thread-usage-members-show-more"
              count={members.nextCount}
              className="shrink-0 text-[12px] hover:bg-popover-hover"
              onClick={() =>
                setMembersPaging({
                  key: membersKey,
                  limit: nextShowMoreLimit(membersLimit, memberRows.length, USAGE_MEMBERS_PAGE_SIZE),
                })
              }
            />
          )}

          {isCaptain && crewLoading && (
            <div data-slot="thread-usage-crew-skeleton" aria-hidden="true" className="flex flex-col gap-1 pt-0.5">
              {[0, 1].map((i) => (
                <div key={i} className="flex items-center justify-between gap-2 px-1.5 py-1.5">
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

          {isCaptain && !crewLoading && crewCount === 0 && (
            <p className="px-1.5 py-1.5 text-[11.5px] text-muted-foreground-3">
              No crew threads yet
            </p>
          )}
        </div>
      )}
    </>
  );
}
