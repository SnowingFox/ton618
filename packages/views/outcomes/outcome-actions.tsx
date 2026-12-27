import * as React from "react";
import {
  useCompleteOutcome,
  useDecideOutcomeBudget,
  useDecideOutcomeProof,
  useLinkOutcome,
  useOutcomeAction,
  useRequestOutcomeBudget,
  useUpdateOutcome,
  type Outcome,
  type OutcomeBudgetPeriod,
  type OutcomeLink,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  Input,
  SegmentedControl,
  SegmentedControlItem,
  Textarea,
  toast,
} from "@ton618/ui";
import { captainRoutePath, useOptionalNavigation } from "../navigation";
import type { OutcomeDetailAction } from "./outcome-detail";
import { formatMetricValue } from "./outcome-model";

/**
 * Runs the detail view's actions against the API. Budget requests and adjustments open a small
 * dialog; Complete and Stop arrive already confirmed (the card asked).
 */
export function useOutcomeActionHandler(outcome: Outcome | undefined): {
  /** Resolves true once the server confirmed the action, false on failure or when it only opened a dialog. */
  onAction: (action: OutcomeDetailAction) => Promise<boolean>;
  /** Takes a thread or an issue out of the outcome. Resolves true once the server confirmed it. */
  onUnlink: (link: OutcomeLink) => Promise<boolean>;
  pending: OutcomeDetailAction | null;
  dialogs: React.ReactNode;
} {
  const act = useOutcomeAction();
  const decide = useDecideOutcomeBudget();
  const decideProof = useDecideOutcomeProof();
  const complete = useCompleteOutcome();
  const { mutateAsync: link } = useLinkOutcome();
  const [pending, setPending] = React.useState<OutcomeDetailAction | null>(null);
  /** Set by a confirm dialog right before it re-runs complete / stop. */
  const confirmedRef = React.useRef(false);
  const [dialog, setDialog] = React.useState<"budget" | "adjust" | "complete" | "stop" | null>(null);
  const nav = useOptionalNavigation();

  const run = React.useCallback((action: OutcomeDetailAction, p: Promise<unknown>): Promise<boolean> => {
    setPending(action);
    return p
      .then(() => true)
      .catch((err: Error) => (toast.error(err.message || "That didn't work"), false))
      .finally(() => setPending(null));
  }, []);

  const onAction = React.useCallback(
    async (action: OutcomeDetailAction): Promise<boolean> => {
      if (!outcome) return false;
      const id = outcome.id;
      switch (action) {
        case "stop":
          if (!confirmedRef.current) {
            setDialog("stop");
            return false;
          }
          confirmedRef.current = false;
          return run(action, act.mutateAsync({ id, action }));
        case "track":
        case "dismiss":
        case "pause":
        case "resume":
        case "approve-plan":
        case "reject-plan":
          return run(action, act.mutateAsync({ id, action }));
        case "approve-proof":
        case "reject-proof":
          if (!outcome.pendingProof) return false;
          return run(action, decideProof.mutateAsync({ id, input: { requestId: outcome.pendingProof.id, approve: action === "approve-proof" } }));
        case "approve-budget":
          return run(action, decide.mutateAsync({ id, input: { approve: true } }));
        case "reject-budget":
          return run(action, decide.mutateAsync({ id, input: { approve: false } }));
        case "edit-in-chat":
          // Plain text (no leading slash: harnesses answer unknown `/words` themselves).
          nav?.push(`${captainRoutePath(outcome.captainId)}?draft=${encodeURIComponent(`About ${outcome.code} (${outcome.metric}): `)}`);
          return false;
        case "complete":
          if (!confirmedRef.current && !outcome.pendingCompletion) {
            setDialog("complete");
            return false;
          }
          confirmedRef.current = false;
          return run(
            action,
            complete.mutateAsync({
              id,
              input: {
                summary:
                  outcome.pendingCompletion?.summary ||
                  `${outcome.metric}: ${formatMetricValue(outcome.baseline, outcome.unit)} → ${formatMetricValue(outcome.current, outcome.unit)} (target ${formatMetricValue(outcome.target, outcome.unit)}).`,
                evidence: outcome.pendingCompletion?.evidence,
              },
            }),
          );
        case "request-budget":
          setDialog("budget");
          return false;
        case "adjust":
          setDialog("adjust");
          return false;
      }
      return false;
    },
    [outcome, act, decide, decideProof, complete, run, nav],
  );

  const outcomeId = outcome?.id;
  const onUnlink = React.useCallback(
    async ({ kind, id }: OutcomeLink): Promise<boolean> => {
      if (!outcomeId) return false;
      try {
        await link({ id: outcomeId, input: { [kind]: id, unlink: true } });
        return true;
      } catch (err) {
        toast.error((err as Error).message || "That didn't work");
        return false;
      }
    },
    [outcomeId, link],
  );

  const confirm = React.useCallback(
    (action: "complete" | "stop") => {
      confirmedRef.current = true;
      setDialog(null);
      void onAction(action);
    },
    [onAction],
  );

  const dialogs = outcome ? (
    <>
      <BudgetRequestDialog
        outcome={outcome}
        open={dialog === "budget"}
        onOpenChange={(o) => setDialog(o ? "budget" : null)}
      />
      <AdjustOutcomeDialog
        outcome={outcome}
        open={dialog === "adjust"}
        onOpenChange={(o) => setDialog(o ? "adjust" : null)}
      />
      <ConfirmDialog
        open={dialog === "complete"}
        onOpenChange={(o) => setDialog(o ? "complete" : null)}
        title={`Complete ${outcome.code}?`}
        description="Checks stop and it closes with its acceptance report. The history stays."
        confirmLabel="Complete"
        onConfirm={() => confirm("complete")}
      />
      <ConfirmDialog
        open={dialog === "stop"}
        onOpenChange={(o) => setDialog(o ? "stop" : null)}
        title={`Stop tracking ${outcome.code}?`}
        description="Checks and crew work for it stop. Readings and activity stay, read-only."
        confirmLabel="Stop tracking"
        danger
        onConfirm={() => confirm("stop")}
      />
    </>
  ) : null;

  return { onAction, onUnlink, pending, dialogs };
}

function parseAmount(raw: string): number | null {
  const n = Number(raw.replace(/[$,\s]/g, ""));
  return Number.isFinite(n) && n >= 0 ? n : null;
}

function BudgetRequestDialog({
  outcome,
  open,
  onOpenChange,
}: {
  outcome: Outcome;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const request = useRequestOutcomeBudget();
  const decide = useDecideOutcomeBudget();
  const [oneTime, setOneTime] = React.useState("");
  const [recurring, setRecurring] = React.useState("");
  const [period, setPeriod] = React.useState<OutcomeBudgetPeriod>("monthly");
  const [reason, setReason] = React.useState("");

  React.useEffect(() => {
    if (!open) return;
    setOneTime(String(Math.max(20, Math.round(outcome.budget.totalUsd * 0.5 || 100))));
    setRecurring(outcome.budget.recurringUsd ? String(outcome.budget.recurringUsd) : "");
    setPeriod(outcome.budget.recurringPeriod || "monthly");
    setReason("");
  }, [open, outcome.budget]);

  const amount = parseAmount(oneTime);
  const rec = recurring.trim() ? parseAmount(recurring) : 0;
  const valid = amount !== null && rec !== null && (amount > 0 || (rec ?? 0) > 0);
  const canApprove = outcome.canManage !== false;
  const busy = request.isPending || decide.isPending;

  const submit = async () => {
    if (!valid) return;
    try {
      await request.mutateAsync({
        id: outcome.id,
        input: {
          oneTimeUsd: amount ?? 0,
          recurringUsd: rec || undefined,
          recurringPeriod: rec ? period : undefined,
          reason: reason.trim() || undefined,
        },
      });
      // People who may approve add budget in one step; others leave a request.
      if (canApprove) await decide.mutateAsync({ id: outcome.id, input: { approve: true } });
      onOpenChange(false);
    } catch (err) {
      toast.error((err as Error).message || "Could not update the budget");
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot="outcome-budget-dialog" className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{canApprove ? "Add budget" : "Request budget"}</DialogTitle>
          <DialogDescription>
            Estimated cost of the turns in this outcome's threads counts against it.
          </DialogDescription>
        </DialogHeader>
        <div className="grid grid-cols-2 gap-3">
          <label className="flex flex-col gap-1.5">
            <span className="text-caption font-medium text-muted-foreground-2">One-time (USD)</span>
            <Input inputMode="decimal" value={oneTime} onChange={(e) => setOneTime(e.target.value)} />
          </label>
          <label className="flex flex-col gap-1.5">
            <span className="text-caption font-medium text-muted-foreground-2">Recurring (optional)</span>
            <Input inputMode="decimal" placeholder="0" value={recurring} onChange={(e) => setRecurring(e.target.value)} />
          </label>
        </div>
        {recurring.trim() && (
          <SegmentedControl aria-label="Recurring period">
            <SegmentedControlItem size="sm" active={period === "weekly"} onClick={() => setPeriod("weekly")}>
              Weekly
            </SegmentedControlItem>
            <SegmentedControlItem size="sm" active={period === "monthly"} onClick={() => setPeriod("monthly")}>
              Monthly
            </SegmentedControlItem>
          </SegmentedControl>
        )}
        <Textarea
          value={reason}
          onChange={(e) => setReason(e.target.value)}
          placeholder="What it's for (optional)"
          rows={2}
          className="resize-none"
        />
        <DialogFooter>
          <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button variant="outline" size="sm" disabled={!valid || busy} onClick={submit}>
            {busy && <DotGridLoader size={9} label="Saving" />}
            {canApprove ? "Approve" : "Send request"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function AdjustOutcomeDialog({
  outcome,
  open,
  onOpenChange,
}: {
  outcome: Outcome;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const update = useUpdateOutcome();
  const [target, setTarget] = React.useState("");
  const [title, setTitle] = React.useState("");
  const [cadence, setCadence] = React.useState(outcome.cadence ?? "daily");
  const [kind, setKind] = React.useState(outcome.kind ?? "one_time");

  React.useEffect(() => {
    if (!open) return;
    setTarget(outcome.target != null ? String(outcome.target) : "");
    setTitle(outcome.title);
    setCadence(outcome.cadence ?? "daily");
    setKind(outcome.kind ?? "one_time");
  }, [open, outcome]);

  const t = target.trim() ? Number(target) : null;
  const valid = title.trim().length > 0 && (t === null || Number.isFinite(t));

  const submit = async () => {
    try {
      await update.mutateAsync({
        id: outcome.id,
        patch: { title: title.trim(), target: t, cadence, ...(kind !== outcome.kind ? { kind } : {}) },
      });
      onOpenChange(false);
    } catch (err) {
      toast.error((err as Error).message || "Could not save");
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot="outcome-adjust-dialog" className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Adjust</DialogTitle>
          <DialogDescription>{outcome.metric}</DialogDescription>
        </DialogHeader>
        <label className="flex flex-col gap-1.5">
          <span className="text-caption font-medium text-muted-foreground-2">Title</span>
          <Input value={title} onChange={(e) => setTitle(e.target.value)} />
        </label>
        <label className="flex flex-col gap-1.5">
          <span className="text-caption font-medium text-muted-foreground-2">
            Target{outcome.unit ? ` (${outcome.unit})` : ""} · {outcome.direction === "lower" ? "lower is better" : "higher is better"}
          </span>
          <Input inputMode="decimal" value={target} onChange={(e) => setTarget(e.target.value)} />
        </label>
        <div className="flex flex-col gap-1.5">
          <span className="text-caption font-medium text-muted-foreground-2">Kind</span>
          <SegmentedControl aria-label="Goal kind">
            {([["one_time", "One-time"], ["ongoing", "Ongoing"]] as const).map(([k, label]) => (
              <SegmentedControlItem key={k} size="sm" active={kind === k} onClick={() => setKind(k)}>
                {label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        </div>
        <div className="flex flex-col gap-1.5">
          <span className="text-caption font-medium text-muted-foreground-2">Checks</span>
          <SegmentedControl aria-label="Check cadence">
            {(["hourly", "daily", "weekly"] as const).map((c) => (
              <SegmentedControlItem key={c} size="sm" active={cadence === c} onClick={() => setCadence(c)}>
                {c[0]!.toUpperCase() + c.slice(1)}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        </div>
        <DialogFooter>
          <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button variant="outline" size="sm" disabled={!valid || update.isPending} onClick={submit}>
            {update.isPending && <DotGridLoader size={9} label="Saving" />}
            Save
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  danger = false,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => void;
}): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot="outcome-confirm-dialog" className="sm:max-w-sm" showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button variant="outline" intent={danger ? "danger" : "default"} size="sm" onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
