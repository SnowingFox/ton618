import * as React from "react";
import { Activity, Clock3 } from "lucide-react";
import { useAdminTrace, useShellStore, type ChatBlock } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogTitle, cn } from "@ton618/ui";
import { formatDurationMs } from "../common/format";
import { traceToolCount, useTraceSteps } from "./chat-trace-steps";
import { TranscriptStepList } from "./transcript-steps";

export interface ChatTraceDialogProps {
  turnId: string;
  stepCount?: number;
  durationMs?: number;
  blocks?: readonly ChatBlock[];
  threadId?: string;
  captainName?: string;
  timestamp?: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}

/** Compact trace viewer for chat. Workstream steps remain folded in the transcript. */
export function ChatTraceDialog({
  turnId,
  stepCount,
  durationMs,
  blocks,
  threadId,
  captainName,
  timestamp,
  open,
  onOpenChange,
}: ChatTraceDialogProps): React.JSX.Element {
  const [internalOpen, setInternalOpen] = React.useState(false);
  const controlled = open !== undefined;
  const isOpen = controlled ? open : internalOpen;
  const setOpen = onOpenChange ?? setInternalOpen;
  const steps = useTraceSteps(blocks);
  // A step that opens beside the chat (a subagent, a shell) isn't read through the dialog.
  const panel = useShellStore((s) => s.rightPanel);
  const panelBefore = React.useRef(panel);
  React.useEffect(() => {
    if (panelBefore.current === panel) return;
    panelBefore.current = panel;
    if (isOpen && panel) setOpen(false);
  }, [panel, isOpen, setOpen]);
  const trace = useAdminTrace(isOpen && steps.length === 0 ? turnId : null);
  const spans = trace.data?.spans ?? [];
  const visibleStepCount = stepCount ?? traceToolCount(steps);

  return (
    <Dialog open={isOpen} onOpenChange={setOpen}>
      {!controlled && (
        <Button
          variant="ghost"
          size="sm"
          className="-ml-1 w-fit justify-start gap-1 px-1 text-micro text-muted-foreground-2"
          onClick={() => setOpen(true)}
        >
          <Activity aria-hidden="true" className="size-3" />
          <span>View trace</span>
          {stepCount ? <span className="text-muted-foreground-3">· {stepCount} steps</span> : null}
        </Button>
      )}
      <DialogContent className="max-h-[min(78dvh,720px)] max-w-[min(92vw,720px)] gap-3 overflow-hidden p-0">
        <div className="flex min-w-0 flex-col gap-1 border-b-[0.5px] border-border-1 px-4 pt-4 pb-3">
          <DialogTitle className="flex items-center gap-2 text-label">
            <Activity aria-hidden="true" className="size-3.5 text-muted-foreground-2" />
            Trace
          </DialogTitle>
          <DialogDescription className="flex items-center gap-2 text-caption">
            {captainName ? <span>{captainName}</span> : null}
            {captainName && timestamp ? <span aria-hidden="true">·</span> : null}
            {timestamp ? <span>{timestamp}</span> : null}
            {visibleStepCount ? <span>· {visibleStepCount} steps</span> : null}
            {durationMs !== undefined ? (
              <span className="inline-flex items-center gap-1">
                <Clock3 aria-hidden="true" className="size-3" />
                {formatDurationMs(durationMs)}
              </span>
            ) : null}
          </DialogDescription>
        </div>
        <div className="min-h-0 overflow-auto px-4 pb-4">
          {steps.length > 0 ? (
            <div className="py-1">
              <TranscriptStepList
                threadId={threadId ?? ""}
                blocks={steps}
                turnActive={false}
              />
            </div>
          ) : trace.isLoading ? (
            <p className="py-8 text-center text-caption text-muted-foreground-2">Loading trace…</p>
          ) : trace.isError ? (
            <p className="py-8 text-center text-caption text-muted-foreground-2">Trace is unavailable.</p>
          ) : spans.length === 0 ? (
            <p className="py-8 text-center text-caption text-muted-foreground-2">No trace spans recorded.</p>
          ) : (
            <div className="flex flex-col divide-y divide-border-1">
              {spans.map((span) => (
                <div key={span.spanId} className="flex min-w-0 items-center gap-3 py-2 text-caption">
                  <span
                    className={cn(
                      "size-1.5 shrink-0 rounded-full",
                      span.status === "error" ? "bg-destructive/70" : "bg-foreground/55",
                    )}
                    aria-hidden="true"
                  />
                  <span className="min-w-0 flex-1 truncate text-foreground">{span.name}</span>
                  <span className="shrink-0 font-mono text-[11px] text-muted-foreground-3">
                    {span.kind}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
