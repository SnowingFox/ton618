import * as React from "react";
import { CircleDollarSign, MoreHorizontal, Repeat, Target } from "lucide-react";
import { useDecideOutcomeBudget, type Outcome, type OutcomeBudgetPeriod } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { decisionPrimary } from "./decision-primary";
import { formatBudgetShape, formatMetricNumber, formatUsd, metricUnitSuffix } from "./outcome-model";

/** What the captain asked for (the pending budget request). */
export interface BudgetAsk {
  oneTimeUsd: number;
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod | string;
}

function parseUsd(raw: string): number | null {
  const t = raw.replace(/[$,\s]/g, "");
  if (t === "") return 0;
  const n = Number(t);
  return Number.isFinite(n) && n >= 0 && n <= 1_000_000 ? n : null;
}

const periodNoun = (p?: string) => (p === "weekly" ? "week" : "month");
const periodTitle = (p?: string) => (p === "weekly" ? "Weekly" : "Monthly");

/* -------------------------------------------------------------------------- */
/* Figures: a small soft icon tile, a muted label, a big number + muted unit  */
/* (ref: Devin's budget card)                                                 */
/* -------------------------------------------------------------------------- */

export function FigureRow({
  icon,
  label,
  hint,
  children,
}: {
  icon: React.ReactNode;
  label: string;
  /** The explanation lives in a tooltip on the label, never in it. */
  hint?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  const labelEl = <span className="text-label text-foreground">{label}</span>;
  return (
    <div data-slot="budget-figure" className="flex items-start gap-2.5">
      <span className="mt-0.5 inline-flex size-5 shrink-0 items-center justify-center rounded-[4px] bg-secondary text-muted-foreground-1 [&_svg]:size-3">
        {icon}
      </span>
      <div className="flex min-w-0 flex-col gap-0.5">
        {hint ? (
          <Tooltip>
            <TooltipTrigger render={<span className="w-fit cursor-default" />}>{labelEl}</TooltipTrigger>
            <TooltipContent side="top">{hint}</TooltipContent>
          </Tooltip>
        ) : (
          labelEl
        )}
        <span className="flex min-w-0 items-baseline gap-1.5">{children}</span>
      </div>
    </div>
  );
}

const NUMBER = "text-[20px] leading-6 font-medium tracking-[-0.01em] text-foreground tabular-nums";
const UNIT = "truncate text-label text-muted-foreground-2";

/** A big number that becomes a borderless numeric input of the same size while editing. */
function MoneyFigure({
  value,
  editing,
  draft,
  onDraft,
  suffix,
  autoFocus,
  label,
}: {
  value: number;
  editing: boolean;
  draft: string;
  onDraft: (v: string) => void;
  suffix?: string;
  autoFocus?: boolean;
  label: string;
}): React.JSX.Element {
  if (!editing) {
    return (
      <>
        <span className={NUMBER}>{formatUsd(value)}</span>
        {suffix && <span className={UNIT}>{suffix}</span>}
      </>
    );
  }
  return (
    <>
      <span className={cn(NUMBER, "text-muted-foreground-2")}>$</span>
      <input
        data-slot="budget-inline-input"
        aria-label={label}
        inputMode="decimal"
        autoFocus={autoFocus}
        value={draft}
        onChange={(e) => onDraft(e.target.value)}
        size={Math.max(2, draft.length)}
        className={cn(
          NUMBER,
          "-ml-1 min-w-0 border-0 bg-transparent p-0 outline-none underline decoration-border-3 decoration-dotted underline-offset-4 focus:decoration-foreground/40",
        )}
      />
      {suffix && <span className={UNIT}>{suffix}</span>}
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* The decision itself                                                         */
/* -------------------------------------------------------------------------- */

type Mode = "idle" | "change" | "decline";

/**
 * Owner's budget decision state (TON-181): approve the ask as is (one quiet Approve), change the
 * amounts inline and approve those, or decline. Change and decline sit behind one ⋯ menu; both
 * take an optional one-line note that appears only when asked for.
 */
export function useBudgetDecision(outcomeId: string, ask: BudgetAsk) {
  const decide = useDecideOutcomeBudget();
  const hasRecurring = (ask.recurringUsd ?? 0) > 0;
  const [mode, setMode] = React.useState<Mode>("idle");
  const [oneTime, setOneTime] = React.useState(String(ask.oneTimeUsd));
  const [recurring, setRecurring] = React.useState(hasRecurring ? String(ask.recurringUsd) : "");
  const [noteOpen, setNoteOpen] = React.useState(false);
  const [note, setNote] = React.useState("");
  /** A note belongs to its choice: switching between Change amount and Decline drops it (TON-341 L1). */
  const switchMode = (next: Mode) => {
    if (next !== mode) {
      setNote("");
      setNoteOpen(false);
    }
    setMode(next);
  };
  const [busy, setBusy] = React.useState(false);
  const reset = React.useCallback(() => {
    setMode("idle");
    setOneTime(String(ask.oneTimeUsd));
    setRecurring(hasRecurring ? String(ask.recurringUsd) : "");
    setNoteOpen(false);
    setNote("");
  }, [ask.oneTimeUsd, ask.recurringUsd, hasRecurring]);
  const o = parseUsd(oneTime);
  const r = hasRecurring ? parseUsd(recurring) : 0;
  const valid = o !== null && r !== null && (o > 0 || (r ?? 0) > 0);
  const changed = mode === "change" && valid && (o !== ask.oneTimeUsd || (hasRecurring && r !== ask.recurringUsd));
  /** `asAsked`: approve the amount as asked, without the note (the one-click option, TON-341). */
  const submit = (approve: boolean, asAsked = false): Promise<boolean> => {
    const changing = mode === "change" && !asAsked;
    if (approve && changing && !valid) return Promise.resolve(false);
    setBusy(true);
    const trimmed = asAsked ? undefined : note.trim() || undefined;
    const input = !approve
      ? { approve: false, note: trimmed }
      : changing
        ? { approve: true, oneTimeUsd: o!, recurringUsd: hasRecurring ? r! : undefined, note: trimmed }
        : { approve: true, note: trimmed };
    return decide
      .mutateAsync({ id: outcomeId, input })
      .then(() => (reset(), true))
      .catch((err: Error) => (toast.error(err.message || "That didn't work"), false))
      .finally(() => setBusy(false));
  };
  /** The changed amount ("$40 + $5/mo") while it is valid. */
  const grantedShape = valid ? formatBudgetShape(o!, hasRecurring ? r! : undefined, String(ask.recurringPeriod ?? "")) : "";
  const approveLabel = mode === "change" && valid ? `Approve ${grantedShape}` : "Approve";
  return {
    mode, setMode: switchMode, reset, hasRecurring, oneTime, setOneTime, recurring, setRecurring,
    noteOpen, setNoteOpen, note, setNote, busy, valid, changed, submit, approveLabel, grantedShape,
  };
}
export type BudgetDecision = ReturnType<typeof useBudgetDecision>;

/** The chat cards' note: borderless, one line, no field frame. */
const INLINE_NOTE =
  "min-h-0 rounded-none border-0 bg-transparent p-0 text-caption placeholder:text-muted-foreground-3 focus-visible:shadow-none";

/** The optional note: a quiet "Add a note" link that becomes a borderless one-line field. */
export function DecisionNote({
  d,
  placeholder,
  className,
}: {
  d: BudgetDecision;
  placeholder: string;
  /** Replaces the borderless chat look (the outcome ask card keeps the Textarea field frame). */
  className?: string;
}): React.JSX.Element | null {
  if (d.mode === "idle") return null;
  if (!d.noteOpen) {
    return (
      <button
        type="button"
        onClick={() => d.setNoteOpen(true)}
        className="w-fit cursor-pointer text-caption text-muted-foreground-2 outline-none hover:text-foreground focus-visible:text-foreground"
      >
        Add a note
      </button>
    );
  }
  return (
    <Textarea
      data-slot="budget-note"
      autoFocus
      rows={1}
      maxLength={280}
      value={d.note}
      placeholder={placeholder}
      onChange={(e) => d.setNote(e.target.value.replace(/\n/g, " "))}
      onKeyDown={(e) => {
        // Enter that confirms an IME composition (Chinese input) is never a decision (TON-341 M2).
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          e.stopPropagation();
          void d.submit(d.mode !== "decline");
        }
        if (e.key === "Escape") {
          e.stopPropagation();
          d.reset();
        }
      }}
      className={cn("resize-none overflow-hidden", className ?? INLINE_NOTE)}
    />
  );
}

/**
 * The action line: ONE quiet outline primary and a ghost ⋯ (Change amount, Decline). While
 * changing or declining, the ⋯ gives way to Cancel.
 */
export function DecisionActions({
  d,
  primaryLabel,
  className,
}: {
  d: BudgetDecision;
  /** The idle primary ("Approve", "Add $20"). */
  primaryLabel?: string;
  className?: string;
}): React.JSX.Element {
  const declining = d.mode === "decline";
  return (
    <div data-slot="budget-decision" className={cn("flex items-center gap-1", className)}>
      <Button
        {...decisionPrimary}
        size="sm"
        disabled={d.busy || (d.mode === "change" && !d.valid)}
        onClick={() => d.submit(!declining)}
      >
        {d.busy && <DotGridLoader size={9} label={declining ? "Declining" : "Approving"} />}
        {declining ? "Decline" : d.mode === "change" ? d.approveLabel : (primaryLabel ?? "Approve")}
      </Button>
      {d.mode === "idle" ? (
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label="More budget choices" disabled={d.busy} />}>
            <MoreHorizontal />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-44">
            <DropdownMenuItem onClick={() => d.setMode("change")}>Change amount</DropdownMenuItem>
            <DropdownMenuItem onClick={() => d.setMode("decline")}>Decline</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : (
        <Button variant="ghost" size="sm" disabled={d.busy} onClick={d.reset}>
          Cancel
        </Button>
      )}
    </div>
  );
}

/** Target + Lifetime + Monthly figures of a budget ask; the money turns editable in Change. */
export function BudgetFigures({
  outcome,
  ask,
  d,
  target,
  granted,
}: {
  outcome: Pick<Outcome, "metric" | "unit">;
  ask: BudgetAsk;
  d?: BudgetDecision;
  target?: number | null;
  /** A decided card shows what was granted. */
  granted?: { oneTimeUsd: number; recurringUsd?: number };
}): React.JSX.Element {
  const editing = d?.mode === "change";
  const oneTime = granted?.oneTimeUsd ?? ask.oneTimeUsd;
  const recurring = granted ? granted.recurringUsd : ask.recurringUsd;
  const period = String(ask.recurringPeriod ?? "");
  const unit = metricUnitSuffix(outcome.unit);
  return (
    <div className="flex flex-col gap-3">
      {target != null && (
        <FigureRow icon={<Target />} label="Target">
          <span className={NUMBER}>{formatMetricNumber(target)}</span>
          <span className={UNIT}>
            {unit ? `${unit} · ` : ""}
            {outcome.metric}
          </span>
        </FigureRow>
      )}
      {(oneTime > 0 || editing) && (
        <FigureRow icon={<CircleDollarSign />} label="Lifetime budget" hint="One-time. It never resets; more budget later adds to it.">
          <MoneyFigure
            label="Lifetime budget"
            value={oneTime}
            editing={editing}
            draft={d?.oneTime ?? ""}
            onDraft={(v) => d?.setOneTime(v)}
            autoFocus
          />
        </FigureRow>
      )}
      {(recurring ?? 0) > 0 && (
        <FigureRow
          icon={<Repeat />}
          label={`${periodTitle(period)} budget`}
          hint={`Every ${periodNoun(period)}, counted from the first approval. Unused money doesn't roll over.`}
        >
          <MoneyFigure
            label={`${periodTitle(period)} budget`}
            value={recurring ?? 0}
            editing={editing}
            draft={d?.recurring ?? ""}
            onDraft={(v) => d?.setRecurring(v)}
          />
        </FigureRow>
      )}
    </div>
  );
}

/**
 * The decided budget card's one muted line (TON-181): "Approved by Alex Kim · “note”"; when the
 * amount differs, "Approved $40 + $5/mo of $80 + $10/mo asked by Release captain · Alex Kim:
 * “note”"; "Declined by Alex Kim · “note”". The ask is the captain's, the decision the person's.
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
  return quoted ? `${head} · ${quoted}` : head;
}
