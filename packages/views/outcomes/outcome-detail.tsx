import * as React from "react";
import {
  CircleCheck,
  CircleDollarSign,
  CircleDot,
  CirclePause,
  CirclePlay,
  CircleSlash,
  CircleX,
  Clock,
  FileText,
  Flag,
  GitBranch,
  Gauge,
  MessageSquare,
  MoreHorizontal,
  Pencil,
  ChevronRight,
  Ruler,
  Repeat,
  Square,
  Target,
  TriangleAlert,
} from "lucide-react";
import type {
  Outcome,
  OutcomeEvent,
  OutcomeIssueLink,
  OutcomeReading,
  OutcomeThreadLink,
  ThreadStatus,
} from "@ton618/core";
import {
  Button,
  CardEmpty,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  MetaLine,
  Popover,
  PopoverContent,
  PopoverTrigger,
  PropertyChip,
  SectionLabel,
  Skeleton,
  ViewTabs,
  cn,
} from "@ton618/ui";
import { decisionPrimary } from "./decision-primary";
import { formatRelativeTime } from "../common/format";
import { useOptionalNavigation } from "../navigation";
import { requestFocusTurn } from "../thread/use-focus-turn";
import { ThreadEntityChip } from "../entities";
import { CaptainAvatar } from "../captains/captain-avatar";
import { IssueStatusIcon } from "../workspace-panel/issue-primitives";
import type { IssueTabRef } from "../workspace-panel/workspace-panel-store";
import { StatusDot } from "./outcome-card";
import { BudgetFigures, DecisionActions, DecisionNote, useBudgetDecision } from "./budget-decision";
import { BudgetRing, OutcomeChart, OutcomeChartSkeleton } from "./outcome-chart";
import {
  budgetLeftFraction,
  budgetLevel,
  chartKindFor,
  definitionVersion,
  formatDefinitionLine,
  formatReadingWindow,
  readingCounts,
  formatBudgetShape,
  formatMetricValue,
  formatPeriodChange,
  formatShortDate,
  formatUsd,
  isTargetMet,
  isTowardTarget,
  outcomeNeedsYou,
  outcomeProgress,
  outcomeStatusMeta,
  periodChange,
  rangeOptions,
  rangeStartMs,
  readingsInRange,
  type OutcomeRange,
  outcomeKindLabel,
  formatBudgetSpent,
} from "./outcome-model";

export type OutcomeDetailAction =
  | "track"
  | "dismiss"
  | "approve-budget"
  | "reject-budget"
  | "request-budget"
  | "pause"
  | "resume"
  | "complete"
  | "stop"
  | "adjust"
  | "edit-in-chat"
  | "approve-plan"
  | "reject-plan"
  | "approve-definition"
  | "reject-definition";

export interface OutcomeDetailViewProps {
  outcome: Outcome;
  readings?: readonly OutcomeReading[];
  events?: readonly OutcomeEvent[];
  loadingHistory?: boolean;
  onAction?: (action: OutcomeDetailAction) => void;
  /** Which action is in flight (its button shows the loader). */
  pendingAction?: OutcomeDetailAction | null;
  onNavigateThread?: (threadId: string) => void;
  onOpenIssue?: (issue: IssueTabRef) => void;
  /** Open the crew threads behind it (Activity "View threads"). */
  onViewThreads?: () => void;
  /** Open the owning captain (its chip). */
  onOpenCaptain?: () => void;
  /** Captain avatar + name in the meta line (board), hidden inside the captain's own panel. */
  showCaptain?: boolean;
  /** Show the header actions inline (the panel has no page top bar). */
  inlineActions?: boolean;
  range: OutcomeRange;
  onRangeChange: (r: OutcomeRange) => void;
  className?: string;
}

/**
 * Everything about one outcome on one scroll: the number and its history in the chosen range,
 * target and budget, the task plan, the work behind it (crew threads, issues) and a clear run
 * history. Muted section labels above white hairline cards; decisions are flat callouts.
 */
export function OutcomeDetailView({
  outcome,
  readings,
  events,
  loadingHistory = false,
  onAction,
  pendingAction = null,
  onNavigateThread,
  onOpenIssue,
  onViewThreads,
  onOpenCaptain,
  showCaptain: _showCaptain = false,
  inlineActions = false,
  range,
  onRangeChange,
  className,
}: OutcomeDetailViewProps): React.JSX.Element {
  const status = outcomeStatusMeta(outcome.status);
  const needsYou = outcomeNeedsYou(outcome);
  const history = readings ?? outcome.readings;
  const met = isTargetMet(outcome) || outcome.status === "met_monitoring" || outcome.status === "completed";
  const trackingStart = outcome.approvedAt ? Date.parse(outcome.approvedAt) : null;
  const [now] = React.useState(() => Date.now());
  const inRange = React.useMemo(
    () => readingsInRange(history, range, now, trackingStart),
    [history, range, now, trackingStart],
  );
  const version = definitionVersion(outcome);
  const delta = periodChange(inRange, version);
  const definitionChanges = React.useMemo(
    () =>
      (outcome.definitions ?? [])
        .filter((v) => v.version > 1)
        .map((v) => ({ atMs: Date.parse(v.effectiveAt), version: v.version }))
        .filter((c) => Number.isFinite(c.atMs)),
    [outcome.definitions],
  );
  const change = formatPeriodChange(delta, outcome.unit, range);
  const toward = delta != null && isTowardTarget(delta, outcome.direction);
  const progress = outcome.progress ?? outcomeProgress(outcome.baseline, outcome.target, outcome.current);
  const level = budgetLevel(outcome.budget);
  const threads = outcome.links.filter((l): l is OutcomeThreadLink => l.kind === "thread");
  const issues = outcome.links.filter((l): l is OutcomeIssueLink => l.kind === "issue");
  const canManage = outcome.canManage !== false;
  const from = rangeStartMs(range, now, trackingStart);
  const shownEvents = React.useMemo(
    // Where it started (the person's command) stays in view whatever the range.
    () => (events ?? []).filter((e) => from === null || e.kind === "started_from_chat" || Date.parse(e.createdAt) >= from),
    [events, from],
  );

  return (
    <div data-slot="outcome-detail" data-outcome={outcome.code} className={cn("flex flex-col gap-8", className)}>
      {/* Title, meta line, property chips: the issue-detail header */}
      <div className="flex flex-col gap-3">
        <div className="flex flex-col gap-1">
          <h2 className="text-display-sm font-semibold tracking-[-0.02em] break-words text-foreground">{outcome.title}</h2>
          <MetaLine
            items={[
              <span key="code" className="font-mono text-micro">{outcome.code}</span>,
              outcome.createdByName ? (
                <span key="by">
                  {outcome.createdByKind === "bot" ? "Proposed by " : "Started by "}
                  {outcome.createdByName}
                </span>
              ) : null,
              outcome.approvedAt ? <span key="since">Tracking since {formatShortDate(outcome.approvedAt)}</span> : null,
              outcome.approvedByName ? <span key="ok">Tracked by {outcome.approvedByName}</span> : null,
            ]}
          />
        </div>
        <div data-slot="outcome-properties" className="flex flex-wrap items-center gap-1.5">
          <PropertyChip>
            <StatusDot tone={status.tone} needsYou={needsYou} />
            {status.label}
          </PropertyChip>
          {outcome.captain && (
            <PropertyChip onClick={onOpenCaptain}>
              <CaptainAvatar avatar={outcome.captain.avatar ?? undefined} name={outcome.captain.title} seed={outcome.captain.id} size={14} />
              <span className="truncate">{outcome.captain.title}</span>
            </PropertyChip>
          )}
          <PropertyChip onClick={canManage && onAction ? () => onAction("adjust") : undefined}>
            {outcome.kind === "ongoing" ? <Repeat className="text-muted-foreground-2" /> : <Flag className="text-muted-foreground-2" />}
            {outcomeKindLabel(outcome.kind)}
          </PropertyChip>
          <PropertyChip onClick={canManage && onAction ? () => onAction("request-budget") : undefined}>
            <BudgetRing leftFraction={budgetLeftFraction(outcome.budget)} level={level} size={13} />
            {level === "none" ? "No budget" : budgetChipLabel(outcome.budget)}
          </PropertyChip>
        </div>
        {inlineActions && canManage && onAction && (
          <OutcomeHeaderActions outcome={outcome} onAction={onAction} pending={pendingAction} />
        )}
        {/* Decisions waiting on the owner: one quiet row each, no box */}
        {canManage && onAction && <OutcomeDecisionCards outcome={outcome} onAction={onAction} pending={pendingAction} />}
      </div>

      {/* Metric */}
      <section className="flex flex-col gap-2">
        <SectionLabel>Metric</SectionLabel>
        <div className="flex flex-col gap-4 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-3.5">
          <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="truncate text-caption text-muted-foreground-2">{outcome.metric}</span>
              {outcome.definition && <DefinitionLine outcome={outcome} />}
              <span className="flex flex-wrap items-baseline gap-x-2">
                <span className="text-[24px] leading-8 font-medium tracking-[-0.01em] text-foreground tabular-nums">
                  {formatMetricValue(outcome.current, outcome.unit)}
                </span>
                {change && (
                  <span className={cn("text-caption tabular-nums", toward ? "text-[var(--chart-6)]" : "text-muted-foreground-2")}>
                    {change.arrow} {change.text}
                  </span>
                )}
              </span>
              {outcome.target != null && (
                <span className="text-caption text-muted-foreground-2 tabular-nums">
                  Target {formatMetricValue(outcome.target, outcome.unit)}
                </span>
              )}
            </div>
            <ViewTabs
              label="Date range"
              items={rangeOptions(trackingStart, now)}
              value={range}
              onValueChange={onRangeChange}
              className="max-w-full py-0"
            />
          </div>
          {loadingHistory && history.length === 0 ? (
            <OutcomeChartSkeleton height={132} />
          ) : (
            <OutcomeChart
              readings={inRange}
              target={outcome.target}
              baseline={outcome.baseline}
              unit={outcome.unit}
              direction={outcome.direction}
              kind={chartKindFor({ unit: outcome.unit, readings: inRange.filter((r) => readingCounts(r, version)) })}
              met={met}
              height={132}
              interactive
              trackingStartMs={trackingStart}
              definitionVersion={version}
              definitionChanges={definitionChanges}
              hideTargetLabel
              className="pt-3"
            />
          )}
          <div className="grid grid-cols-3 gap-3 border-t-[0.5px] border-border-1 pt-3">
            <Figure label="Baseline" value={formatMetricValue(outcome.baseline, outcome.unit)} />
            <Figure label="Target" value={formatMetricValue(outcome.target, outcome.unit)}>
              <span data-slot="outcome-target-meta" className="text-micro text-muted-foreground-3">
                {outcome.direction === "lower" ? "Lower is better" : "Higher is better"}
                {outcome.cadence ? ` · checks ${outcome.cadence}` : ""}
              </span>
            </Figure>
            <Figure label="Progress" value={progress == null ? "–" : `${Math.round(progress * 100)}%`}>
              <span className="relative mt-1 h-1 w-full overflow-hidden rounded-full bg-secondary">
                <span
                  className="absolute inset-y-0 left-0 rounded-full bg-foreground/45 transition-[width] duration-200 ease-out"
                  style={{ width: `${Math.round((progress ?? 0) * 100)}%` }}
                />
              </span>
            </Figure>
          </div>
        </div>
      </section>

      {/* Budget */}
      <section className="flex flex-col gap-2">
        <SectionLabel>Budget</SectionLabel>
        <div className="flex flex-col divide-y-[0.5px] divide-border-1 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
          <div className="flex items-center gap-3 px-4 py-3">
            <BudgetRing leftFraction={budgetLeftFraction(outcome.budget)} level={level} size={28} />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="text-label text-foreground tabular-nums">
                {level === "none" ? (
                  "No budget approved"
                ) : (
                  <>
                    {outcome.budget.recurringUsd ? "This cycle · " : "Lifetime · "}
                    <span className={cn(level === "out" && "font-medium")}>{formatBudgetSpent(outcome.budget).text}</span>
                    <span className="text-muted-foreground-2">
                      {" "}
                      ({Math.round((outcome.budget.totalUsd > 0 ? outcome.budget.spentUsd / outcome.budget.totalUsd : 0) * 100)}%)
                    </span>
                  </>
                )}
              </span>
              {(outcome.budget.recurringUsd ?? 0) > 0 && (
                <span className="text-caption text-muted-foreground-2 tabular-nums">
                  {formatBudgetShape(outcome.budget.oneTimeUsd, outcome.budget.recurringUsd, outcome.budget.recurringPeriod)}
                  {outcome.budget.nextResetAt && ` · resets ${formatShortDate(outcome.budget.nextResetAt)}`}
                </span>
              )}
            </div>
          </div>
          {level === "low" && (
            <div className="flex items-center gap-2 px-4 py-2.5 text-caption text-muted-foreground-1">
              <TriangleAlert className="size-(--icon-sm) shrink-0 text-muted-foreground-2" />
              80% spent. Work continues until it runs out.
            </div>
          )}
          {!outcome.budget.approved && outcome.status !== "completed" && outcome.status !== "stopped" && (
            <div className="px-4 py-2.5 text-caption text-muted-foreground-2">
              It measures and plans for free. Crew work starts after you approve a budget.
            </div>
          )}
        </div>
      </section>

      {/* Task plan */}
      {outcome.tasks.length > 0 && (
        <section className="flex flex-col gap-2">
          <SectionLabel>Plan</SectionLabel>
          <div className="flex flex-col divide-y-[0.5px] divide-border-1 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
            {outcome.tasks.map((task) => (
              <div key={task.key} className="flex min-h-10 items-center gap-2.5 px-4 py-2">
                <IssueStatusIcon status={task.status} size={13} />
                <span
                  className={cn(
                    "min-w-0 flex-1 truncate text-label",
                    task.status === "done" || task.status === "cancelled" ? "text-muted-foreground-2" : "text-foreground",
                  )}
                >
                  {task.title}
                </span>
                {task.effect && <span className="shrink-0 text-caption text-muted-foreground-2 tabular-nums">{task.effect}</span>}
                {task.costUsd != null && task.costUsd > 0 && (
                  <span className="w-12 shrink-0 text-right text-caption text-muted-foreground-3 tabular-nums">~{formatUsd(task.costUsd)}</span>
                )}
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Work: crew threads and issues */}
      <section className="flex flex-col gap-2">
        <SectionLabel>Threads and issues</SectionLabel>
        {threads.length + issues.length === 0 ? (
          <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
            <CardEmpty>Nothing started yet</CardEmpty>
          </div>
        ) : (
          <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
            {threads.map((t) => (
              <div key={t.id} data-slot="outcome-thread-row" className="flex min-h-10 min-w-0 items-center gap-2 px-2.5 py-1.5">
                <ThreadEntityChip
                  variant="reference"
                  className="min-w-0 flex-1 px-1.5 py-1 text-label"
                  onNavigateThread={onNavigateThread ? (id) => onNavigateThread(id) : undefined}
                  thread={{ id: t.id, code: t.code, title: t.title, status: t.status as ThreadStatus }}
                />
                {t.costUsd != null && t.costUsd > 0 && (
                  <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">{formatUsd(t.costUsd, { cents: true })}</span>
                )}
                <span className="w-14 shrink-0 pr-1.5 text-right text-micro text-muted-foreground-3 tabular-nums">
                  {formatRelativeTime(t.lastActivityAt)}
                </span>
              </div>
            ))}
            {issues.map((iss) => (
              <button
                key={iss.id}
                type="button"
                data-slot="outcome-issue-row"
                onClick={() => onOpenIssue?.({ id: iss.id, code: iss.code })}
                className="flex min-h-10 min-w-0 cursor-pointer items-center gap-2 px-4 py-2 text-left outline-none transition-colors duration-100 hover:bg-card-hover focus-visible:bg-card-hover"
              >
                <IssueStatusIcon status={iss.status} size={13} />
                <span className="shrink-0 font-mono text-micro text-muted-foreground-3">{iss.code}</span>
                <span className="min-w-0 flex-1 truncate text-label text-foreground">{iss.title}</span>
              </button>
            ))}
          </div>
        )}
      </section>

      {/* Report */}
      {outcome.report && (
        <section className="flex flex-col gap-2">
          <SectionLabel>Acceptance report</SectionLabel>
          <div className="flex flex-col gap-2 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-3">
            <p className="text-label whitespace-pre-wrap text-foreground">{outcome.report.summary}</p>
            {outcome.report.evidence && outcome.report.evidence.length > 0 && (
              <ul className="flex flex-col gap-1 text-caption text-muted-foreground-1">
                {outcome.report.evidence.map((e) => (
                  <li key={e} className="truncate">
                    · {e}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </section>
      )}

      {/* Activity: the run history */}
      <section className="flex flex-col gap-2">
        <SectionLabel
          action={
            onViewThreads && threads.length > 0 ? (
              <button type="button" onClick={onViewThreads}>
                View threads
              </button>
            ) : undefined
          }
        >
          Activity
        </SectionLabel>
        {loadingHistory && !events ? (
          <div className="flex flex-col gap-2 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-3" aria-hidden="true">
            {Array.from({ length: 3 }, (_, i) => (
              <Skeleton key={i} className="h-4 w-full rounded-[3px]" />
            ))}
          </div>
        ) : (
          <OutcomeActivity events={shownEvents} outcome={outcome} readings={history} onNavigateThread={onNavigateThread} />
        )}
      </section>
    </div>
  );
}

/**
 * How the metric is measured, as one quiet line under its name ("p90 · rolling 14 days · merged
 * MRs that ran typecheck · n ≥ 100 · v2"). The source and the command fold into a disclosure.
 */
function DefinitionLine({ outcome }: { outcome: Outcome }): React.JSX.Element | null {
  const def = outcome.definition;
  const [open, setOpen] = React.useState(false);
  if (!def) return null;
  const version = definitionVersion(outcome);
  const more = Boolean(def.source || def.command);
  return (
    <div data-slot="outcome-definition" className="flex min-w-0 flex-col gap-1">
      <button
        type="button"
        disabled={!more}
        aria-expanded={more ? open : undefined}
        onClick={() => setOpen((v) => !v)}
        className={cn(
          "group flex min-w-0 items-center gap-1 text-left text-micro leading-4 text-muted-foreground-2 outline-none",
          more && "cursor-pointer hover:text-muted-foreground-1 focus-visible:text-foreground",
        )}
      >
        <Ruler className="size-3 shrink-0 text-muted-foreground-3" />
        <span className="min-w-0 truncate">
          {formatDefinitionLine(def)}
          {version > 1 ? ` · v${version}` : ""}
          {def.derived ? " · guessed from the title" : ""}
        </span>
        {more && (
          <ChevronRight className={cn("size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150", open && "rotate-90")} />
        )}
      </button>
      {open && more && (
        <div className="flex min-w-0 flex-col gap-0.5 pl-4 text-micro leading-4 text-muted-foreground-2">
          {def.source && <span className="truncate">Source · {def.source}</span>}
          {def.command && <code className="truncate font-mono text-muted-foreground-1">{def.command}</code>}
        </div>
      )}
    </div>
  );
}

function Figure({ label, value, children }: { label: string; value: string; children?: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <span className="truncate text-caption text-muted-foreground-2">{label}</span>
      <span className="text-label font-medium text-foreground tabular-nums">{value}</span>
      {children}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Header actions (page top bar on the board; inline in the panel)             */
/* -------------------------------------------------------------------------- */

export function OutcomeHeaderActions({
  outcome,
  onAction,
  pending,
}: {
  outcome: Outcome;
  onAction: (action: OutcomeDetailAction) => void;
  pending: OutcomeDetailAction | null;
}): React.JSX.Element | null {
  const s = outcome.status;
  if (s === "completed" || s === "stopped" || s === "dismissed" || s === "proposed") return null;
  const running = s === "running" || s === "met_monitoring";
  return (
    <div data-slot="outcome-actions" className="flex items-center gap-1.5">
      <DropdownMenu>
        <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label="More actions" />}>
          <MoreHorizontal />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-48">
          {running ? (
            <DropdownMenuItem onClick={() => onAction("pause")}>
              <CirclePause />
              Pause
            </DropdownMenuItem>
          ) : s === "paused_budget" || s === "paused" ? (
            <DropdownMenuItem onClick={() => onAction("resume")}>
              <CirclePlay />
              Resume
            </DropdownMenuItem>
          ) : null}
          <DropdownMenuItem onClick={() => onAction("complete")}>
            <CircleCheck />
            Complete…
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onClick={() => onAction("stop")}>
            <Square />
            Stop tracking…
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <Button variant="ghost" size="sm" onClick={() => onAction("edit-in-chat")}>
        <MessageSquare />
        <span className="max-sm:hidden">Edit in chat</span>
      </Button>
      <Button variant="ghost" size="sm" onClick={() => onAction("adjust")}>
        <Pencil />
        <span className="max-sm:hidden">Adjust</span>
      </Button>
      <Button variant="outline" size="sm" onClick={() => onAction("request-budget")} disabled={pending === "request-budget"}>
        <CircleDollarSign />
        <span className="max-sm:hidden">Request budget</span>
        <span className="sm:hidden">Budget</span>
      </Button>
    </div>
  );
}

/** The header's budget chip: "Spent $48 of $40" (same words as the board card and the captain). */
function budgetChipLabel(budget: Outcome["budget"]): string {
  const t = formatBudgetSpent(budget).text;
  return t.charAt(0).toUpperCase() + t.slice(1);
}

/** A small inline confirm: the action never runs on the first click. */
export function ConfirmButton({
  label,
  icon,
  title,
  description,
  confirmLabel,
  destructive = false,
  busy = false,
  onConfirm,
}: {
  label: string;
  icon?: React.ReactNode;
  title: string;
  description?: string;
  confirmLabel: string;
  destructive?: boolean;
  busy?: boolean;
  onConfirm: () => void;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<Button variant="ghost" size="sm" intent={destructive ? "danger" : "default"} disabled={busy} />}>
        {busy ? <DotGridLoader size={9} label={label} /> : icon}
        {label}
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64">
        <div className="flex flex-col gap-1">
          <span className="text-label font-medium text-foreground">{title}</span>
          {description && <span className="text-caption text-muted-foreground-2">{description}</span>}
        </div>
        <div className="flex justify-end gap-1.5">
          <Button variant="ghost" size="sm" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button
            variant="outline"
            intent={destructive ? "danger" : "default"}
            size="sm"
            onClick={() => {
              setOpen(false);
              onConfirm();
            }}
          >
            {confirmLabel}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

/* -------------------------------------------------------------------------- */
/* Decision callouts (budget request, paused, plan change, completion)         */
/* -------------------------------------------------------------------------- */

export function OutcomeDecisionCards({
  outcome,
  onAction,
  pending,
}: {
  outcome: Outcome;
  onAction: (action: OutcomeDetailAction) => void;
  pending: OutcomeDetailAction | null;
}): React.JSX.Element | null {
  const cards: React.ReactNode[] = [];
  const req = outcome.budget.pendingRequest;
  if (req) {
    cards.push(<BudgetRequestRow key="budget" outcome={outcome} ask={req} />);
  } else if (outcome.status === "paused_budget") {
    cards.push(
      <DecisionCallout
        key="paused"
        icon={<CirclePause />}
        title="Paused · budget used up"
        body={formatBudgetSpent(outcome.budget).text}
        actions={
          <Button {...decisionPrimary} size="sm" onClick={() => onAction("request-budget")}>
            Add budget
          </Button>
        }
      />,
    );
  }
  if (outcome.pendingPlan) {
    cards.push(
      <DecisionCallout
        key="plan"
        icon={<Gauge />}
        title="Plan change"
        body={`${outcome.pendingPlan.summary} The current plan keeps running until you decide.`}
        actions={
          <>
            <Button variant="ghost" size="sm" onClick={() => onAction("reject-plan")}>
              Keep current
            </Button>
            <Button {...decisionPrimary} size="sm" onClick={() => onAction("approve-plan")}>
              Approve
            </Button>
          </>
        }
      />,
    );
  }
  if (outcome.pendingDefinition) {
    const pd = outcome.pendingDefinition;
    cards.push(
      <DecisionCallout
        key="definition"
        icon={<Ruler />}
        title="New definition"
        body={`${formatDefinitionLine(pd.definition)}${pd.reason ? ` · ${pd.reason}` : ""}. Readings from v${definitionVersion(outcome)} stop counting; the captain re-measures the baseline.`}
        actions={
          <>
            <Button variant="ghost" size="sm" disabled={pending === "reject-definition"} onClick={() => onAction("reject-definition")}>
              Keep current
            </Button>
            <Button {...decisionPrimary} size="sm" disabled={pending === "approve-definition"} onClick={() => onAction("approve-definition")}>
              {pending === "approve-definition" && <DotGridLoader size={9} label="Approving" />}
              Approve
            </Button>
          </>
        }
      />,
    );
  }
  if (outcome.pendingCompletion) {
    cards.push(
      <DecisionCallout
        key="complete"
        icon={<CircleCheck />}
        title="Ready to complete"
        body={
          outcome.pendingCompletion.summary ||
          `Target met: ${formatMetricValue(outcome.current, outcome.unit)} (target ${formatMetricValue(outcome.target, outcome.unit)}). The captain is writing the acceptance report.`
        }
        actions={
          <>
            <Button variant="ghost" size="sm" onClick={() => onAction("resume")}>
              Keep monitoring
            </Button>
            <Button {...decisionPrimary} size="sm" onClick={() => onAction("complete")}>
              Complete
            </Button>
          </>
        }
      />,
    );
  }
  if (cards.length === 0) return null;
  return <div className="flex flex-col">{cards}</div>;
}

/**
 * A pending budget decision on the outcome page, in the Overview row style: a glyph, one title,
 * a muted line ("Spent $48 of $40", or the captain's reason), and at the right ONE outline action
 * ("Add $20", "Approve $80") with a ⋯ for Change amount / Decline. Change turns the amounts into
 * inline inputs under the row; the note appears only when asked for.
 */
function BudgetRequestRow({ outcome, ask }: { outcome: Outcome; ask: NonNullable<Outcome["budget"]["pendingRequest"]> }): React.JSX.Element {
  const d = useBudgetDecision(outcome.id, ask);
  const paused = outcome.status === "paused_budget";
  const shape = formatBudgetShape(ask.oneTimeUsd, ask.recurringUsd, ask.recurringPeriod);
  const who = ask.auto ? "" : ask.requestedByName || outcome.captain?.title || "The captain";
  const title = paused ? "Paused · budget used up" : outcome.budget.approved ? "More budget" : "Goal and budget";
  const body = paused
    ? formatBudgetSpent(outcome.budget).text
    : `${who ? `${who} asks for ${shape}` : shape}${ask.reason ? ` · ${ask.reason}` : ""}`;
  return (
    <div data-slot="outcome-decision" data-kind="budget" className="flex flex-col gap-2 border-y-[0.5px] border-border-1 py-1.5">
      <div className="flex min-h-9 flex-wrap items-center gap-x-3 gap-y-1.5">
        <span className="text-muted-foreground-2 [&_svg]:size-(--icon-sm)">{paused ? <CirclePause /> : <CircleDollarSign />}</span>
        <span className="min-w-0 flex-1 basis-56 text-caption text-muted-foreground-1">
          <span className="font-medium text-foreground">{title}</span>
          <span className="text-muted-foreground-2"> · {body}</span>
        </span>
        <DecisionActions d={d} primaryLabel={paused ? `Add ${shape}` : `Approve ${shape}`} className="ml-auto shrink-0" />
      </div>
      {d.mode !== "idle" && (
        <div className="flex flex-col gap-2.5 pb-1.5 pl-[calc(var(--icon-sm)+0.75rem)]">
          {d.mode === "change" && <BudgetFigures outcome={outcome} ask={ask} d={d} />}
          <DecisionNote d={d} placeholder={d.mode === "decline" ? "Why not? (optional)" : "A note for the captain (optional)"} />
        </div>
      )}
    </div>
  );
}

function DecisionCallout({
  icon,
  title,
  body,
  actions,
}: {
  icon: React.ReactNode;
  title: string;
  body: string;
  actions: React.ReactNode;
}): React.JSX.Element {
  return (
    <div
      data-slot="outcome-decision"
      className="flex min-h-9 flex-wrap items-center gap-x-3 gap-y-1.5 border-y-[0.5px] border-border-1 py-1.5"
    >
      <span className="text-muted-foreground-2 [&_svg]:size-(--icon-sm)">{icon}</span>
      <span className="min-w-0 flex-1 basis-56 text-caption text-muted-foreground-1">
        <span className="font-medium text-foreground">{title}</span>
        <span className="text-muted-foreground-2"> · {body}</span>
      </span>
      <div className="ml-auto flex shrink-0 items-center gap-1.5">{actions}</div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Activity: the run history                                                   */
/* -------------------------------------------------------------------------- */

type ActivityIcon = React.ComponentType<{ className?: string }>;

interface ActivityRow {
  id: string;
  icon: ActivityIcon;
  text: React.ReactNode;
  /** A reading that doesn't count (off-definition or an older version): greyed. */
  muted?: boolean;
  /** Hover text (the reading's window, or why it is off-definition). */
  title?: string;
  thread?: { id: string; code?: string; title?: string; status?: string };
  /** The chat message this row points at (opens the captain thread scrolled to it). */
  turn?: { threadId: string; turnId: string };
  at: string;
}

export function activityRows(
  events: readonly OutcomeEvent[],
  outcome: Outcome,
  readings: readonly OutcomeReading[],
): ActivityRow[] {
  const unit = outcome.unit;
  const version = definitionVersion(outcome);
  const byId = new Map(readings.map((r) => [r.id, r]));
  // The change beside a reading compares with the previous reading that counts.
  const sorted = readings
    .filter((r) => readingCounts(r, version))
    .sort((a, b) => Date.parse(a.measuredAt) - Date.parse(b.measuredAt));
  const prevOf = (value: number, at: string) => {
    let prev: OutcomeReading | undefined;
    for (const r of sorted) {
      if (Date.parse(r.measuredAt) < Date.parse(at)) prev = r;
    }
    return prev && prev.value !== value ? value - prev.value : null;
  };
  const threadOf = (id: unknown) => {
    if (typeof id !== "string" || !id) return undefined;
    const link = outcome.links.find((l): l is OutcomeThreadLink => l.kind === "thread" && l.id === id);
    return link ? { id: link.id, code: link.code, title: link.title, status: link.status } : { id };
  };
  const num = (ev: OutcomeEvent, k: string) => (typeof ev.data?.[k] === "number" ? (ev.data[k] as number) : undefined);
  const who = (ev: OutcomeEvent) => ev.actorName || (ev.actorKind === "system" ? "ton618" : "Someone");
  return events
    .map((ev): ActivityRow => {
      const base = { id: ev.id, at: ev.createdAt };
      switch (ev.kind) {
        case "reading": {
          const value = num(ev, "value");
          const rid = typeof ev.data?.readingId === "string" ? (ev.data.readingId as string) : "";
          const rd = rid ? byId.get(rid) : undefined;
          // The reading's current state wins over the event (a window backfilled later re-checks it).
          const conformance = rd?.conformance ?? (ev.data?.conformance as string | undefined);
          const off = conformance === "off";
          const readingVersion = rd?.definitionVersion ?? num(ev, "version") ?? 1;
          const oldVersion = !off && readingVersion !== version;
          const offReason = rd?.offReason || (typeof ev.data?.offReason === "string" ? ev.data.offReason : "");
          const d = value != null && !off && !oldVersion ? prevOf(value, rd?.measuredAt ?? ev.createdAt) : null;
          const toward = d != null && isTowardTarget(d, outcome.direction);
          const window = rd ? formatReadingWindow(rd) : "";
          return {
            ...base,
            icon: Gauge,
            muted: off || oldVersion,
            title: off ? `Off-definition: ${offReason}` : window || undefined,
            text: (
              <>
                Measured{" "}
                <span className={cn("tabular-nums", off || oldVersion ? "text-muted-foreground-2" : "text-foreground")}>
                  {formatMetricValue(value, unit)}
                </span>
                {d != null && (
                  <span className={cn("ml-1.5 tabular-nums", toward ? "text-[var(--chart-6)]" : "text-muted-foreground-3")}>
                    {d < 0 ? "↓" : "↑"} {formatMetricValue(Math.abs(d), unit)}
                  </span>
                )}
                {off && (
                  <span data-slot="outcome-reading-off" className="ml-1.5 rounded-[3px] border-[0.5px] border-border-2 px-1 py-px text-micro text-muted-foreground-2">
                    Off-definition
                  </span>
                )}
                {oldVersion && (
                  <span className="ml-1.5 rounded-[3px] border-[0.5px] border-border-2 px-1 py-px text-micro text-muted-foreground-3">v{readingVersion}</span>
                )}
                {off && offReason ? (
                  <span className="text-muted-foreground-3"> · {offReason}</span>
                ) : (
                  window && <span className="text-muted-foreground-3"> · {window}</span>
                )}
                {ev.summary && <span className="text-muted-foreground-3"> · {ev.summary}</span>}
              </>
            ),
          };
        }
        case "definition_requested":
          return {
            ...base,
            icon: Ruler,
            text: <>{who(ev)} proposed measuring it as {String(ev.data?.definition ?? "")}{ev.summary ? ` · ${ev.summary}` : ""}</>,
          };
        case "definition_changed":
          return {
            ...base,
            icon: Ruler,
            text: <>Definition changed to v{num(ev, "version") ?? "?"} · {String(ev.data?.definition ?? "")}{ev.summary ? ` · “${ev.summary}”` : ""}</>,
          };
        case "definition_confirmed":
          return { ...base, icon: Ruler, text: <>{who(ev)} confirmed the definition · {String(ev.data?.definition ?? "")}</> };
        case "definition_declined":
          return { ...base, icon: Ruler, text: <>{who(ev)} kept the current definition{ev.summary ? ` · “${ev.summary}”` : ""}</> };
        case "definition_set":
          return { ...base, icon: Ruler, text: <>{who(ev)} set how it's measured · {String(ev.data?.definition ?? "")}</> };
        case "started_from_chat": {
          // The person's `/outcomes new` message (TON-176); same glyph as the command token.
          const threadId = ev.threadId || (typeof ev.data?.threadId === "string" ? ev.data.threadId : "");
          const turnId = ev.turnId || (typeof ev.data?.turnId === "string" ? ev.data.turnId : "");
          return {
            ...base,
            icon: Target,
            text: <>Started from chat</>,
            turn: threadId && turnId ? { threadId, turnId } : undefined,
          };
        }
        case "check":
          return { ...base, icon: Clock, text: <>Scheduled check{ev.summary ? ` · ${ev.summary}` : ""}</> };
        case "crew_started":
          return { ...base, icon: GitBranch, text: <>Crew started</>, thread: threadOf(ev.data?.threadId) };
        case "crew_finished":
          return { ...base, icon: CircleCheck, text: <>Crew finished</>, thread: threadOf(ev.data?.threadId) };
        case "linked":
          return { ...base, icon: CircleDot, text: <>Linked {ev.summary}</>, thread: threadOf(ev.data?.threadId) };
        case "issue_opened":
          return { ...base, icon: CircleDot, text: <>Issue opened · {ev.summary}</> };
        case "issue_closed":
          return { ...base, icon: CircleCheck, text: <>Issue closed · {ev.summary}</> };
        case "budget_requested":
          return {
            ...base,
            icon: CircleDollarSign,
            text: (
              <>
                {who(ev)} asked for {formatBudgetShape(num(ev, "oneTimeUsd") ?? 0, num(ev, "recurringUsd"), ev.data?.recurringPeriod as string)}
                {ev.summary && <span className="text-muted-foreground-3"> · {ev.summary}</span>}
              </>
            ),
          };
        case "budget_approved": {
          const period = String(ev.data?.recurringPeriod ?? "");
          const got = formatBudgetShape(num(ev, "oneTimeUsd") ?? 0, num(ev, "recurringUsd"), period);
          const askedOne = num(ev, "askedOneTimeUsd");
          const asked = askedOne != null ? formatBudgetShape(askedOne, num(ev, "askedRecurringUsd"), period) : null;
          return {
            ...base,
            icon: CircleDollarSign,
            text: (
              <>
                {who(ev)} approved {got}
                {asked && asked !== got ? ` of ${asked} asked` : ""}
                {ev.summary ? ` · “${ev.summary}”` : ""}
              </>
            ),
          };
        }
        case "budget_withdrawn":
          return { ...base, icon: CircleSlash, text: <>{ev.summary || "Budget request withdrawn"}</> };
        case "budget_rejected":
          return { ...base, icon: CircleX, text: <>{who(ev)} declined the budget{ev.summary ? ` · “${ev.summary}”` : ""}</> };
        case "budget_warning":
          return { ...base, icon: TriangleAlert, text: <>80% of the budget spent</> };
        case "paused":
          return { ...base, icon: CirclePause, text: <>{ev.summary || `${who(ev)} paused`}</> };
        case "resumed":
          return { ...base, icon: CirclePlay, text: <>{ev.summary ? `Resumed · ${ev.summary}` : `${who(ev)} resumed`}</> };
        case "approved":
          return { ...base, icon: CircleCheck, text: <>{who(ev)} approved the goal</> };
        case "goal_set": {
          const target = num(ev, "target");
          const baseline = num(ev, "baseline");
          const v = num(ev, "version");
          if (target == null && baseline != null) {
            // The first reading under a new definition sets its baseline (TON-192).
            return { ...base, icon: Target, text: <>{who(ev)} set the baseline to {formatMetricValue(baseline, unit)}{v ? ` (v${v})` : ""}</> };
          }
          return { ...base, icon: Target, text: <>{who(ev)} set the target to {formatMetricValue(target, unit)}</> };
        }
        case "tasks_set":
          return { ...base, icon: FileText, text: <>{who(ev)} updated the plan</> };
        case "plan_change":
          return { ...base, icon: FileText, text: <>{who(ev)} proposed a plan change{ev.summary ? ` · ${ev.summary}` : ""}</> };
        case "met":
          return {
            ...base,
            icon: Target,
            text: ev.data?.kind === "ongoing" ? <>Target met · holding it</> : <>Target met</>,
          };
        case "complete_offered":
          return { ...base, icon: CircleCheck, text: <>Ready to complete{ev.summary ? ` · ${ev.summary}` : ""}</> };
        case "goal_kind":
          return { ...base, icon: ev.summary === "ongoing" ? Repeat : Flag, text: <>{who(ev)} made it {ev.summary === "ongoing" ? "ongoing" : "one-time"}</> };
        case "missed":
          return { ...base, icon: TriangleAlert, text: <>Off target again</> };
        case "complete_requested":
          return { ...base, icon: FileText, text: <>{who(ev)} posted an acceptance report</> };
        case "completed":
          return { ...base, icon: CircleCheck, text: <>{who(ev)} completed the outcome</> };
        case "stopped":
          return { ...base, icon: CircleSlash, text: <>{who(ev)} stopped tracking</> };
        case "proposed":
          return { ...base, icon: Target, text: <>{who(ev)} proposed this outcome</> };
        case "tracked":
        case "scoping":
          return { ...base, icon: Target, text: <>{who(ev)} started tracking</> };
        case "dismissed":
          return { ...base, icon: CircleX, text: <>{who(ev)} dismissed it</> };
        case "cadence":
          return { ...base, icon: Clock, text: <>Checks set to {ev.summary || "—"}</> };
        default:
          return { ...base, icon: CircleDot, text: <>{ev.summary || String(ev.kind).replace(/_/g, " ")}</> };
      }
    });
}

function OutcomeActivity({
  events,
  outcome,
  readings,
  onNavigateThread,
}: {
  events: readonly OutcomeEvent[];
  outcome: Outcome;
  readings: readonly OutcomeReading[];
  onNavigateThread?: (threadId: string) => void;
}): React.JSX.Element {
  const [all, setAll] = React.useState(false);
  const nav = useOptionalNavigation();
  const openTurn = (t: { threadId: string; turnId: string }) => {
    requestFocusTurn(t);
    nav?.push(`/bots/${t.threadId}`);
  };
  const rows = React.useMemo(
    () => activityRows(events.slice().sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)), outcome, readings),
    [events, outcome, readings],
  );
  const shown = all ? rows : rows.slice(0, 10);
  if (rows.length === 0) {
    return (
      <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
        <CardEmpty>No activity in this range</CardEmpty>
      </div>
    );
  }
  return (
    <div
      data-slot="outcome-activity"
      className="flex flex-col divide-y-[0.5px] divide-border-1 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card"
    >
      {shown.map((row) => {
        const Icon = row.icon;
        return (
          <div
            key={row.id}
            data-muted={row.muted ? "" : undefined}
            title={row.title}
            className={cn("flex min-h-10 min-w-0 items-center gap-2.5 px-3.5 py-1.5", row.muted && "[&>span]:opacity-75")}
          >
            <Icon className={cn("size-(--icon-sm) shrink-0", row.muted ? "text-muted-foreground-3" : "text-muted-foreground-2")} />
            {row.turn && nav ? (
              <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-1">
                <button
                  type="button"
                  data-slot="outcome-activity-turn"
                  onClick={() => row.turn && openTurn(row.turn)}
                  className="cursor-pointer rounded-sm outline-none transition-colors duration-100 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
                >
                  {row.text}
                </button>
              </span>
            ) : (
              <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-1">{row.text}</span>
            )}
            {row.thread && (
              <ThreadEntityChip
                variant="reference"
                className="max-w-[45%] min-w-0 shrink text-caption"
                onNavigateThread={onNavigateThread ? (id) => onNavigateThread(id) : undefined}
                thread={{ id: row.thread.id, code: row.thread.code, title: row.thread.title, status: (row.thread.status ?? "idle") as ThreadStatus }}
              />
            )}
            <span className="w-12 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">{formatRelativeTime(row.at)}</span>
          </div>
        );
      })}
      {rows.length > shown.length && (
        <button
          type="button"
          onClick={() => setAll(true)}
          className="px-3.5 py-2 text-left text-caption text-muted-foreground-2 outline-none transition-colors duration-100 hover:text-foreground"
        >
          {rows.length - shown.length} more
        </button>
      )}
    </div>
  );
}

/** Same footprint as the detail header + metric card while the outcome loads. */
export function OutcomeDetailSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6" aria-hidden="true">
      <div className="flex flex-col gap-2">
        <Skeleton className="h-7 w-64 rounded-[3px]" />
        <Skeleton className="h-4 w-48 rounded-[3px]" />
      </div>
      <div className="flex flex-col gap-2">
        <Skeleton className="h-4 w-14 rounded-[3px]" />
        <Skeleton className="h-[290px] w-full rounded-[var(--radius-card)]" />
      </div>
      <div className="flex flex-col gap-2">
        <Skeleton className="h-4 w-14 rounded-[3px]" />
        <Skeleton className="h-[62px] w-full rounded-[var(--radius-card)]" />
      </div>
    </div>
  );
}
