import * as React from "react";
import { ChevronRight, Maximize2, Workflow } from "lucide-react";
import type { Flow } from "@ton618/core";
import { Skeleton } from "@ton618/ui";
import { FlowCanvas } from "./flow-canvas";
import { useCaptainPRIndex } from "./flow-hover";
import { FlowStrip, FlowStripSkeleton, STRIP_SIZE_SMALL } from "./flow-strip";
import { FlowsFullscreen, useCaptainFlows } from "./flows-tab";

const PEEK_H = 180;

/**
 * Flows on the captain Overview: the request strip and a window onto the selected request's
 * plan (only part of it; the whole thing is one click away, full screen or in the Flows tab).
 * Hidden when the captain has never drawn a flow.
 */
export function FlowsSummaryRow({
  captainId,
  captainName,
  onOpen,
  onOpenThread,
  onJumpToRequest,
}: {
  captainId: string;
  captainName?: string;
  /** Open the Flows tab (optionally on one request and step). */
  onOpen: (flowCode?: string, stepKey?: string) => void;
  onOpenThread?: (threadId: string) => void;
  onJumpToRequest?: (flow: Flow) => void;
}) {
  const { query, active, finished, saveOrder } = useCaptainFlows(captainId, "active");
  const prIndex = useCaptainPRIndex(captainId);
  const [selected, setSelected] = React.useState<string | undefined>();
  const [full, setFull] = React.useState(false);
  const [fullStep, setFullStep] = React.useState<string | undefined>();
  if (query.error || (!query.isLoading && active.length === 0)) return null;
  const flow = active.find((f) => f.code === selected) ?? active[0];
  const needsYou = active.reduce((n, f) => n + f.progress.needsYou, 0);
  return (
    <section data-slot="flows-overview" className="flex flex-col gap-1.5">
      <div className="flex h-8 shrink-0 items-center gap-1 rounded-lg bg-secondary/65 pr-1 pl-2.5">
        <button
          type="button"
          onClick={() => onOpen(flow?.code)}
          className="flex h-full min-w-0 flex-1 items-center gap-2 text-left text-label font-medium text-foreground outline-none"
        >
          <Workflow className="size-3.5 shrink-0 text-muted-foreground-2" />
          Flows
          {query.isLoading ? (
            <Skeleton className="h-3 w-24" />
          ) : (
            <span className="flex min-w-0 items-center gap-1.5 truncate text-caption font-normal tabular-nums">
              <span className="text-muted-foreground-2">{active.length} in flight</span>
              {needsYou > 0 && (
                <>
                  <span className="text-muted-foreground-3">·</span>
                  <span className="font-medium text-destructive">
                    {needsYou} {needsYou === 1 ? "needs" : "need"} you
                  </span>
                </>
              )}
            </span>
          )}
        </button>
        <button
          type="button"
          onClick={() => setFull(true)}
          disabled={!flow}
          aria-label="Open flows full screen"
          title="Full screen"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
        >
          <Maximize2 className="size-3.5" />
        </button>
        <button
          type="button"
          onClick={() => onOpen(flow?.code)}
          aria-label="Open the Flows tab"
          title="Open the Flows tab"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
        >
          <ChevronRight className="size-3.5" />
        </button>
      </div>
      {query.isLoading || !flow ? (
        <div className="flex flex-col gap-1.5 pt-0.5" aria-hidden="true">
          <FlowStripSkeleton size={STRIP_SIZE_SMALL} />
          <Skeleton className="w-full rounded-xl" style={{ height: PEEK_H }} />
        </div>
      ) : (
        <div className="flex flex-col gap-1.5 pt-0.5">
          <FlowStrip
            captainId={captainId}
            active={active}
            finished={finished}
            selected={flow.code}
            onSelect={setSelected}
            onReorder={saveOrder}
            onOpenThread={onOpenThread}
            size={STRIP_SIZE_SMALL}
          />
          <FlowCanvas
            key={flow.id}
            flow={flow}
            onSelect={(key) => onOpen(flow.code, key)}
            prIndex={prIndex}
            small
            maxHeight={PEEK_H}
          />
        </div>
      )}
      {flow && (
        <FlowsFullscreen
          open={full}
          onOpenChange={setFull}
          captainId={captainId}
          captainName={captainName}
          active={active}
          finished={finished}
          saveOrder={saveOrder}
          selectedCode={flow.code}
          onSelectCode={setSelected}
          selectedStep={fullStep}
          onSelectStep={setFullStep}
          onOpenThread={onOpenThread}
          onJumpToRequest={onJumpToRequest}
        />
      )}
    </section>
  );
}
