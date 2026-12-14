import * as React from "react";
import { ArrowUp, ChevronDown, Copy, MoreHorizontal, Quote } from "lucide-react";
import {
  useFlows,
  useSendTurn,
  useUpdateFlow,
  type Flow,
  type FlowStep,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  NumberRoll,
  Popover,
  PopoverContent,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { FlowLanes } from "./flow-lanes";
import {
  flowCountParts,
  flowDoneLabel,
  flowRequestQuote,
  flowSegments,
  flowStatusMeta,
  orderFlows,
} from "./flow-model";
import { CollapsibleGroup, SectionHeader } from "./issue-primitives";

/* -------------------------------------------------------------------------- */
/* Progress bar                                                               */
/* -------------------------------------------------------------------------- */

/** One thin segment per step, coloured by status; working segments carry the sheen. */
export function FlowProgressBar({ flow, className }: { flow: Flow; className?: string }): React.JSX.Element {
  const segments = flowSegments(flow);
  return (
    <span
      data-slot="flow-progress"
      aria-label={`${flowDoneLabel(flow)} steps done`}
      className={cn("flex h-1 min-w-0 flex-1 items-stretch gap-[2px]", className)}
    >
      {segments.map((st) => {
        const meta = flowStatusMeta(st.status);
        const empty = meta.fill === "bg-transparent";
        return (
          <span
            key={st.key}
            title={`${st.title} · ${meta.label}`}
            className={cn(
              "ton-flow-segment relative min-w-[6px] flex-1 overflow-hidden rounded-full",
              empty ? "bg-secondary-hover" : meta.fill,
            )}
          >
            {meta.live && <span className="progress-sheen" />}
          </span>
        );
      })}
    </span>
  );
}

/* -------------------------------------------------------------------------- */
/* Step message popover                                                       */
/* -------------------------------------------------------------------------- */

function StepMessagePopover({
  flow,
  step,
  captainId,
  anchor,
  onClose,
}: {
  flow: Flow;
  step: FlowStep;
  captainId: string;
  anchor: HTMLElement | null;
  onClose: () => void;
}) {
  const sendTurn = useSendTurn();
  const [text, setText] = React.useState("");
  const toThread = step.thread && !step.thread.archived ? step.thread : null;
  const targetLabel = toThread ? (toThread.code ?? "crew") : "Captain";
  const submit = (e?: React.FormEvent) => {
    e?.preventDefault();
    const body = text.trim();
    if (!body) return;
    const threadId = toThread?.id ?? captainId;
    const message = toThread ? body : `About ${flow.code} · ${step.key} (${step.title}): ${body}`;
    sendTurn.mutate(
      { threadId, input: { message } },
      {
        onSuccess: () => toast.success(`Sent to ${targetLabel}`),
        onError: (err) => toast.error(err.message || "Send failed"),
      },
    );
    onClose();
  };
  return (
    <Popover open onOpenChange={(open) => !open && onClose()}>
      <PopoverContent
        anchor={anchor}
        side="bottom"
        align="end"
        className="w-[min(19rem,calc(100vw-1.5rem))] gap-0 p-2 flat-overlay"
        data-slot="flow-step-message"
      >
        <form onSubmit={submit} className="flex flex-col gap-1.5">
          <span className="flex min-w-0 items-center gap-1 px-0.5 text-micro text-muted-foreground-2">
            <span className="shrink-0">To</span>
            <span className="shrink-0 font-medium text-foreground">{targetLabel}</span>
            <span className="text-muted-foreground-3">·</span>
            <span className="min-w-0 truncate">{step.title}</span>
          </span>
          <div className="flex items-end gap-1.5 rounded-md border-[0.5px] border-border-2 bg-card px-2 py-1.5">
            <textarea
              autoFocus
              rows={2}
              value={text}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  submit();
                }
              }}
              placeholder={toThread ? "Steer this step without interrupting…" : "Ask the captain about this step…"}
              className="min-h-9 min-w-0 flex-1 resize-none bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
            />
            <button
              type="submit"
              aria-label="Send"
              disabled={!text.trim()}
              className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-full bg-foreground text-background transition-opacity disabled:cursor-default disabled:opacity-30"
            >
              <ArrowUp className="size-3.5" />
            </button>
          </div>
        </form>
      </PopoverContent>
    </Popover>
  );
}

/* -------------------------------------------------------------------------- */
/* Flow card                                                                  */
/* -------------------------------------------------------------------------- */

export interface FlowCardProps {
  flow: Flow;
  captainId: string;
  expanded: boolean;
  onToggle: () => void;
  onOpenFlow?: (flow: Flow) => void;
  onOpenStep?: (flow: Flow, step: FlowStep) => void;
  onJumpToRequest?: (flow: Flow) => void;
}

export function FlowCard({
  flow,
  captainId,
  expanded,
  onToggle,
  onOpenFlow,
  onOpenStep,
  onJumpToRequest,
}: FlowCardProps): React.JSX.Element {
  const updateFlow = useUpdateFlow();
  const [message, setMessage] = React.useState<{ step: FlowStep; anchor: HTMLElement | null } | null>(null);
  const counts = flowCountParts(flow);
  const quote = flowRequestQuote(flow);
  const finished = flow.state !== "active";
  const by = flow.request.integration && flow.request.threadTitle ? flow.request.threadTitle : "You";
  const requestAt = flow.request.at ? formatRelativeTime(flow.request.at) : "";
  const setState = (state: "done" | "cancelled" | "active") =>
    updateFlow.mutate(
      { id: flow.id, patch: { state } },
      { onError: (err) => toast.error(err.message || "Update failed") },
    );

  return (
    <div
      data-slot="flow-card"
      data-flow={flow.code}
      data-expanded={expanded || undefined}
      className={cn(
        "group/flow flex flex-col rounded-lg border-[0.5px] border-border-1 bg-card/40 transition-colors",
        !expanded && "hover:bg-secondary/35",
      )}
    >
      {/* Header: title · code · age, then the quoted request, then the bar */}
      <div className="flex items-start gap-1 px-2.5 pt-2 pb-2">
        <button
          type="button"
          aria-expanded={expanded}
          onClick={onToggle}
          className="flex min-w-0 flex-1 cursor-pointer flex-col gap-1 text-left outline-none"
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <span className={cn("min-w-0 truncate text-label font-medium", finished ? "text-foreground/70" : "text-foreground")}>
              {flow.title}
            </span>
            <ChevronDown
              aria-hidden="true"
              className={cn("size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150", !expanded && "-rotate-90")}
            />
            <span className="ml-auto flex shrink-0 items-center gap-1.5 text-micro text-muted-foreground-3 tabular-nums">
              <span className="font-mono text-[10.5px]">{flow.code}</span>
              <span>{formatRelativeTime(flow.lastActivityAt)}</span>
            </span>
          </span>
          {flow.summary && expanded && (
            <span className="text-caption text-muted-foreground-1 line-clamp-2">{flow.summary}</span>
          )}
          <span className="flex min-w-0 items-center gap-2">
            <FlowProgressBar flow={flow} />
            <span className="flex shrink-0 items-center text-micro text-muted-foreground-2 tabular-nums">
              <NumberRoll value={flow.progress.done + (flow.progress.skipped ?? 0)} className="tabular-nums" />
              <span>/{flow.progress.total}</span>
            </span>
          </span>
          {(counts.length > 0 || finished || flow.complete) && (
            <span className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-2 tabular-nums">
              {finished ? (
                <span>{flow.state === "done" ? "Done" : "Cancelled"}{flow.closedAt ? ` · ${formatRelativeTime(flow.closedAt)}` : ""}</span>
              ) : counts.length > 0 ? (
                counts.map((part, i) => (
                  <React.Fragment key={part}>
                    {i > 0 && <span className="text-muted-foreground-3">·</span>}
                    <span className={cn(part.includes("needs you") && "font-medium text-destructive")}>{part}</span>
                  </React.Fragment>
                ))
              ) : (
                <span className="text-complete">All steps done · waiting for the captain to wrap up</span>
              )}
            </span>
          )}
        </button>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <button
                type="button"
                aria-label={`${flow.code} actions`}
                className="-mr-1 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 opacity-0 outline-none transition-opacity group-hover/flow:opacity-100 hover:bg-card-hover hover:text-foreground focus-visible:opacity-100 data-[popup-open]:opacity-100"
              />
            }
          >
            <MoreHorizontal className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-52 flat-overlay">
            {onOpenFlow && <DropdownMenuItem onClick={() => onOpenFlow(flow)}>Open as tab</DropdownMenuItem>}
            {onJumpToRequest && flow.request.threadId && (
              <DropdownMenuItem onClick={() => onJumpToRequest(flow)}>Go to the request</DropdownMenuItem>
            )}
            <DropdownMenuItem
              onClick={() => {
                void copyText(`ton flows show ${flow.code}`).then(() => toast.success("Copied"));
              }}
            >
              <Copy className="size-3.5" />
              Copy <span className="font-mono text-micro">ton flows show {flow.code}</span>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            {finished ? (
              <DropdownMenuItem onClick={() => setState("active")}>Reopen</DropdownMenuItem>
            ) : (
              <>
                <DropdownMenuItem onClick={() => setState("done")}>Mark done</DropdownMenuItem>
                <DropdownMenuItem onClick={() => setState("cancelled")}>Cancel flow</DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {quote && expanded && (
        <button
          type="button"
          onClick={onJumpToRequest && flow.request.threadId ? () => onJumpToRequest(flow) : undefined}
          disabled={!onJumpToRequest || !flow.request.threadId}
          title={flow.request.text}
          className="mx-2.5 mb-1.5 flex min-w-0 cursor-pointer items-start gap-1.5 rounded-md text-left text-caption text-muted-foreground-2 outline-none transition-colors hover:text-foreground disabled:cursor-default disabled:hover:text-muted-foreground-2"
        >
          <Quote aria-hidden="true" className="mt-0.5 size-3 shrink-0 -scale-x-100 text-muted-foreground-3" />
          <span className="min-w-0 flex-1 line-clamp-2">
            {quote.slice(1, -1)}
            <span className="text-muted-foreground-3">
              {" "}— {by}
              {requestAt && `, ${requestAt}`}
            </span>
          </span>
        </button>
      )}

      <CollapsibleGroup open={expanded}>
        <div className="border-t-[0.5px] border-border-1 px-1 pt-1 pb-1.5">
          <FlowLanes
            steps={flow.steps}
            windowed
            onOpenStep={onOpenStep ? (step) => onOpenStep(flow, step) : undefined}
            onMessageStep={finished ? undefined : (step, anchor) => setMessage({ step, anchor })}
          />
          {flow.steps.length === 0 && (
            <p className="px-1.5 py-2 text-caption text-muted-foreground-3">No steps drawn yet.</p>
          )}
        </div>
      </CollapsibleGroup>
      {message && (
        <StepMessagePopover
          flow={flow}
          step={message.step}
          captainId={captainId}
          anchor={message.anchor}
          onClose={() => setMessage(null)}
        />
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Section                                                                    */
/* -------------------------------------------------------------------------- */

const FINISHED_LIMIT = 3;

/** Same footprint as a loaded Flows section with one collapsed card. */
export function FlowsSectionSkeleton(): React.JSX.Element {
  return (
    <section data-section="flows" data-loading="true" aria-hidden="true" className="flex flex-col gap-1.5">
      <div className="flex h-8 shrink-0 items-center gap-1.5 rounded-lg bg-secondary/65 pr-1 pl-2.5">
        <Skeleton className="h-3 w-10 rounded-[3px]" />
        <Skeleton className="h-3 w-4 rounded-[3px]" />
      </div>
      <div className="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-border-1 px-2.5 pt-2 pb-2">
        <span className="flex items-center gap-2">
          <Skeleton className="h-3.5 w-2/5 rounded-[3px]" />
          <Skeleton className="ml-auto h-2.5 w-12 rounded-[3px]" />
        </span>
        <span className="flex items-center gap-2">
          <Skeleton className="h-1 flex-1 rounded-full" />
          <Skeleton className="h-2.5 w-6 rounded-[3px]" />
        </span>
        <Skeleton className="h-2.5 w-1/3 rounded-[3px]" />
      </div>
    </section>
  );
}

export interface FlowsSectionProps {
  captainId: string;
  onOpenFlow?: (flow: Flow) => void;
  onOpenStep?: (flow: Flow, step: FlowStep) => void;
  onJumpToRequest?: (flow: Flow) => void;
}

/**
 * The captain's flows, at the top of Overview. Hidden while the captain has never drawn one;
 * active flows first (needs-you on top), the newest expanded; finished flows behind a toggle.
 */
export function FlowsSection({ captainId, onOpenFlow, onOpenStep, onJumpToRequest }: FlowsSectionProps): React.JSX.Element | null {
  const query = useFlows({ captainId, state: "all", limit: 60 }, { retry: (n, err) => n < 2 && !/404/.test(err.message) });
  const [open, setOpen] = React.useState(true);
  const [showFinished, setShowFinished] = React.useState(false);
  // Expansion is the user's: the newest active flow starts open; toggles stick per flow.
  const [toggled, setToggled] = React.useState<Record<string, boolean>>({});

  const { active, finished } = React.useMemo(() => orderFlows(query.data ?? []), [query.data]);
  if (query.isLoading) return <FlowsSectionSkeleton />;
  if (query.error || (active.length === 0 && finished.length === 0)) return null;

  const defaultOpenId = active[0]?.id;
  const isExpanded = (f: Flow) => toggled[f.id] ?? f.id === defaultOpenId;
  const toggle = (f: Flow) => setToggled((prev) => ({ ...prev, [f.id]: !isExpanded(f) }));
  const visibleFinished = showFinished ? finished : [];
  const needsYou = active.reduce((n, f) => n + f.progress.needsYou, 0);

  return (
    <section data-section="flows" className="flex flex-col gap-1">
      <SectionHeader
        label="Flows"
        count={active.length}
        open={open}
        onToggle={() => setOpen((v) => !v)}
        actions={
          needsYou > 0 ? (
            <Tooltip>
              <TooltipTrigger
                render={<span className="mr-1.5 inline-flex items-center gap-1 text-micro font-medium text-destructive tabular-nums" />}
              >
                <span className="size-1.5 rounded-full bg-destructive" />
                {needsYou}
              </TooltipTrigger>
              <TooltipContent side="bottom">{needsYou === 1 ? "1 step needs you" : `${needsYou} steps need you`}</TooltipContent>
            </Tooltip>
          ) : undefined
        }
      />
      <CollapsibleGroup open={open}>
        <div className="flex flex-col gap-1.5 pt-0.5">
          {active.map((f) => (
            <FlowCard
              key={f.id}
              flow={f}
              captainId={captainId}
              expanded={isExpanded(f)}
              onToggle={() => toggle(f)}
              onOpenFlow={onOpenFlow}
              onOpenStep={onOpenStep}
              onJumpToRequest={onJumpToRequest}
            />
          ))}
          {active.length === 0 && (
            <p className="px-1.5 py-1 text-caption text-muted-foreground-3">No flow in progress.</p>
          )}
          {visibleFinished.slice(0, showFinished ? undefined : FINISHED_LIMIT).map((f) => (
            <FlowCard
              key={f.id}
              flow={f}
              captainId={captainId}
              expanded={toggled[f.id] ?? false}
              onToggle={() => setToggled((prev) => ({ ...prev, [f.id]: !(prev[f.id] ?? false) }))}
              onOpenFlow={onOpenFlow}
              onOpenStep={onOpenStep}
              onJumpToRequest={onJumpToRequest}
            />
          ))}
          {finished.length > 0 && (
            <button
              type="button"
              onClick={() => setShowFinished((v) => !v)}
              className="w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 tabular-nums transition-colors hover:bg-secondary hover:text-foreground"
            >
              {showFinished ? "Hide finished" : `Show ${finished.length} finished`}
            </button>
          )}
        </div>
      </CollapsibleGroup>
    </section>
  );
}
