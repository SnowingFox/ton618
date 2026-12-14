import { ChevronRight, Workflow } from "lucide-react";
import { useFlows } from "@ton618/core";
import { Skeleton } from "@ton618/ui";

/**
 * One quiet line on the captain Overview that leads to the Flows tab: how many requests are
 * in flight and how many need the owner. Hidden when the captain has never drawn a flow.
 */
export function FlowsSummaryRow({ captainId, onOpen }: { captainId: string; onOpen: () => void }) {
  const query = useFlows({ captainId, state: "active", limit: 60 }, { retry: (n, err) => n < 2 && !/404/.test(err.message) });
  if (query.error || (!query.isLoading && (query.data?.length ?? 0) === 0)) return null;
  const flows = query.data ?? [];
  // Steps, like the Flows tab's situation line, so both say the same number.
  const needsYou = flows.reduce((n, f) => n + f.progress.needsYou, 0);
  return (
    <button
      type="button"
      data-slot="flows-summary-row"
      onClick={onOpen}
      className="flex h-8 w-full shrink-0 cursor-pointer items-center gap-2 rounded-lg bg-secondary/65 px-2.5 text-label font-medium text-foreground transition-colors hover:bg-secondary/90"
    >
      <Workflow className="size-3.5 shrink-0 text-muted-foreground-2" />
      Flows
      {query.isLoading ? (
        <Skeleton className="ml-auto h-3 w-28" />
      ) : (
        <span className="ml-auto flex items-center gap-1.5 truncate text-caption font-normal tabular-nums">
          <span className="text-muted-foreground-2">{flows.length} in flight</span>
          {needsYou > 0 && (
            <>
              <span className="text-muted-foreground-3">·</span>
              <span className="font-medium text-destructive">{needsYou} {needsYou === 1 ? "needs" : "need"} you</span>
            </>
          )}
        </span>
      )}
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-2" />
    </button>
  );
}
