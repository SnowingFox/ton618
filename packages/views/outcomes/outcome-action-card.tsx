import * as React from "react";
import { Check, ChevronDown, Flag, Repeat, Target, X } from "lucide-react";
import {
  useApproveOutcome,
  useCloudConfig,
  useCompleteOutcome,
  useDecideOutcomeBudget,
  useOutcomeAction,
  useOutcomeRequest,
  useTargets,
  type Outcome,
  type OutcomeApprovalRequest,
  type OutcomeBudgetTier,
  type OutcomeRequestView,
} from "@ton618/core";
import { Input,
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { decisionPrimary } from "./decision-primary";
import {
  BudgetFigures,
  DecisionActions,
  DecisionNote,
  budgetDecidedLine,
  useBudgetDecision,
  type BudgetAsk,
  type BudgetDecision,
} from "./budget-decision";
import {
  buildMachineOptions,
  extractApprovalTiers,
  formatBudgetShape,
  formatMachineLabel,
  formatMetricNumber,
  formatMetricValue,
  formatUsd,
  metricUnitSuffix,
  outcomeKindLabel,
  suggestedTierIndex,
} from "./outcome-model";

/**
 * A decision card in a captain's transcript (TON-169 / TON-226):
 * - `approve`: the unified goal + budget approval card (3 AI-proposed tiers + Custom, keyboard 1–4,
 *   machines, models, proof, Dismiss + Approve $X).
 * - `budget`: top-up budget card on an already-running or budget-paused outcome.
 * - `complete`: acceptance report confirmation card.
 * - `track`: settled record of historical pre-TON-226 Track goal cards.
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
      <CardShell wide>
        <div className="flex flex-col gap-3" aria-hidden="true">
          <div className="flex items-center justify-between">
            <Skeleton className="h-3.5 w-16 rounded-[3px]" />
            <Skeleton className="h-5 w-16 rounded-full" />
          </div>
          <div className="flex flex-col gap-1.5">
            <Skeleton className="h-4 w-64 rounded-[3px]" />
            <Skeleton className="h-3.5 w-48 rounded-[3px]" />
            <Skeleton className="h-8 w-full rounded-[3px]" />
          </div>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {Array.from({ length: 4 }, (_, i) => (
              <Skeleton key={i} className="h-16 w-full rounded-[6px]" />
            ))}
          </div>
          <div className="flex flex-col gap-1.5">
            <Skeleton className="h-3.5 w-52 rounded-[3px]" />
            <Skeleton className="h-3.5 w-40 rounded-[3px]" />
            <Skeleton className="h-3.5 w-72 rounded-[3px]" />
          </div>
          <div className="flex items-center justify-between border-t-[0.5px] border-border-1 pt-2.5">
            <Skeleton className="h-7 w-16 rounded-[4px]" />
            <Skeleton className="h-7 w-24 rounded-full" />
          </div>
        </div>
      </CardShell>
    );
  }
  const { request, outcome } = q.data;
  switch (request.kind || kind) {
    case "approve":
      return <ApproveGoalCard request={request} outcome={outcome} />;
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

/** Inline backtick code spans inside proof / summary prose (no markdown dependency). */
export function InlineCodeText({ text, className }: { text: string; className?: string }): React.JSX.Element {
  const parts = text.split(/(`[^`]+`)/g);
  return (
    <span className={className}>
      {parts.map((part, i) =>
        part.startsWith("`") && part.endsWith("`") && part.length > 2 ? (
          <code
            key={i}
            className="rounded-[3px] bg-secondary px-1 py-[1px] font-mono text-[11px] text-foreground"
          >
            {part.slice(1, -1)}
          </code>
        ) : (
          <React.Fragment key={i}>{part}</React.Fragment>
        ),
      )}
    </span>
  );
}

function CardShell({
  title,
  aside,
  decided,
  quiet = false,
  wide = false,
  children,
  footer,
}: {
  title?: React.ReactNode;
  /** Beside the title, right-aligned (the goal kind chip). */
  aside?: React.ReactNode;
  decided?: "accepted" | "declined" | null;
  /** A replaced request: kept for the record, dimmed. */
  quiet?: boolean;
  /** Unified approval card needs 4 budget tiers side-by-side on desktop. */
  wide?: boolean;
  children?: React.ReactNode;
  footer?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div
      data-slot="outcome-action-card"
      data-decided={decided ?? undefined}
      className={cn(
        "flex w-full flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-3.5",
        wide ? "max-w-[640px]" : "max-w-[520px]",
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

/** The goal kind as one quiet neutral label chip ("One-time" / "Ongoing") — never styled like an action button. */
export function OutcomeKindChip({ kind, className }: { kind: Outcome["kind"] | string | undefined; className?: string }): React.JSX.Element {
  const ongoing = kind === "ongoing";
  return (
    <span
      data-slot="outcome-kind-chip"
      className={cn(
        "inline-flex h-6 max-w-full shrink-0 items-center gap-1.5 rounded-[4px] bg-secondary/75 px-2 text-caption font-normal text-muted-foreground-1 [&_svg]:size-3 [&_svg]:shrink-0",
        className,
      )}
    >
      {ongoing ? <Repeat className="text-muted-foreground-2" /> : <Flag className="text-muted-foreground-2" />}
      {outcomeKindLabel(kind)}
    </span>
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
const str = (v: unknown): string => (typeof v === "string" ? v.trim() : "");

function parseUsdInput(raw: string): number | null {
  const cleaned = raw.replace(/[$,\s]/g, "");
  if (cleaned === "") return null;
  const n = Number(cleaned);
  return Number.isFinite(n) && n > 0 && n <= 1_000_000 ? n : null;
}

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

/* -------------------------------------------------------------------------- */
/* Unified goal + budget approval card (TON-226)                               */
/* -------------------------------------------------------------------------- */

/** Convenience wrapper used on OutcomeDetailView when `outcome.pendingApproval` is waiting. */
export function PendingOutcomeApprovalCard({
  outcome,
  approval,
  className,
}: {
  outcome: Outcome;
  approval: OutcomeApprovalRequest;
  className?: string;
}): React.JSX.Element {
  const request: OutcomeRequestView = React.useMemo(
    () => ({
      id: approval.id,
      outcomeId: outcome.id,
      kind: "approve",
      state: "pending",
      payload: {
        tiers: approval.tiers,
        recurringUsd: approval.recurringUsd,
        recurringPeriod: approval.recurringPeriod,
        summary: approval.summary,
        machine: approval.machine,
        machineLabel: approval.machineLabel,
        models: approval.models,
        proof: approval.proof,
        baseline: outcome.baseline,
        target: outcome.target,
        cadence: outcome.cadence,
        kind: outcome.kind,
      },
      threadId: approval.threadId,
      fromName: approval.requestedByName,
      createdAt: approval.requestedAt,
    }),
    [approval, outcome],
  );
  return <ApproveGoalCard request={request} outcome={outcome} className={className} />;
}

export function ApproveGoalCard({
  request,
  outcome,
  className,
}: {
  request: OutcomeRequestView;
  outcome: Outcome;
  className?: string;
}): React.JSX.Element {
  const approve = useApproveOutcome();
  const act = useOutcomeAction();
  const { busy, run } = useDecide();
  const cardRef = React.useRef<HTMLDivElement>(null);
  const customInputRef = React.useRef<HTMLInputElement>(null);

  const decided = decidedState(request);
  const pending = request.state === "pending";
  const canManage = outcome.canManage !== false;
  const superseded = request.decidedByName === "superseded";

  const payload = request.payload ?? {};
  const decision = request.decision ?? {};
  // While pending, prefer live outcome fields so pre-approval `ton outcomes update` edits reflect
  // immediately; settled cards keep the historical decision/payload snapshot.
  const baseline = pending ? (outcome.baseline ?? num(payload.baseline) ?? null) : (num(payload.baseline) ?? outcome.baseline ?? null);
  const target = pending ? (outcome.target ?? num(payload.target) ?? null) : (num(payload.target) ?? outcome.target ?? null);
  const kind = pending ? (outcome.kind || str(payload.kind)) : (str(payload.kind) || outcome.kind);
  const cadence = pending ? (outcome.cadence || str(payload.cadence) || "") : (str(payload.cadence) || outcome.cadence || "");
  const summary = pending ? (outcome.goal || str(payload.summary) || "") : (str(payload.summary) || outcome.goal || "");
  const proof = pending ? (outcome.proof || str(payload.proof) || "") : (str(payload.proof) || outcome.proof || "");
  const models =
    decided === "accepted"
      ? str(decision.models) || str(payload.models) || outcome.models || "Recommended"
      : pending
        ? outcome.models || str(payload.models) || "Recommended"
        : str(payload.models) || outcome.models || "Recommended";

  const fallbackOneTime = num(payload.oneTimeUsd);
  const fallbackRecurring = num(payload.recurringUsd);
  const fallbackPeriod = str(payload.recurringPeriod);
  const tiers: OutcomeBudgetTier[] = React.useMemo(
    () => extractApprovalTiers(payload.tiers, fallbackOneTime, fallbackRecurring, fallbackPeriod),
    [payload.tiers, fallbackOneTime, fallbackRecurring, fallbackPeriod],
  );

  const defaultIdx = React.useMemo(() => suggestedTierIndex(tiers), [tiers]);
  const [selected, setSelected] = React.useState<number | "custom">(defaultIdx);
  const [customDraft, setCustomDraft] = React.useState("");

  // Reset selection if the request id changes (e.g. superseded card replaced in-place).
  React.useEffect(() => {
    setSelected(defaultIdx);
    setCustomDraft("");
  }, [request.id, defaultIdx]);

  // Machines dropdown options (only fetch when interactive & pending).
  const cloudConfig = useCloudConfig({ enabled: pending && canManage });
  const targetsQuery = useTargets({ staleTime: 60_000, enabled: pending && canManage });
  const proposedMachine =
    (pending ? outcome.machine || str(payload.machine) : str(payload.machine) || outcome.machine) ||
    (cloudConfig.data?.enabled ? `cloud:${cloudConfig.data.defaultSize || "large"}` : "local");
  const proposedMachineLabel = formatMachineLabel(
    proposedMachine,
    pending ? outcome.machineLabel || str(payload.machineLabel) : str(payload.machineLabel) || outcome.machineLabel,
  );

  const machineOptions = React.useMemo(
    () =>
      buildMachineOptions({
        proposedValue: proposedMachine,
        proposedLabel: proposedMachineLabel,
        cloudEnabled: cloudConfig.data?.enabled ?? proposedMachine.toLowerCase().startsWith("cloud"),
        cloudSizes: cloudConfig.data?.sizes,
        devices: targetsQuery.data,
      }),
    [proposedMachine, proposedMachineLabel, cloudConfig.data?.enabled, cloudConfig.data?.sizes, targetsQuery.data],
  );

  const [machineChoice, setMachineChoice] = React.useState<{ value: string; label: string } | null>(null);
  React.useEffect(() => {
    setMachineChoice(null);
  }, [request.id]);

  const activeMachineValue =
    decided === "accepted"
      ? str(decision.machine) || proposedMachine
      : machineChoice?.value ?? proposedMachine;
  const activeMachineLabel =
    decided === "accepted"
      ? formatMachineLabel(activeMachineValue, str(decision.machineLabel) || proposedMachineLabel)
      : machineChoice?.label ??
        machineOptions.find((o) => o.value.toLowerCase() === activeMachineValue.toLowerCase())?.label ??
        proposedMachineLabel;

  // Keyboard shortcuts 1–4 while pending & manageable (when focus isn't in another text field).
  React.useEffect(() => {
    if (!pending || !canManage || busy !== null) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const targetEl = e.target as HTMLElement | null;
      if (
        targetEl &&
        (targetEl.tagName === "INPUT" ||
          targetEl.tagName === "TEXTAREA" ||
          targetEl.tagName === "SELECT" ||
          targetEl.isContentEditable)
      ) {
        return;
      }
      const keyNum = Number(e.key);
      if (!Number.isInteger(keyNum) || keyNum < 1 || keyNum > 4) return;
      // When multiple pending cards are mounted (e.g. chat + Outcomes side panel), only the card
      // currently containing focus handles the shortcut; otherwise only the newest pending card.
      const pendingCards = Array.from(document.querySelectorAll('[data-slot="approve-goal-card"][data-pending="true"]'));
      const node = cardRef.current;
      if (!node) return;
      const active = document.activeElement;
      const focusedCard = active ? pendingCards.find((el) => el.contains(active)) : undefined;
      if (focusedCard) {
        if (focusedCard !== node) return;
      } else if (pendingCards.length > 0 && pendingCards[pendingCards.length - 1] !== node) {
        return;
      }

      e.preventDefault();
      if (keyNum === 4) {
        setSelected("custom");
        requestAnimationFrame(() => customInputRef.current?.focus());
      } else if (keyNum - 1 < tiers.length) {
        setSelected(keyNum - 1);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [pending, canManage, busy, tiers.length]);

  const activeTier = selected === "custom" ? null : tiers[selected] ?? tiers[defaultIdx];
  const customUsd = parseUsdInput(customDraft);
  const chosenOneTime = selected === "custom" ? customUsd : activeTier?.oneTimeUsd ?? null;
  // For explicit tiers, use that tier's own recurring amount (never inject fallbackRecurring onto a
  // one-time-only tier); for Custom, carry proposal-wide fallbackRecurring if set.
  const chosenRecurring = selected === "custom" ? fallbackRecurring : activeTier?.recurringUsd;
  const chosenPeriod = selected === "custom" ? fallbackPeriod : activeTier?.recurringPeriod || fallbackPeriod;
  const validAmount =
    selected === "custom"
      ? customUsd !== null && customUsd > 0
      : (chosenOneTime !== null && chosenOneTime > 0) ||
        (chosenRecurring !== undefined && chosenRecurring > 0);

  const approveAmountText = validAmount
    ? formatBudgetShape(chosenOneTime ?? 0, chosenRecurring, chosenPeriod)
    : "";
  const approveLabel = approveAmountText ? `Approve ${approveAmountText}` : "Approve";

  const handleApprove = () => {
    if (!validAmount) return;
    run(
      "approve",
      approve.mutateAsync({
        id: outcome.id,
        input: {
          requestId: request.id,
          ...(selected === "custom"
            ? { oneTimeUsd: chosenOneTime ?? 0 }
            : { tierIndex: selected, oneTimeUsd: activeTier?.oneTimeUsd }),
          ...(chosenRecurring && chosenRecurring > 0
            ? { recurringUsd: chosenRecurring, recurringPeriod: (chosenPeriod || "monthly") as "weekly" | "monthly" }
            : {}),
          machine: activeMachineValue,
          machineLabel: activeMachineLabel,
          models,
        },
      }),
    );
  };

  const handleDismiss = () => {
    run("dismiss", act.mutateAsync({ id: outcome.id, action: "dismiss" }));
  };

  const grantedOneTime = num(decision.oneTimeUsd) ?? fallbackOneTime ?? 0;
  const grantedRecurring = num(decision.recurringUsd) ?? fallbackRecurring;
  const grantedPeriod = str(decision.recurringPeriod) || fallbackPeriod;
  const grantedShape = formatBudgetShape(grantedOneTime, grantedRecurring, grantedPeriod);

  const cloudOpts = machineOptions.filter((o) => o.group === "cloud");
  const localOpts = machineOptions.filter((o) => o.group === "local");
  const proofFallback = cadence
    ? `Measured with the same method as baseline · checks ${cadence}`
    : `Measured by ${outcome.metric}`;

  return (
    <div
      ref={cardRef}
      data-slot="approve-goal-card"
      data-pending={pending ? "true" : undefined}
      data-decided={decided ?? undefined}
      className={cn(
        "flex w-full max-w-[640px] flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card px-4 py-3.5",
        superseded && "opacity-60",
        className,
      )}
    >
      {/* Top bar: Needs you + kind chip + subtle dismiss × */}
      <div className="flex items-center justify-between gap-2">
        <span className="text-caption text-muted-foreground-2">
          {pending ? "Needs you" : decided === "accepted" ? "Approved" : superseded ? "Superseded" : "Dismissed"}
        </span>
        <div className="flex items-center gap-1.5">
          <OutcomeKindChip kind={kind} />
          {pending && canManage && (
            <Button variant="ghost"
              type="button"
              aria-label="Dismiss goal"
              disabled={busy !== null}
              onClick={handleDismiss}
              className="inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-3 outline-none transition-colors duration-100 hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 disabled:pointer-events-none disabled:opacity-50"
            >
              <X className="size-3.5" />
            </Button>
          )}
          {decided === "accepted" && (
            <Check className="size-(--icon-sm) shrink-0 text-[var(--chart-6)]" aria-label="Approved" />
          )}
        </div>
      </div>

      {/* Title, metric line, and one-paragraph why/how */}
      <div className="flex flex-col gap-1">
        <h3 className="text-[14px] leading-5 font-semibold tracking-[-0.01em] text-foreground">
          Approve goal: {outcome.title}
        </h3>
        <div className="flex flex-wrap items-baseline gap-x-1.5 text-caption">
          <span className="font-medium text-foreground">{outcome.metric}</span>
          {baseline != null && target != null ? (
            <span className="text-muted-foreground-1 tabular-nums">
              {formatMetricValue(baseline, outcome.unit)} → {formatMetricValue(target, outcome.unit)}
            </span>
          ) : target != null ? (
            <span className="text-muted-foreground-1 tabular-nums">
              Target {formatMetricValue(target, outcome.unit)}
            </span>
          ) : baseline != null ? (
            <span className="text-muted-foreground-1 tabular-nums">
              Baseline {formatMetricValue(baseline, outcome.unit)}
            </span>
          ) : null}
        </div>
        {summary && (
          <p className="mt-0.5 text-caption leading-[1.45] text-muted-foreground-1">
            <InlineCodeText text={summary} />
          </p>
        )}
      </div>

      {/* Budget limit tiers (3 AI-proposed + Custom, keyboard 1–4) */}
      {pending && (
        <div className="flex flex-col gap-1.5">
          <span className="text-caption font-medium text-foreground">Budget limit</span>
          <div
            role="radiogroup"
            aria-label="Budget limit"
            className="grid grid-cols-2 gap-2 sm:grid-cols-4"
          >
            {tiers.map((tier, idx) => {
              const isSelected = selected === idx;
              const tierAmount =
                tier.oneTimeUsd > 0
                  ? formatUsd(tier.oneTimeUsd)
                  : formatBudgetShape(0, tier.recurringUsd, tier.recurringPeriod);
              return (
                <Button variant="ghost"
                  key={`${idx}-${tier.oneTimeUsd}-${tier.label}`}
                  type="button"
                  role="radio"
                  aria-checked={isSelected}
                  disabled={!canManage || busy !== null}
                  data-slot="budget-tier"
                  data-tier={idx + 1}
                  data-selected={isSelected ? "true" : undefined}
                  onClick={() => setSelected(idx)}
                  className={cn(
                    "group flex min-w-0 flex-col gap-1 rounded-[6px] border-[0.5px] px-2.5 py-2 text-left outline-none transition-[border-color,background-color,box-shadow] duration-150 ease-out motion-reduce:transition-none focus-visible:ring-2 focus-visible:ring-ring/25",
                    canManage ? "cursor-pointer" : "cursor-default",
                    isSelected
                      ? "border-foreground/50 bg-secondary/75 ring-1 ring-foreground/12"
                      : "border-border-2 bg-card hover:border-border-3 hover:bg-card-hover",
                  )}
                >
                  <div className="flex w-full items-center gap-1.5">
                    <span
                      aria-hidden="true"
                      className={cn(
                        "inline-flex size-[18px] shrink-0 items-center justify-center rounded-[4px] border-[0.5px] text-[11px] leading-none font-medium tabular-nums transition-colors duration-100",
                        isSelected
                          ? "border-foreground bg-foreground text-background"
                          : "border-border-2 bg-secondary/80 text-muted-foreground-1",
                      )}
                    >
                      {idx + 1}
                    </span>
                    <span className="truncate text-[13px] leading-5 font-semibold tracking-[-0.01em] text-foreground tabular-nums">
                      {tierAmount}
                    </span>
                    {tier.suggested && (
                      <span className="ml-auto shrink-0 text-[11px] font-medium text-muted-foreground-2">
                        Suggested
                      </span>
                    )}
                  </div>
                  <span className="line-clamp-2 pl-[24px] text-[11px] leading-4 text-muted-foreground-2">
                    {tier.label}
                  </span>
                </Button>
              );
            })}

            {/* Option 4: Custom */}
            <div
              role="radio"
              tabIndex={canManage ? 0 : -1}
              aria-checked={selected === "custom"}
              data-slot="budget-tier"
              data-tier="4"
              data-selected={selected === "custom" ? "true" : undefined}
              onClick={() => {
                if (!canManage || busy !== null) return;
                setSelected("custom");
                requestAnimationFrame(() => customInputRef.current?.focus());
              }}
              onKeyDown={(e) => {
                if (!canManage || busy !== null) return;
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  setSelected("custom");
                  requestAnimationFrame(() => customInputRef.current?.focus());
                }
              }}
              className={cn(
                "flex min-w-0 flex-col gap-1 rounded-[6px] border-[0.5px] px-2.5 py-2 text-left outline-none transition-[border-color,background-color,box-shadow] duration-150 ease-out motion-reduce:transition-none focus-visible:ring-2 focus-visible:ring-ring/25",
                canManage ? "cursor-pointer" : "cursor-default",
                selected === "custom"
                  ? "border-foreground/50 bg-secondary/75 ring-1 ring-foreground/12"
                  : "border-border-2 bg-card hover:border-border-3 hover:bg-card-hover",
              )}
            >
              <div className="flex w-full items-center gap-1.5">
                <span
                  aria-hidden="true"
                  className={cn(
                    "inline-flex size-[18px] shrink-0 items-center justify-center rounded-[4px] border-[0.5px] text-[11px] leading-none font-medium tabular-nums transition-colors duration-100",
                    selected === "custom"
                      ? "border-foreground bg-foreground text-background"
                      : "border-border-2 bg-secondary/80 text-muted-foreground-1",
                  )}
                >
                  4
                </span>
                <span className="truncate text-[13px] leading-5 font-medium text-foreground">Custom</span>
              </div>
              <div className="pl-[24px]">
                {selected === "custom" && canManage ? (
                  <label className="flex items-baseline gap-0.5 text-[12px] leading-4 text-foreground tabular-nums">
                    <span className="text-muted-foreground-2">$</span>
                    <Input
                      ref={customInputRef}
                      data-slot="custom-budget-input"
                      aria-label="Custom budget limit in USD"
                      inputMode="decimal"
                      placeholder="0"
                      value={customDraft}
                      onClick={(e) => e.stopPropagation()}
                      onChange={(e) => setCustomDraft(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && validAmount) {
                          e.preventDefault();
                          handleApprove();
                        }
                        if (e.key === "Escape") {
                          e.currentTarget.blur();
                        }
                      }}
                      className="w-full min-w-0 border-0 bg-transparent p-0 text-[12px] leading-4 font-medium text-foreground tabular-nums outline-none placeholder:text-muted-foreground-3"
                    />
                  </label>
                ) : (
                  <span className="block truncate text-[11px] leading-4 text-muted-foreground-2 tabular-nums">
                    {customUsd != null ? formatUsd(customUsd) : "Set your own"}
                  </span>
                )}
              </div>
            </div>
          </div>
          {chosenRecurring !== undefined && chosenRecurring > 0 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              Includes {formatBudgetShape(0, chosenRecurring, chosenPeriod)} recurring for scheduled checks
            </span>
          )}
        </div>
      )}

      {/* Structured details: Machines, Models, Proof */}
      <dl className="grid grid-cols-[68px_minmax(0,1fr)] items-baseline gap-x-3 gap-y-2 text-caption">
        <dt className="text-muted-foreground-2">Machines</dt>
        <dd className="min-w-0 text-foreground">
          {pending && canManage && machineOptions.length > 0 ? (
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button variant="ghost"
                    type="button"
                    data-slot="approval-machine-trigger"
                    disabled={busy !== null}
                    className="-mx-1.5 -my-0.5 inline-flex max-w-full cursor-pointer items-center gap-1 rounded-[4px] px-1.5 py-0.5 text-left text-caption text-foreground outline-none transition-colors duration-100 hover:bg-secondary/80 focus-visible:ring-2 focus-visible:ring-ring/25 disabled:pointer-events-none disabled:opacity-55"
                  />
                }
              >
                <span className="truncate">{activeMachineLabel}</span>
                <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" className="min-w-72">
                {cloudOpts.length > 0 && (
                  <>
                    <DropdownMenuLabel>Cloud</DropdownMenuLabel>
                    {cloudOpts.map((opt) => {
                      const active = opt.value.toLowerCase() === activeMachineValue.toLowerCase();
                      return (
                        <DropdownMenuItem
                          key={opt.value}
                          onClick={() => setMachineChoice({ value: opt.value, label: opt.label })}
                        >
                          <span className="min-w-0 flex-1 truncate">{opt.label}</span>
                          {opt.proposed && <span className="text-micro text-muted-foreground-3">Proposed</span>}
                          {active && <Check className="size-3.5 shrink-0 text-foreground" />}
                        </DropdownMenuItem>
                      );
                    })}
                  </>
                )}
                {cloudOpts.length > 0 && localOpts.length > 0 && <DropdownMenuSeparator />}
                {localOpts.length > 0 && (
                  <>
                    <DropdownMenuLabel>Local</DropdownMenuLabel>
                    {localOpts.map((opt) => {
                      const active = opt.value.toLowerCase() === activeMachineValue.toLowerCase();
                      return (
                        <DropdownMenuItem
                          key={opt.value}
                          onClick={() => setMachineChoice({ value: opt.value, label: opt.label })}
                        >
                          <span className="min-w-0 flex-1 truncate">{opt.label}</span>
                          {opt.proposed && <span className="text-micro text-muted-foreground-3">Proposed</span>}
                          {active && <Check className="size-3.5 shrink-0 text-foreground" />}
                        </DropdownMenuItem>
                      );
                    })}
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          ) : (
            <span>{activeMachineLabel}</span>
          )}
        </dd>

        <dt className="text-muted-foreground-2">Models</dt>
        <dd className="min-w-0 text-foreground">{models}</dd>

        <dt className="text-muted-foreground-2">Proof</dt>
        <dd className="min-w-0 leading-[1.45] text-foreground">
          <InlineCodeText text={proof || proofFallback} />
          {proof && cadence && (
            <span className="text-muted-foreground-2"> · Checks {cadence}</span>
          )}
        </dd>
      </dl>

      {/* Footer: Dismiss + Nothing is spent until you approve + Approve $X */}
      <div className="flex flex-wrap items-center justify-between gap-x-2.5 gap-y-2 border-t-[0.5px] border-border-1 pt-2.5">
        {pending && canManage ? (
          <>
            <span className="w-full text-caption text-muted-foreground-3 sm:order-2 sm:ml-auto sm:w-auto">
              Nothing is spent until you approve
            </span>
            <Button variant="outline" size="sm" className="sm:order-1" disabled={busy !== null} onClick={handleDismiss}>
              {busy === "dismiss" && <DotGridLoader size={9} label="Dismissing" />}
              Dismiss
            </Button>
            <Button
              {...decisionPrimary}
              size="sm"
              className="sm:order-3"
              data-slot="approve-goal-submit"
              disabled={busy !== null || !validAmount}
              onClick={handleApprove}
            >
              {busy === "approve" && <DotGridLoader size={9} label="Approving" />}
              {approveLabel}
            </Button>
          </>
        ) : pending ? (
          <span className="text-caption text-muted-foreground-3">Waiting for the captain's owner</span>
        ) : superseded ? (
          <span className="text-caption text-muted-foreground-3">Replaced by a newer proposal</span>
        ) : decided === "accepted" ? (
          <span data-slot="approve-decided-line" className="text-caption text-muted-foreground-3 tabular-nums">
            Approved {grantedShape}
            {activeMachineLabel ? ` · ${activeMachineLabel}` : ""}
            {request.decidedByName ? ` · by ${request.decidedByName}` : ""}
          </span>
        ) : (
          <span data-slot="approve-decided-line" className="text-caption text-muted-foreground-3">
            Dismissed{request.decidedByName ? ` by ${request.decidedByName}` : ""}
          </span>
        )}
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Legacy settled TrackCard (historical pre-TON-226 transcripts)               */
/* -------------------------------------------------------------------------- */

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
            <Button {...decisionPrimary} size="sm" disabled={busy !== null} onClick={() => run("track", act.mutateAsync({ id: outcome.id, action: "track" }))}>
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

/* -------------------------------------------------------------------------- */
/* Top-up BudgetCard & CompleteCard                                            */
/* -------------------------------------------------------------------------- */

function parseBudgetUsd(raw: string): number | null {
  const t = raw.replace(/[$,\s]/g, "");
  if (t === "") return 0;
  const n = Number(t);
  return Number.isFinite(n) && n >= 0 && n <= 1_000_000 ? n : null;
}

/** Wraps useBudgetDecision so every submit binds the decision to this exact pending requestId. */
export function useBoundBudgetDecision(outcomeId: string, requestId: string, ask: BudgetAsk): BudgetDecision {
  const base = useBudgetDecision(outcomeId, ask);
  const decide = useDecideOutcomeBudget();
  const [busy, setBusy] = React.useState(false);
  const submit = (approve: boolean) => {
    if (approve && base.mode === "change" && !base.valid) return;
    setBusy(true);
    const trimmed = base.note.trim() || undefined;
    const o = parseBudgetUsd(base.oneTime);
    const r = base.hasRecurring ? parseBudgetUsd(base.recurring) : 0;
    const input = !approve
      ? { approve: false, requestId, note: trimmed }
      : base.mode === "change"
        ? { approve: true, requestId, oneTimeUsd: o!, recurringUsd: base.hasRecurring ? r! : undefined, note: trimmed }
        : { approve: true, requestId, note: trimmed };
    decide
      .mutateAsync({ id: outcomeId, input })
      .then(base.reset)
      .catch((err: Error) => toast.error(err.message || "That didn't work"))
      .finally(() => setBusy(false));
  };
  return { ...base, busy: busy || base.busy, submit };
}

function BudgetCard({ request, outcome }: { request: OutcomeRequestView; outcome: Outcome }): React.JSX.Element {
  const decided = decidedState(request);
  const pending = request.state === "pending";
  const canManage = outcome.canManage !== false;
  const askedOneTime = num(request.payload.oneTimeUsd) ?? 0;
  const askedRecurring = num(request.payload.recurringUsd);
  const period = String(request.payload.recurringPeriod ?? "");
  const ask = { oneTimeUsd: askedOneTime, recurringUsd: askedRecurring, recurringPeriod: period };
  const grantedOneTime = num(request.decision?.oneTimeUsd) ?? askedOneTime;
  const grantedRecurring = request.decision ? num(request.decision.recurringUsd) ?? askedRecurring : askedRecurring;
  const note = typeof request.decision?.note === "string" ? request.decision.note : "";
  const changed =
    decided === "accepted" && (grantedOneTime !== askedOneTime || (askedRecurring ?? 0) !== (grantedRecurring ?? 0));
  const target = num(request.payload.target) ?? outcome.target ?? undefined;
  const d = useBoundBudgetDecision(outcome.id, request.id, ask);
  return (
    <CardShell
      title={outcome.title}
      decided={decided === "declined" ? null : decided}
      quiet={request.decidedByName === "superseded" || request.decidedByName === "withdrawn"}
      footer={
        pending && canManage ? (
          <div className="flex flex-col gap-2.5">
            <DecisionNote d={d} placeholder={d.mode === "decline" ? "Why not? (optional)" : "A note for the captain (optional)"} />
            <DecisionActions d={d} />
          </div>
        ) : pending ? (
          <span className="text-caption text-muted-foreground-3">Waiting for the captain's owner</span>
        ) : request.decidedByName === "superseded" ? (
          <span className="text-caption text-muted-foreground-3">Replaced by a newer request</span>
        ) : request.decidedByName === "withdrawn" ? (
          <span className="text-caption text-muted-foreground-3">No longer needed: spend is back under the budget</span>
        ) : (
          <span data-slot="budget-decided-line" className="text-caption text-muted-foreground-3">
            {budgetDecidedLine({
              approved: decided === "accepted",
              granted: changed ? formatBudgetShape(grantedOneTime, grantedRecurring, period) : null,
              asked: formatBudgetShape(askedOneTime, askedRecurring, period),
              requester: request.fromName,
              decider: request.decidedByName,
              note,
            })}
          </span>
        )
      }
    >
      <BudgetFigures
        outcome={outcome}
        ask={ask}
        d={pending ? d : undefined}
        target={target}
        granted={decided === "accepted" ? { oneTimeUsd: grantedOneTime, recurringUsd: grantedRecurring } : undefined}
      />
    </CardShell>
  );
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
              {...decisionPrimary}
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
