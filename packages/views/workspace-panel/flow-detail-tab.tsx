import * as React from "react";
import { Quote, X } from "lucide-react";
import { useFlow, type Flow, type FlowEvent, type FlowStep } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { FlowLanes } from "./flow-lanes";
import { flowCountParts, flowDoneLabel, flowStatusMeta } from "./flow-model";
import { FlowProgressBar } from "./flows-section";
import { PanelIconButton } from "./issue-primitives";

/** Human line for one timeline entry (actor rendered separately). */
export function describeFlowEvent(ev: FlowEvent): string {
  const step = ev.stepKey ? `“${ev.stepKey}”` : "";
  switch (ev.kind) {
    case "created":
      return "drew the flow";
    case "renamed":
      return `renamed it to “${ev.to ?? ""}”`;
    case "summary":
      return `noted: ${ev.to ?? ""}`;
    case "state_changed":
      return ev.to === "done" ? "closed it as done" : ev.to === "cancelled" ? "cancelled it" : "reopened it";
    case "step_added":
      return `added step ${step}`;
    case "step_removed":
      return `removed step ${step}`;
    case "step_renamed":
      return `renamed ${step} to “${ev.to ?? ""}”`;
    case "step_status": {
      const to = ev.to && ev.to !== "auto" ? flowStatusMeta(ev.to).label.toLowerCase() : "automatic";
      return `marked ${step} ${to}`;
    }
    case "step_note":
      return `on ${step}: ${ev.to ?? ""}`;
    case "step_linked":
      return ev.to ? `linked ${step} to ${ev.to}` : `unlinked ${ev.from ?? ""} from ${step}`;
    case "step_deps":
      return ev.to ? `${step} now waits on ${ev.to.split(",").join(", ")}` : `${step} no longer waits`;
    default:
      return String(ev.kind);
  }
}

function actorLabel(ev: FlowEvent): string {
  if (ev.actorKind === "user") return ev.actorName || "You";
  return ev.actorName || (ev.actorKind === "system" ? "ton618" : "Agent");
}

function FlowDetailSkeleton() {
  return (
    <div className="flex flex-col gap-3 px-3 py-3" aria-hidden="true">
      <Skeleton className="h-4 w-1/2 rounded-[3px]" />
      <Skeleton className="h-3 w-4/5 rounded-[3px]" />
      <Skeleton className="h-1 w-full rounded-full" />
      {Array.from({ length: 4 }, (_, i) => (
        <div key={i} className="flex items-center gap-2" style={{ height: 44 }}>
          <Skeleton className="size-3.5 rounded-full" />
          <div className="flex flex-1 flex-col gap-1.5">
            <Skeleton className="h-3 w-2/5 rounded-[3px]" />
            <Skeleton className="h-2.5 w-1/4 rounded-[3px]" />
          </div>
        </div>
      ))}
    </div>
  );
}

export interface FlowDetailTabProps {
  flowIdOrCode: string;
  onClose: () => void;
  onOpenStep?: (flow: Flow, step: FlowStep) => void;
  onJumpToRequest?: (flow: Flow) => void;
}

/** A flow as its own panel tab: request, full graph (never folded) and its timeline. */
const EVENTS_LIMIT = 12;

export function FlowDetailTab({ flowIdOrCode, onClose, onOpenStep, onJumpToRequest }: FlowDetailTabProps): React.JSX.Element {
  const query = useFlow(flowIdOrCode);
  const [showAllEvents, setShowAllEvents] = React.useState(false);
  const detail = query.data;
  if (!detail) {
    if (query.error) {
      return (
        <div className="px-3 py-6 text-center text-caption text-muted-foreground-2">
          Couldn't load this flow. {query.error.message}
        </div>
      );
    }
    return <FlowDetailSkeleton />;
  }
  const { flow, events } = detail;
  const counts = flowCountParts(flow);
  return (
    <div data-slot="flow-detail-tab" className="min-h-0 flex-1 overflow-y-auto">
      <div className="flex flex-col gap-3 px-3 py-3">
        <div className="flex items-start gap-2">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="flex items-center gap-2 text-micro text-muted-foreground-3 tabular-nums">
              <span className="font-mono text-[10.5px]">{flow.code}</span>
              <span>·</span>
              <span>{flow.state === "active" ? `updated ${formatRelativeTime(flow.lastActivityAt)}` : flow.state === "done" ? "Done" : "Cancelled"}</span>
            </span>
            <h2 className="text-[15px] leading-5 font-semibold text-foreground">{flow.title}</h2>
            {flow.summary && <p className="text-caption text-muted-foreground-1">{flow.summary}</p>}
          </div>
          <PanelIconButton aria-label="Close flow tab" onClick={onClose}>
            <X />
          </PanelIconButton>
        </div>

        {flow.request.text && (
          <button
            type="button"
            disabled={!onJumpToRequest || !flow.request.threadId}
            onClick={() => onJumpToRequest?.(flow)}
            className="flex cursor-pointer items-start gap-2 rounded-lg bg-secondary/50 px-2.5 py-2 text-left outline-none transition-colors hover:bg-secondary/80 disabled:cursor-default"
          >
            <Quote aria-hidden="true" className="mt-0.5 size-3.5 shrink-0 -scale-x-100 text-muted-foreground-3" />
            <span className="flex min-w-0 flex-col gap-1">
              <span className="text-caption whitespace-pre-wrap text-foreground/90">{flow.request.text}</span>
              <span className="text-micro text-muted-foreground-3">
                {flow.request.integration && flow.request.threadTitle ? `via ${flow.request.threadTitle}` : "You"}
                {flow.request.at ? ` · ${formatRelativeTime(flow.request.at)}` : ""}
                {onJumpToRequest && flow.request.threadId ? " · go to message" : ""}
              </span>
            </span>
          </button>
        )}

        <div className="flex flex-col gap-1">
          <span className="flex items-center gap-2">
            <FlowProgressBar flow={flow} />
            <span className="shrink-0 text-micro text-muted-foreground-2 tabular-nums">{flowDoneLabel(flow)}</span>
          </span>
          {counts.length > 0 && (
            <span className="text-micro text-muted-foreground-2 tabular-nums">{counts.join(" · ")}</span>
          )}
        </div>

        <FlowLanes
          steps={flow.steps}
          onOpenStep={onOpenStep ? (step) => onOpenStep(flow, step) : undefined}
          className="-mx-1"
        />

        <div className="flex flex-col gap-1 border-t-[0.5px] border-border-1 pt-3">
          <span className="px-0.5 text-caption font-medium text-foreground">Activity</span>
          <ol className="flex flex-col">
            {[...events].reverse().slice(0, showAllEvents ? undefined : EVENTS_LIMIT).map((ev) => (
              <li
                key={ev.id}
                data-slot="flow-event-row"
                className="flex min-h-6 items-baseline gap-1 px-0.5 py-0.5 text-caption leading-4 text-muted-foreground-2"
              >
                <span className={cn("shrink-0 font-medium text-foreground/90", ev.actorKind === "user" && "text-foreground")}>
                  {actorLabel(ev)}
                </span>
                <span className="min-w-0 flex-1 truncate" title={describeFlowEvent(ev)}>
                  {describeFlowEvent(ev)}
                </span>
                <span className="shrink-0 text-muted-foreground-3 tabular-nums">{formatRelativeTime(ev.createdAt)}</span>
              </li>
            ))}
          </ol>
          {events.length > EVENTS_LIMIT && (
            <button
              type="button"
              onClick={() => setShowAllEvents((v) => !v)}
              className="w-fit cursor-pointer rounded-md px-1.5 py-1 text-micro font-medium text-muted-foreground-2 tabular-nums transition-colors hover:bg-secondary hover:text-foreground"
            >
              {showAllEvents ? "Show less" : `Show all ${events.length}`}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
