import * as React from "react";
import { useCaptainCrewUsage, type Thread } from "@ton618/core";
import { Pressable,
  Button,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
} from "@ton618/ui";
import { formatTokens } from "../common/format";
import { useOpenThread } from "../entities/open-thread-beside";
import {
  formatCompactCost,
  usageTotalTokens,
  type ModelUsageBreakdown,
  type ThreadUsageTotals,
} from "./thread-metrics";
import {
  ThreadUsageBreakdown,
  type DistributionKey,
  type MemberUsageRow,
  type UsageTab,
} from "./thread-usage-breakdown";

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
  /** Where the trigger sits: header (default, regular threads) or composer footer (captains & workstreams). */
  placement?: "header" | "footer";
  className?: string;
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
  placement = "header",
  className,
}: ThreadUsagePopoverProps): React.JSX.Element | null {
  const openThread = useOpenThread();
  const [open, setOpen] = React.useState(false);
  const [tab, setTab] = React.useState<UsageTab>("breakdown");
  const [hoveredSeg, setHoveredSeg] = React.useState<DistributionKey | null>(null);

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
  }, [isCaptain, crew, subagents, thread?.id, usage, ownUsage]);

  const isFooter = placement === "footer";
  const hasUsage = usage.totalTokens > 0 || usage.totalCostUsd > 0;
  // While the thread (or its usage) is loading, hold the chip's slot so the header/footer
  // never shifts when the numbers arrive (CLAUDE.md: no layout shift on load).
  if (!hasUsage || usageLoading) {
    if (!usageLoading && thread) return null;
    return (
      <span
        data-slot="thread-usage-summary-skeleton"
        aria-hidden="true"
        className={cn(
          "inline-flex items-center gap-1.5 rounded-md",
          isFooter ? "h-6 px-1.5" : "h-7 px-2",
          className,
        )}
      >
        <Skeleton className="h-3 w-9" />
        <Skeleton className="h-3 w-7" />
      </span>
    );
  }

  const tokensLabel = formatTokens(usage.totalTokens);
  const costLabel = formatCompactCost(usage.totalCostUsd);
  const ariaLabel =
    usage.totalCostUsd > 0
      ? `Thread usage: ${tokensLabel} tokens, ${costLabel}`
      : `Thread usage: ${tokensLabel} tokens`;

  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen);
    if (!nextOpen) setHoveredSeg(null);
  };

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      {isFooter ? (
        <PopoverTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="xs"
              data-slot="thread-usage-summary"
              data-placement="footer"
              aria-label={ariaLabel}
              className={cn(
                "h-6 gap-1 rounded-md px-1.5 text-micro font-normal text-muted-foreground-2 tabular-nums hover:bg-secondary/70 hover:text-foreground data-[popup-open]:bg-secondary/70 data-[popup-open]:text-foreground",
                className,
              )}
            />
          }
        >
          <span className="text-muted-foreground-1">{tokensLabel}</span>
          {usage.totalCostUsd > 0 && (
            <>
              <span aria-hidden="true" className="text-muted-foreground-3">
                ·
              </span>
              <span className="text-muted-foreground-2">{costLabel}</span>
            </>
          )}
        </PopoverTrigger>
      ) : (
        <PopoverTrigger
          render={
            <Pressable
              type="button"
              data-slot="thread-usage-summary"
              aria-label={ariaLabel}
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
      )}

      <PopoverContent
        side={isFooter ? "top" : "bottom"}
        align="end"
        sideOffset={isFooter ? 8 : 6}
        data-slot="thread-usage-popover"
        className="w-[332px] max-w-[calc(100vw-1.5rem)] gap-0 border border-border-1 bg-popover p-3.5 ring-0 flat-overlay"
      >
        <ThreadUsageBreakdown
          usage={usage}
          tokensLabel={tokensLabel}
          costLabel={costLabel}
          isCaptain={isCaptain}
          hasSecondaryTab={hasSecondaryTab}
          activeTab={activeTab}
          onTabChange={setTab}
          hoveredSeg={hoveredSeg}
          onHoverSeg={setHoveredSeg}
          models={models}
          memberRows={memberRows}
          crewLoaded={crewQuery.data !== undefined}
          crewLoading={crewQuery.isLoading}
          crewCount={crew.length}
          subagentCount={subagents?.length ?? 0}
          onNavigateThread={(id) => {
            setOpen(false);
            openThread({ id });
          }}
        />
      </PopoverContent>
    </Popover>
  );
}
