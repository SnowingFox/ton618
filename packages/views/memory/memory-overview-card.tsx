import * as React from "react";
import { BookMarked, ChevronRight, Pin } from "lucide-react";
import { useCaptainMemory } from "@ton618/core";
import { Button, Skeleton, cn } from "@ton618/ui";
import {
  MEMORY_KIND_META,
  formatMemoryDate,
  selectOverviewMemories,
} from "./memory-model";

export interface MemoryOverviewCardProps {
  captainId: string;
  /** Opens the Memory tab in the right pane. */
  onOpenMemory?: () => void;
  className?: string;
}

function MemoryOverviewCardSkeleton({ className }: { className?: string }): React.JSX.Element {
  return (
    <section
      data-slot="memory-overview-card"
      aria-hidden="true"
      className={cn("flex flex-col gap-1.5", className)}
    >
      <div className="flex h-8 w-full items-center gap-2 rounded-lg bg-transparent px-2.5">
        <Skeleton className="size-3.5 rounded-[3px]" />
        <Skeleton className="h-3.5 w-14 rounded-[3px]" />
        <Skeleton className="ml-auto h-3.5 w-10 rounded-[3px]" />
      </div>
      <div className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card/55 p-2">
        <Skeleton className="h-5 w-full rounded-[4px]" />
        <Skeleton className="h-5 w-11/12 rounded-[4px]" />
        <Skeleton className="h-5 w-4/5 rounded-[4px]" />
      </div>
    </section>
  );
}

/**
 * Restrained per-captain / per-workstream Memory card for the right-pane Overview:
 * shows active count, up to 3 latest entries (pinned first), and an "Open" button.
 */
export function MemoryOverviewCard({
  captainId,
  onOpenMemory,
  className,
}: MemoryOverviewCardProps): React.JSX.Element | null {
  const query = useCaptainMemory(captainId, { limit: 50 });
  const data = query.data;

  const latest = React.useMemo(
    () => selectOverviewMemories(data?.entries ?? [], 3),
    [data?.entries],
  );

  if (query.isLoading) {
    return <MemoryOverviewCardSkeleton className={className} />;
  }
  if (query.error || !data) {
    return null;
  }

  const activeCount = data.counts.active;

  return (
    <section data-slot="memory-overview-card" className={cn("flex flex-col gap-1.5", className)}>
      <div
        data-slot="memory-overview-header"
        className="flex h-8 w-full shrink-0 items-center gap-2 rounded-lg bg-transparent pl-2.5 pr-1"
      >
        <BookMarked className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
        <span className="text-label font-medium text-foreground">Memory</span>
        {activeCount > 0 && (
          <span className="text-caption font-normal text-muted-foreground-2 tabular-nums">
            {activeCount}
          </span>
        )}
        <Button
          variant="ghost"
          size="xs"
          onClick={() => onOpenMemory?.()}
          className="ml-auto h-6 gap-0.5 px-1.5 text-caption text-muted-foreground-1 hover:bg-secondary/50"
        >
          <span>Open</span>
          <ChevronRight className="size-3" aria-hidden="true" />
        </Button>
      </div>

      {latest.length > 0 ? (
        <div
          data-slot="memory-overview-list"
          className="flex flex-col divide-y-[0.5px] divide-border-1/70 overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/60"
        >
          {latest.map((entry) => {
            const kindLabel = MEMORY_KIND_META[entry.kind]?.label ?? "Fact";
            const dateLabel = formatMemoryDate(entry.updatedAt || entry.createdAt);
            return (
              <div
                key={entry.id}
                title={entry.text}
                className="flex min-h-8 items-center gap-2 px-2.5 py-1.5"
              >
                {entry.pinned && (
                  <Pin
                    className="size-3 shrink-0 text-muted-foreground-2"
                    aria-label="Pinned"
                  />
                )}
                <span className="shrink-0 rounded-[4px] bg-secondary/80 px-1.5 py-0.5 text-[10px] font-medium leading-none text-muted-foreground-1">
                  {kindLabel}
                </span>
                <span className="min-w-0 flex-1 truncate text-caption text-foreground">
                  {entry.text}
                </span>
                {dateLabel && (
                  <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                    {dateLabel}
                  </span>
                )}
              </div>
            );
          })}
        </div>
      ) : (
        <div className="rounded-lg border-[0.5px] border-border-1 bg-card/40 px-2.5 py-2 text-caption text-muted-foreground-3">
          No saved memories yet.
        </div>
      )}
    </section>
  );
}
