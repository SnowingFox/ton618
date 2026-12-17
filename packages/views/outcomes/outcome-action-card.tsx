import * as React from "react";
import { Check, Flag, Repeat, Target } from "lucide-react";
import {
  useOutcomeAction,
  useOutcomeRequest,
  useCompleteOutcome,
  type Outcome,
  type OutcomeRequestView,
} from "@ton618/core";
import { Button, DotGridLoader, PropertyChip, Skeleton, cn, toast } from "@ton618/ui";
import { BudgetDecisionControls } from "./budget-decision";
import {
  formatBudgetShape,
  formatMetricNumber,
  formatMetricValue,
  metricUnitSuffix,
  outcomeKindLabel,
} from "./outcome-model";

/**
 * A decision card in a captain's transcript (TON-169): Track goal / Dismiss for a proposed
 * outcome, Goal and budget, or Ready to complete. Its state lives on the server; the buttons call
 * the outcome API and the card turns into a quiet record once decided. People who may only view
 * the captain see the card without buttons.
 */
export function OutcomeActionCard({
  entityId,
  requestId,
  kind,
}: {
  entityId: string;
  requestId: string;
  kind: string;
}): React.JSX.Element {
  const q = useOutcomeRequest(entityId, requestId, { refetchOnWindowFocus: false });
  if (!q.data) {
    return (
      <CardShell>
        <div className="flex flex-col gap-2" aria-hidden="true">
          <Skeleton className="h-4 w-56 rounded-[3px]" />
          <Skeleton className="h-3.5 w-14 rounded-[3px]" />
          <Skeleton className="h-7 w-24 rounded-[3px]" />
        </div>
      </CardShell>
    );
  }
  const { request, outcome } = q.data;
  switch (request.kind || kind) {
    case "track":
      return <TrackCard request={request} outcome={outcome} />;
    case "budget":
      return <BudgetCard request={request} outcome={outcome} />;
    case "complete":
      return <CompleteCard request={request} outcome={outcome} />;
    default:
      return <CardShell title={outcome.title}>{null}</CardShell>;
  }
}

function CardShell({
  title,
  aside,
  decided,
  quiet = false,
  children,
  footer,
}: {
  title?: React.ReactNode;
  /** Beside the title, right-aligned (the goal kind chip). */
  aside?: React.ReactNode;
  decided?: "accepted" | "declined" | null;
  /** A replaced request: kept for the record, dimmed. */
  quiet?: boolean;
  children?: React.ReactNode;
  footer?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div
      data-slot="outcome-action-card"
      data-decided={decided ?? undefined}
      className={cn(
        "flex w-full max-w-[520px] flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-3.5",
        quiet && "opacity-60",
      )}
    >
      {title && (
        <div className="flex items-start gap-2">
          <span className="min-w-0 flex-1 text-label font-medium text-foreground">{title}</span>
          {aside}
          {decided === "accepted" && <Check className="mt-0.5 size-(--icon-sm) shrink-0 text-[var(--chart-6)]" aria-label="Accepted" />}
          {decided === "declined" && <span className="shrink-0 text-caption text-muted-foreground-3">Dismissed</span>}
        </div>
      )}
      {children}
      {footer}
    </div>
  );
}

/** The goal kind as one quiet chip ("One-time" / "Ongoing"). */
export function OutcomeKindChip({ kind, className }: { kind: Outcome["kind"] | string | undefined; className?: string }): React.JSX.Element {
  const ongoing = kind === "ongoing";
  return (
    <PropertyChip className={cn("-my-1 shrink-0", className)}>
      {ongoing ? <Repeat className="text-muted-foreground-2" /> : <Flag className="text-muted-foreground-2" />}
      {outcomeKindLabel(kind)}
    </PropertyChip>
  );
}

function Figure({ label, value, unit }: { label: string; value: string; unit?: string }): React.JSX.Element {
  return (
    <div className="flex flex-col gap-0.5">
      <span className="text-caption text-muted-foreground-2">{label}</span>
      <span className="flex items-baseline gap-1.5">
        <span className="text-[22px] leading-7 font-medium tracking-[-0.01em] text-foreground tabular-nums">{value}</span>
        {unit && <span className="text-label text-muted-foreground-2">{unit}</span>}
      </span>
    </div>
  );
}

const num = (v: unknown): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);

function useDecide(): { busy: string | null; run: (key: string, p: Promise<unknown>) => void } {
  const [busy, setBusy] = React.useState<string | null>(null);
  const run = React.useCallback((key: string, p: Promise<unknown>) => {
    setBusy(key);
    p.catch((err: Error) => toast.error(err.message || "That didn't work")).finally(() => setBusy(null));
  }, []);
  return { busy, run };
}

function decidedState(r: OutcomeRequestView): "accepted" | "declined" | null {
  return r.state === "accepted" ? "accepted" : r.state === "declined" ? "declined" : null;
}

function TrackCard({ request, outcome }: { request: OutcomeRequestView; outcome: Outcome }): React.JSX.Element {
  const act = useOutcomeAction();
  const { busy, run } = useDecide();
  const decided = decidedState(request);
  const baseline = num(request.payload.baseline) ?? outcome.baseline ?? undefined;
  const target = num(request.payload.target) ?? outcome.target ?? undefined;
  const suffix = metricUnitSuffix(outcome.unit);
  const oneTime = num(request.payload.oneTimeUsd);
  const recurring = num(request.payload.recurringUsd);
  const pending = request.state === "pending";
  const canManage = outcome.canManage !== false;
  const kind = typeof request.payload.kind === "string" && request.payload.kind ? request.payload.kind : outcome.kind;
  return (
    <CardShell
      title={
        <span className="inline-flex items-center gap-1.5">
          <Target className="size-(--icon-sm) text-muted-foreground-2" />
          Track outcome: {outcome.metric}
        </span>
      }
      aside={<OutcomeKindChip kind={kind} />}
      decided={decided}
      footer={
        pending && canManage ? (
          <div className="flex items-center gap-1.5">
            <Button variant="outline" size="sm" disabled={busy !== null} onClick={() => run("track", act.mutateAsync({ id: outcome.id, action: "track" }))}>
              {busy === "track" && <DotGridLoader size={9} label="Tracking" />}
              Track goal
            </Button>
            <Button variant="ghost" size="sm" disabled={busy !== null} onClick={() => run("dismiss", act.mutateAsync({ id: outcome.id, action: "dismiss" }))}>
              Dismiss
            </Button>
          </div>
        ) : pending ? (
          <span className="text-caption text-muted-foreground-3">Waiting for the captain's owner</span>
        ) : request.decidedByName ? (
          <span className="text-caption text-muted-foreground-3">
            {decided === "accepted" ? "Tracked" : "Dismissed"} by {request.decidedByName}
          </span>
        ) : null
      }
    >
      <div className="flex flex-wrap gap-x-8 gap-y-2">
        {baseline != null ? (
          <Figure label="Baseline" value={formatMetricNumber(baseline)} unit={suffix} />
        ) : (
          <div className="flex flex-col gap-0.5">
            <span className="text-caption text-muted-foreground-2">Baseline</span>
            <span className="flex h-7 items-center gap-1.5 text-label text-muted-foreground-2">
              <DotGridLoader size={9} intervalMs={260} label="Measuring" className="text-foreground/55" />
              Measuring baseline
            </span>
          </div>
        )}
        {target != null && <Figure label="Target" value={formatMetricNumber(target)} unit={suffix} />}
      </div>
      {(oneTime || recurring || outcome.cadence) && (
        <span className="text-caption text-muted-foreground-2">
          {oneTime || recurring ? `Suggested budget ${formatBudgetShape(oneTime ?? 0, recurring, String(request.payload.recurringPeriod ?? ""))}` : ""}
          {(oneTime || recurring) && outcome.cadence ? " · " : ""}
          {outcome.cadence ? `checks ${outcome.cadence}` : ""}
        </span>
      )}
    </CardShell>
  );
}

function BudgetCard({ request, outcome }: { request: OutcomeRequestView; outcome: Outcome }): React.JSX.Element {
  const decided = decidedState(request);
  const pending = request.state === "pending";
  const canManage = outcome.canManage !== false;
  const askedOneTime = num(request.payload.oneTimeUsd) ?? 0;
  const askedRecurring = num(request.payload.recurringUsd);
  const oneTime = num(request.decision?.oneTimeUsd) ?? askedOneTime;
  const recurring = request.decision ? num(request.decision.recurringUsd) ?? askedRecurring : askedRecurring;
  const period = String(request.payload.recurringPeriod ?? "");
  const reason = typeof request.payload.reason === "string" ? request.payload.reason : "";
  const note = typeof request.decision?.note === "string" ? request.decision.note : "";
  const changed = decided === "accepted" && (oneTime !== askedOneTime || (askedRecurring ?? 0) !== (recurring ?? 0));
  const target = num(request.payload.target) ?? outcome.target ?? undefined;
  return (
    <CardShell
      title={outcome.budget.approved && !decided ? "More budget" : "Goal and budget"}
      decided={decided === "declined" ? null : decided}
      quiet={request.decidedByName === "superseded"}
      footer={
        pending && canManage ? (
          <BudgetDecisionControls
            outcome={outcome}
            ask={{ oneTimeUsd: askedOneTime, recurringUsd: askedRecurring, recurringPeriod: period }}
            className="flex-row-reverse justify-end"
          />
        ) : pending ? (
          <span className="text-caption text-muted-foreground-3">Waiting for the captain's owner</span>
        ) : request.decidedByName === "superseded" ? (
          <span className="text-caption text-muted-foreground-3">Replaced by a newer request</span>
        ) : (
          <span data-slot="budget-decided-line" className="text-caption text-muted-foreground-3">
            {budgetDecidedLine({
              approved: decided === "accepted",
              granted: changed ? formatBudgetShape(oneTime, recurring, period) : null,
              asked: formatBudgetShape(askedOneTime, askedRecurring, period),
              requester: request.fromName,
              decider: request.decidedByName,
              note,
            })}
          </span>
        )
      }
    >
      <div className="flex flex-wrap gap-x-8 gap-y-2">
        {target != null && (
          <div className="flex flex-col gap-0.5">
            <span className="text-caption text-muted-foreground-2">Goal</span>
            <span className="flex items-baseline gap-1.5">
              <span className="text-[22px] leading-7 font-medium tracking-[-0.01em] text-foreground tabular-nums">
                {formatMetricValue(target, outcome.unit)}
              </span>
              <span className="truncate text-label text-muted-foreground-2">{outcome.metric}</span>
            </span>
          </div>
        )}
        <Figure label={recurring ? "Lifetime + recurring" : "Lifetime"} value={formatBudgetShape(oneTime, recurring, period)} />
      </div>
      {reason && <span className="text-caption text-muted-foreground-2">{reason}</span>}
    </CardShell>
  );
}

/**
 * The decided budget card's one line, attributing the ask to the requester (the captain) and the
 * decision to the person (TON-181): "Approved $40 + $5/mo of $80 + $10/mo asked by Release
 * captain · Alex Kim: “note”"; "Approved by Alex Kim"; "Declined by Alex Kim: “note”".
 */
export function budgetDecidedLine({
  approved,
  granted,
  asked,
  requester,
  decider,
  note,
}: {
  approved: boolean;
  /** What was granted when it differs from the ask (null: the full amount). */
  granted: string | null;
  asked: string;
  requester?: string;
  decider?: string;
  note?: string;
}): string {
  const quoted = note ? `“${note}”` : "";
  const verb = approved ? "Approved" : "Declined";
  if (approved && granted) {
    const ask = `${verb} ${granted} of ${asked} asked${requester ? ` by ${requester}` : ""}`;
    const who = [decider, quoted].filter(Boolean).join(": ");
    return who ? `${ask} · ${who}` : ask;
  }
  const head = decider ? `${verb} by ${decider}` : verb;
  return quoted ? `${head}: ${quoted}` : head;
}

function CompleteCard({ request, outcome }: { request: OutcomeRequestView; outcome: Outcome }): React.JSX.Element {
  const complete = useCompleteOutcome();
  const act = useOutcomeAction();
  const { busy, run } = useDecide();
  const decided = decidedState(request);
  const pending = request.state === "pending";
  const canManage = outcome.canManage !== false;
  const summary = typeof request.payload.summary === "string" ? request.payload.summary : "";
  const evidence = Array.isArray(request.payload.evidence) ? (request.payload.evidence as unknown[]).filter((e): e is string => typeof e === "string") : [];
  // Posted by the server when a one-time goal reached its target (TON-179); the captain writes
  // the report into it. Until then Complete closes it with the numbers as the report.
  const atTarget = request.payload.auto === true;
  const writing = pending && atTarget && !summary.trim();
  const report =
    summary.trim() ||
    `${outcome.metric}: ${formatMetricValue(outcome.baseline, outcome.unit)} → ${formatMetricValue(outcome.current, outcome.unit)} (target ${formatMetricValue(outcome.target, outcome.unit)}).`;
  return (
    <CardShell
      title={atTarget ? "Target met · ready to complete" : "Ready to complete"}
      decided={decided === "declined" ? null : decided}
      footer={
        pending && canManage ? (
          <div className="flex items-center gap-1.5">
            <Button
              variant="outline"
              size="sm"
              disabled={busy !== null}
              onClick={() => run("complete", complete.mutateAsync({ id: outcome.id, input: { summary: report, evidence } }))}
            >
              {busy === "complete" && <DotGridLoader size={9} label="Completing" />}
              Complete
            </Button>
            <Button variant="ghost" size="sm" disabled={busy !== null} onClick={() => run("keep", act.mutateAsync({ id: outcome.id, action: "resume" }))}>
              Keep monitoring
            </Button>
          </div>
        ) : !pending ? (
          <span className="text-caption text-muted-foreground-3">
            {decided === "accepted" ? "Completed" : "Kept monitoring"}
            {request.decidedByName ? ` · ${request.decidedByName}` : ""}
          </span>
        ) : null
      }
    >
      <div className="flex flex-wrap gap-x-8 gap-y-2">
        <Figure label="Baseline" value={formatMetricValue(outcome.baseline, outcome.unit)} />
        <Figure label="Now" value={formatMetricValue(outcome.current, outcome.unit)} />
        {outcome.progress != null && <Figure label="Of the way" value={`${Math.round(outcome.progress * 100)}%`} />}
      </div>
      {summary && <p className={cn("text-caption whitespace-pre-wrap text-muted-foreground-1")}>{summary}</p>}
      {writing && (
        <span className="flex items-center gap-1.5 text-caption text-muted-foreground-2">
          <DotGridLoader size={9} intervalMs={260} label="Writing" className="text-foreground/55" />
          The captain is writing the acceptance report
        </span>
      )}
      {evidence.length > 0 && (
        <ul className="flex flex-col gap-0.5 text-caption text-muted-foreground-2">
          {evidence.map((e) => (
            <li key={e} className="truncate">
              · {e}
            </li>
          ))}
        </ul>
      )}
    </CardShell>
  );
}
