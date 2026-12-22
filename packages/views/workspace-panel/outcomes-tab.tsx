import * as React from "react";
import { ChevronLeft, ChevronRight, Target } from "lucide-react";
import { isOpenOutcome, useOutcome, useOutcomes, type Outcome } from "@ton618/core";
import { Pressable, Button, Skeleton, cn } from "@ton618/ui";
import { OutcomeCard, OutcomeCardSkeleton } from "../outcomes/outcome-card";
import { OutcomeDetailSkeleton, OutcomeDetailView } from "../outcomes/outcome-detail";
import { useOutcomeActionHandler } from "../outcomes/outcome-actions";
import { NewOutcomeDialog } from "../outcomes/new-outcome-dialog";
import { useOutcomeRange } from "../outcomes/use-outcome-range";
import {
  formatMetricValue,
  formatUsd,
  formatWeekChange,
  isTowardTarget,
  outcomeNeedsYou,
  outcomeStatusMeta,
  sortOutcomes,
  formatBudgetSpent,
} from "../outcomes/outcome-model";
import { StatusDot } from "../outcomes/outcome-card";
import type { IssueTabRef } from "./workspace-panel-store";
import { SECTION_BAR_INTERACTIVE } from "./section-bar";

export function useCaptainOutcomes(captainId: string, enabled = true, includeClosed = true) {
  const activeQuery = useOutcomes(
    { captainId, status: "active" },
    { enabled: enabled && Boolean(captainId) },
  );
  const closedQuery = useOutcomes(
    { captainId, status: "closed" },
    { enabled: enabled && includeClosed && Boolean(captainId) },
  );
  const open = React.useMemo(
    () => sortOutcomes((activeQuery.data ?? []).filter((o) => isOpenOutcome(o.status) && o.status !== "proposed")),
    [activeQuery.data],
  );
  const closed = React.useMemo(
    () => (includeClosed ? sortOutcomes((closedQuery.data ?? []).filter((o) => !isOpenOutcome(o.status))) : []),
    [closedQuery.data, includeClosed],
  );
  const list = React.useMemo(() => [...open, ...closed], [open, closed]);
  return { query: activeQuery, closedQuery, list, open, closed };
}

/**
 * The captain's Outcomes tab: every open outcome as a card, earlier ones below,
 * and the detail view in place when a card is opened.
 */
export function OutcomesTab({
  captainId,
  focus,
  onFocus,
  onNavigateThread,
  onOpenIssue,
}: {
  captainId: string;
  /** Outcome (id or code) open in the detail view; null = the list. */
  focus: string | null;
  onFocus: (ref: string | null) => void;
  onNavigateThread?: (threadId: string) => void;
  onOpenIssue?: (issue: IssueTabRef) => void;
}): React.JSX.Element {
  const { query, closedQuery, open, closed } = useCaptainOutcomes(captainId, true, true);
  const [creating, setCreating] = React.useState(false);

  if (focus) {
    return (
      <div data-slot="outcomes-tab" className="flex flex-col px-3 py-3">
        <PanelOutcomeDetail
          refId={focus}
          onBack={() => onFocus(null)}
          onNavigateThread={onNavigateThread}
          onOpenIssue={onOpenIssue}
        />
      </div>
    );
  }

  const dialog = <NewOutcomeDialog open={creating} onOpenChange={setCreating} captainId={captainId} />;
  const trackButton = (
    <Button size="sm" variant="ghost" onClick={() => setCreating(true)} data-slot="outcomes-track-goal">
      <Target aria-hidden />
      Track a goal
    </Button>
  );

  if (!query.isLoading && !closedQuery.isLoading && open.length === 0 && closed.length === 0) {
    // One quiet line and a way in (TON-176): the tab is resident, so it is often empty.
    return (
      <div data-slot="outcomes-tab" data-empty="true" className="flex flex-col items-center gap-2 px-8 pt-16 text-center">
        <span className="text-caption text-muted-foreground-2">No outcome yet. Give this captain a number to move.</span>
        {trackButton}
        {dialog}
      </div>
    );
  }

  const showSkeleton = query.isLoading || (open.length === 0 && closedQuery.isLoading);

  return (
    <div data-slot="outcomes-tab" className="flex flex-col gap-4 px-3 py-3">
      <div className="flex min-h-7 items-center justify-between gap-2 px-0.5">
        <h2 className="text-[15px] leading-6 font-semibold text-foreground">Outcomes</h2>
        {!showSkeleton && trackButton}
      </div>
      {showSkeleton ? (
        <OutcomeCardSkeleton />
      ) : (
        <>
          {open.map((o) => (
            <OutcomeCard key={o.id} outcome={o} showCaptain={false} onOpen={(x) => onFocus(x.code || x.id)} />
          ))}
          {closed.length > 0 && (
            <div className="flex flex-col gap-2">
              <span className="px-0.5 text-caption font-medium text-muted-foreground-2">Earlier</span>
              <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
                {closed.map((o) => (
                  <OutcomeRow key={o.id} outcome={o} onOpen={() => onFocus(o.code || o.id)} />
                ))}
              </div>
            </div>
          )}
        </>
      )}
      {dialog}
    </div>
  );
}

function PanelOutcomeDetail({
  refId,
  onBack,
  onNavigateThread,
  onOpenIssue,
}: {
  refId: string;
  onBack: () => void;
  onNavigateThread?: (threadId: string) => void;
  onOpenIssue?: (issue: IssueTabRef) => void;
}): React.JSX.Element {
  const detail = useOutcome(refId);
  const { onAction, pending, dialogs } = useOutcomeActionHandler(detail.data?.outcome);
  const [range, setRange] = useOutcomeRange();
  const back = (
    <Pressable
      type="button"
      onClick={onBack}
      className="inline-flex w-fit cursor-pointer items-center gap-1 rounded-md py-0.5 pr-1.5 text-caption text-muted-foreground-2 outline-none transition-colors duration-100 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
    >
      <ChevronLeft className="size-3.5" />
      Outcomes
    </Pressable>
  );
  if (!detail.data) {
    return (
      <div className="flex flex-col gap-3">
        {back}
        {detail.error ? <span className="text-caption text-muted-foreground-2">Outcome not found</span> : <OutcomeDetailSkeleton />}
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      {back}
      <OutcomeDetailView
        outcome={detail.data.outcome}
        readings={detail.data.readings}
        events={detail.data.events}
        onAction={onAction}
        pendingAction={pending}
        inlineActions
        range={range}
        onRangeChange={setRange}
        onNavigateThread={onNavigateThread}
        onOpenIssue={onOpenIssue}
      />
      {dialogs}
    </div>
  );
}

function OutcomeRow({ outcome, onOpen }: { outcome: Outcome; onOpen: () => void }): React.JSX.Element {
  const status = outcomeStatusMeta(outcome.status);
  return (
    <Pressable
      type="button"
      onClick={onOpen}
      className="flex min-w-0 cursor-pointer items-center gap-2.5 px-3.5 py-2.5 text-left outline-none transition-colors hover:bg-card-hover"
    >
      <StatusDot tone={status.tone} />
      <span className="min-w-0 flex-1 truncate text-label text-foreground">{outcome.metric}</span>
      <span className="shrink-0 text-caption text-muted-foreground-1 tabular-nums">
        {formatMetricValue(outcome.current, outcome.unit)}
      </span>
      <span className="shrink-0 text-micro text-muted-foreground-3">{status.label}</span>
    </Pressable>
  );
}

/**
 * Overview summary: one quiet row per open outcome (metric, value, weekly change, plan/budget)
 * that opens the Outcomes tab. Hidden when there is no open outcome.
 */
/** "4/5 plan · 1 needs you": done (or skipped) items over all items; null without a plan. */
export function planProgress(tasks: readonly Outcome["tasks"][number][]): { done: number; total: number; needsYou: number } | null {
  if (tasks.length === 0) return null;
  let done = 0;
  let needsYou = 0;
  for (const t of tasks) {
    if (t.status === "done" || t.status === "cancelled") done++;
    if (t.status === "needs_you") needsYou++;
  }
  return { done, total: tasks.length, needsYou };
}

export function OutcomesSummaryRow({
  captainId,
  onOpen,
}: {
  captainId: string;
  onOpen: (ref?: string) => void;
}): React.JSX.Element | null {
  const { query, open } = useCaptainOutcomes(captainId, true, false);
  if (query.error || (!query.isLoading && open.length === 0)) return null;
  return <OutcomesOverviewList outcomes={open} isLoading={query.isLoading} onOpen={onOpen} />;
}

export function OutcomesOverviewList({
  outcomes,
  isLoading = false,
  onOpen,
}: {
  outcomes: readonly Outcome[];
  isLoading?: boolean;
  onOpen: (ref?: string) => void;
}): React.JSX.Element | null {
  if (!isLoading && outcomes.length === 0) return null;
  return (
    <section data-slot="outcomes-overview" className="flex flex-col gap-0.5">
      <Pressable
        type="button"
        onClick={() => onOpen()}
        className={cn("group/sect flex h-8 w-full shrink-0 cursor-pointer items-center gap-2 rounded-lg pr-1 pl-2.5 text-left text-label font-medium text-foreground transition-colors", SECTION_BAR_INTERACTIVE)}
      >
        <Target className="size-3.5 shrink-0 text-muted-foreground-2" />
        {outcomes.length > 1 ? "Outcomes" : "Outcome"}
        {outcomes.length > 1 && (
          <span className="text-caption font-normal text-muted-foreground-3 tabular-nums">
            {outcomes.length}
          </span>
        )}
        <ChevronRight className="ml-auto size-3.5 shrink-0 text-muted-foreground-2" />
      </Pressable>
      {isLoading ? (
        <div className="flex h-[52px] items-center gap-3 px-2.5" aria-hidden="true">
          <Skeleton className="h-4 w-40 rounded-[3px]" />
          <Skeleton className="ml-auto h-4 w-16 rounded-[3px]" />
        </div>
      ) : (
        outcomes.map((o) => {
          const change = formatWeekChange(o.weekChange, o.unit);
          const toward = o.weekChange != null && isTowardTarget(o.weekChange, o.direction);
          const needsYou = outcomeNeedsYou(o);
          const plan = planProgress(o.tasks);
          return (
            <Pressable
              key={o.id}
              type="button"
              onClick={() => onOpen(o.code || o.id)}
              data-outcome={o.code}
              className="flex min-h-[52px] w-full min-w-0 cursor-pointer flex-col justify-center gap-0.5 rounded-md px-2.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50"
            >
              <span className="flex min-w-0 items-baseline gap-2">
                <span className="min-w-0 truncate text-label text-foreground">{o.metric}</span>
                <span className="ml-auto shrink-0 text-label font-medium text-foreground tabular-nums">
                  {formatMetricValue(o.current, o.unit)}
                </span>
                {o.target != null && (
                  <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">
                    → {formatMetricValue(o.target, o.unit)}
                  </span>
                )}
              </span>
              <span className="flex min-w-0 items-center gap-2 text-caption text-muted-foreground-2 tabular-nums">
                <span className={cn("inline-flex items-center gap-1.5", needsYou && "font-medium text-foreground")}>
                  <StatusDot tone={outcomeStatusMeta(o.status).tone} needsYou={needsYou} />
                  {outcomeStatusMeta(o.status).label}
                </span>
                {change && (
                  <span className={cn(toward ? "text-[var(--chart-6)]" : "")}>
                    {change.arrow} {change.text}
                  </span>
                )}
                {plan && (
                  <span data-slot="outcome-plan-progress" className="ml-auto shrink-0">
                    {plan.done}/{plan.total} plan
                    {plan.needsYou > 0 && <span className="text-foreground"> · {plan.needsYou} needs you</span>}
                  </span>
                )}
                {!plan && o.budget.approved && (
                  <span className="ml-auto shrink-0">{formatBudgetSpent(o.budget).text}</span>
                )}
              </span>
            </Pressable>
          );
        })
      )}
    </section>
  );
}

export interface OutcomeDecision {
  requestId?: string;
  key: string;
  code: string;
  title: string;
  kind: "approve" | "track" | "budget" | "paused" | "complete";
  /** The decision's card in the captain's chat, when known (Needs you scrolls to it). */
  card?: { threadId: string; turnId: string };
}

/** Decisions the owner owes on this captain's active (open + proposed) outcomes (BotOverview "Needs you"). */
export function useOutcomeDecisions(captainId: string): OutcomeDecision[] {
  // status=active (uncapped open + proposed): completed/stopped history never crowds out active
  // goals or pending owner decisions (TON-336).
  const query = useOutcomes({ captainId, status: "active" }, { enabled: Boolean(captainId) });
  return React.useMemo(() => outcomeDecisions(query.data ?? []), [query.data]);
}

/** The decisions the owner owes on these outcomes (pure; used by BotOverview's Needs you). */
export function outcomeDecisions(list: readonly Outcome[]): OutcomeDecision[] {
  const out: OutcomeDecision[] = [];
  for (const o of list) {
    if (o.canManage === false) continue;
    const approval = o.pendingApproval;
    if (approval || o.status === "proposed") {
      const cardThread = approval?.threadId || o.proposedThreadId;
      const cardTurn = approval?.turnId || o.proposedTurnId;
      out.push({
        key: `${o.id}:approve`,
        requestId: approval?.id || cardTurn || o.updatedAt,
        code: o.code,
        title: `Approve goal: ${o.title || o.metric}`,
        kind: "approve",
        card: cardThread && cardTurn ? { threadId: cardThread, turnId: cardTurn } : undefined,
      });
    }
    const req = o.budget.pendingRequest;
    const card = req?.threadId && req.turnId ? { threadId: req.threadId, turnId: req.turnId } : undefined;
    if (o.status === "paused_budget") {
      out.push({ key: `${o.id}:paused`, requestId: req?.id ?? o.updatedAt, code: o.code, title: `${o.metric}: paused, budget used up`, kind: "paused", card });
    } else if (req && !approval) {
      out.push({ key: `${o.id}:budget`, requestId: req.id, code: o.code, title: `${o.metric}: approve ${formatUsd(req.oneTimeUsd)} budget`, kind: "budget", card });
    }
    if (o.pendingCompletion) out.push({ key: `${o.id}:complete`, requestId: o.pendingCompletion.at, code: o.code, title: `${o.metric}: ready to complete`, kind: "complete" });
  }
  return out;
}

export function OutcomeNeedsYouRow({ decision, onOpen }: { decision: OutcomeDecision; onOpen: () => void }): React.JSX.Element {
  return (
    <Pressable
      type="button"
      onClick={onOpen}
      data-slot="outcome-needs-you"
      className="flex min-h-9 w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-left outline-none transition-colors duration-100 hover:bg-secondary/50 focus-visible:bg-secondary/60"
    >
      <Target className="size-3.5 shrink-0 text-muted-foreground-2" />
      <span className="min-w-0 flex-1 truncate text-label text-foreground">{decision.title}</span>
      <span className="shrink-0 font-mono text-micro text-muted-foreground-3">{decision.code}</span>
    </Pressable>
  );
}
