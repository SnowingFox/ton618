import * as React from "react";
import { useDecideOutcomeBudget, type Outcome, type OutcomeBudgetPeriod } from "@ton618/core";
import { Button, DotGridLoader, Input, Popover, PopoverContent, PopoverTrigger, cn, toast } from "@ton618/ui";
import { formatBudgetShape, formatUsd } from "./outcome-model";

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

const periodWord = (p?: string) => (p === "weekly" ? "week" : "month");

/**
 * The owner's budget decision (TON-181, Devin parity): approve the full amount (one click, as
 * before), approve a different amount, or decline. The two popovers take an optional one-line note
 * the captain reads; the amount popover opens prefilled with the full ask, so "approve the full
 * amount with a note" is that popover unchanged. Used on the transcript card, the outcome page's
 * request row and the paused row.
 */
export function BudgetDecisionControls({
  outcome,
  ask,
  approveLabel = "Approve",
  size = "sm",
  className,
}: {
  outcome: Pick<Outcome, "id">;
  ask: BudgetAsk;
  approveLabel?: string;
  size?: "sm";
  className?: string;
}): React.JSX.Element {
  const decide = useDecideOutcomeBudget();
  const [busy, setBusy] = React.useState<"approve" | "amount" | "decline" | null>(null);
  const run = (key: "approve" | "amount" | "decline", input: Parameters<typeof decide.mutateAsync>[0]["input"], close?: () => void) => {
    setBusy(key);
    decide
      .mutateAsync({ id: outcome.id, input })
      .then(() => close?.())
      .catch((err: Error) => toast.error(err.message || "That didn't work"))
      .finally(() => setBusy(null));
  };
  return (
    <div data-slot="budget-decision" className={cn("flex items-center gap-1.5", className)}>
      <NotePopover
        label="Decline"
        title="Decline the request"
        hint="The captain doesn't start crew work for it and may re-plan or ask for less."
        confirmLabel="Decline"
        busy={busy === "decline"}
        disabled={busy !== null}
        onConfirm={(note, close) => run("decline", { approve: false, note: note || undefined }, close)}
      />
      <AmountPopover
        ask={ask}
        busy={busy === "amount"}
        disabled={busy !== null}
        onConfirm={(oneTimeUsd, recurringUsd, note, close) =>
          run("amount", { approve: true, oneTimeUsd, recurringUsd, note: note || undefined }, close)
        }
      />
      <Button variant="outline" size={size} disabled={busy !== null} onClick={() => run("approve", { approve: true })}>
        {busy === "approve" && <DotGridLoader size={9} label="Approving" />}
        {approveLabel}
      </Button>
    </div>
  );
}

function NoteField({ value, onChange, onEnter }: { value: string; onChange: (v: string) => void; onEnter: () => void }) {
  return (
    <label className="flex flex-col gap-1">
      <span className="text-caption text-muted-foreground-2">Note for the captain (optional)</span>
      <Input
        value={value}
        maxLength={280}
        placeholder="One line"
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            onEnter();
          }
        }}
      />
    </label>
  );
}

function NotePopover({
  label,
  title,
  hint,
  confirmLabel,
  busy,
  disabled,
  onConfirm,
}: {
  label: string;
  title: string;
  hint?: string;
  confirmLabel: string;
  busy: boolean;
  disabled: boolean;
  onConfirm: (note: string, close: () => void) => void;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [note, setNote] = React.useState("");
  React.useEffect(() => {
    if (open) setNote("");
  }, [open]);
  const confirm = () => onConfirm(note.trim(), () => setOpen(false));
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<Button variant="ghost" size="sm" disabled={disabled} />}>
        {busy && <DotGridLoader size={9} label={label} />}
        {label}
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72" data-slot="budget-decision-popover">
        <div className="flex flex-col gap-1">
          <span className="text-label font-medium text-foreground">{title}</span>
          {hint && <span className="text-caption text-muted-foreground-2">{hint}</span>}
        </div>
        <NoteField value={note} onChange={setNote} onEnter={confirm} />
        <div className="flex justify-end gap-1.5">
          <Button variant="ghost" size="sm" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={confirm}>
            {busy && <DotGridLoader size={9} label={confirmLabel} />}
            {confirmLabel}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

function AmountPopover({
  ask,
  busy,
  disabled,
  onConfirm,
}: {
  ask: BudgetAsk;
  busy: boolean;
  disabled: boolean;
  onConfirm: (oneTimeUsd: number, recurringUsd: number | undefined, note: string, close: () => void) => void;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [oneTime, setOneTime] = React.useState("");
  const [recurring, setRecurring] = React.useState("");
  const [note, setNote] = React.useState("");
  const hasRecurring = (ask.recurringUsd ?? 0) > 0;
  React.useEffect(() => {
    if (!open) return;
    setOneTime(String(ask.oneTimeUsd));
    setRecurring(hasRecurring ? String(ask.recurringUsd) : "");
    setNote("");
  }, [open, ask.oneTimeUsd, ask.recurringUsd, hasRecurring]);
  const o = parseUsd(oneTime);
  const r = hasRecurring ? parseUsd(recurring) : 0;
  const valid = o !== null && r !== null && (o > 0 || (r ?? 0) > 0);
  const confirm = () => {
    if (!valid) return;
    onConfirm(o!, hasRecurring ? r! : undefined, note.trim(), () => setOpen(false));
  };
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<Button variant="ghost" size="sm" disabled={disabled} />}>
        {busy && <DotGridLoader size={9} label="Approving" />}
        Different amount
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72" data-slot="budget-amount-popover">
        <div className="flex flex-col gap-1">
          <span className="text-label font-medium text-foreground">Approve a different amount</span>
          <span className="text-caption text-muted-foreground-2">
            Asked: {formatBudgetShape(ask.oneTimeUsd, ask.recurringUsd, String(ask.recurringPeriod ?? ""))}
          </span>
        </div>
        <label className="flex flex-col gap-1">
          <span className="text-caption text-muted-foreground-2">Lifetime (one-time, never resets)</span>
          <Input inputMode="decimal" value={oneTime} onChange={(e) => setOneTime(e.target.value)} />
        </label>
        {hasRecurring && (
          <label className="flex flex-col gap-1">
            <span className="text-caption text-muted-foreground-2">
              Recurring (per {periodWord(String(ask.recurringPeriod ?? ""))}, resets each cycle from the first approval)
            </span>
            <Input inputMode="decimal" value={recurring} onChange={(e) => setRecurring(e.target.value)} />
          </label>
        )}
        <NoteField value={note} onChange={setNote} onEnter={confirm} />
        <div className="flex justify-end gap-1.5">
          <Button variant="ghost" size="sm" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button variant="outline" size="sm" disabled={!valid || busy} onClick={confirm}>
            {busy && <DotGridLoader size={9} label="Approving" />}
            Approve {valid ? formatUsd(o!) : ""}
            {valid && hasRecurring && r ? ` + ${formatUsd(r)}/${ask.recurringPeriod === "weekly" ? "wk" : "mo"}` : ""}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}
