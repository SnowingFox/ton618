import * as React from "react";
import { BookMarked, Pin } from "lucide-react";
import { useCaptainMemory } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import {
  MEMORY_KIND_META,
  formatMemoryDate,
  selectOverviewMemories,
} from "./memory-model";
import { OVERVIEW_BAR, SECTION_BAR } from "../workspace-panel/section-bar";
import { OverviewOpenAction, OverviewSection } from "../workspace-panel/overview-section";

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
      className={cn("flex flex-col gap-0.5", className)}
    >
      <div className={cn(OVERVIEW_BAR, SECTION_BAR)}>
        <Skeleton className="h-3.5 w-14 rounded-[3px]" />
        <Skeleton className="ml-auto h-3.5 w-10 rounded-[3px]" />
      </div>
      {[1, 2, 3].map((index) => (
        <div key={index} className="flex items-start gap-2 px-2 py-1.5">
          <Skeleton className="mt-px size-4 rounded" />
          <div className="flex flex-1 flex-col gap-2 py-0.5">
            <Skeleton className="h-3 w-4/5" />
            <Skeleton className="h-3 w-1/3" />
          </div>
        </div>
      ))}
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

  return (
    <OverviewSection
      data-slot="memory-overview-card"
      label="Memory"
      count={data.counts.active}
      empty={latest.length === 0}
      className={className}
      actions={onOpenMemory && <OverviewOpenAction label="Open Memory" onOpen={onOpenMemory} />}
    >
      <div data-slot="memory-overview-list" className="flex flex-col">
        {latest.map((entry) => {
          const kindLabel = MEMORY_KIND_META[entry.kind]?.label ?? "Fact";
          const Icon = entry.pinned ? Pin : BookMarked;
          const dateLabel = formatMemoryDate(entry.updatedAt || entry.createdAt);
          return (
            <div
              key={entry.id}
              title={entry.text}
              className="flex items-start gap-2 px-2 py-1.5"
            >
              <Icon
                className="mt-px size-4 shrink-0 text-muted-foreground-2"
                aria-label={entry.pinned ? "Pinned" : undefined}
                aria-hidden={!entry.pinned}
              />
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate text-label text-foreground">{entry.text}</span>
                <span className="truncate text-caption text-muted-foreground-2 tabular-nums">
                  {kindLabel}{dateLabel && ` · ${dateLabel}`}
                </span>
              </span>
            </div>
          );
        })}
      </div>
    </OverviewSection>
  );
}
