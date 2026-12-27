import * as React from "react";
import { Check, Plus } from "lucide-react";
import type { BillingAccount, BillingPlan, BillingUsageBucket, BillingUsageReport, LedgerEntry } from "@ton618/core";
import {
  useBillingAccount,
  useBillingPlans,
  useBillingUsage,
  useChangePlan,
  useLedger,
  useTopUp,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  NumberRoll,
  Skeleton,
  cn,
  toast,
  ModelName,
} from "@ton618/ui";
import { formatTokenCount } from "../settings/usage/usage-model";
import {
  LEDGER_SOURCE_LABEL,
  MIN_TOPUP_MICROS,
  TOPUP_PRESETS_MICROS,
  creditSources,
  formatBucketLabel,
  formatCount,
  formatDate,
  formatMachineMinutes,
  formatMicros,
  formatMicrosShort,
  formatTimestamp,
  ledgerAmount,
  ledgerTypeLabel,
  parseUsdToMicros,
} from "./admin-format";
import {
  AdminCard,
  AdminPageHeader,
  AdminTable,
  CellLink,
  LoadMoreFooter,
  Meter,
  Pill,
  Segmented,
  useCursorRows,
  type AdminColumn,
} from "./admin-shared";
import { ChartLegend, SERIES_COLOR, StackedColumns, type ChartSeries, type ColumnBucket } from "./charts";
import { billingEnforced, creditsExhausted } from "../billing/credits-model";
import { FreeModelsCard } from "./free-models-card";

// ---------------------------------------------------------------------------
// Plan
// ---------------------------------------------------------------------------

function planPrice(plan: BillingPlan): string {
  if (plan.id === "enterprise") return "Custom";
  if (plan.monthlyPriceMicros === 0) return "Free";
  return `${formatMicrosShort(plan.monthlyPriceMicros)}/mo`;
}

function planFacts(plan: BillingPlan): { label: string; value: string }[] {
  return [
    { label: "Machine minutes", value: plan.includedMachineMinutes > 0 ? formatCount(plan.includedMachineMinutes) : "—" },
    { label: "Model credits", value: plan.includedModelMicros > 0 ? formatMicrosShort(plan.includedModelMicros) : "—" },
    { label: "Memory cap", value: plan.memoryCapGb > 0 ? `${formatCount(plan.memoryCapGb)} GB` : "—" },
    { label: "Max size", value: plan.maxSize || "—" },
    { label: "API rate", value: `${formatCount(plan.apiRpm)} rpm` },
  ];
}

function PlanCard({
  account,
  loading,
  onChangePlan,
}: {
  account: BillingAccount | undefined;
  loading: boolean;
  /** Operator only (manual grant, no payment); omitted for everyone else. */
  onChangePlan?: () => void;
}): React.JSX.Element {
  const plan = account?.plan;
  return (
    <AdminCard
      title="Plan"
      aside={account ? `Renews ${formatDate(account.periodEnd)}` : undefined}
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-baseline gap-2">
          {loading || !plan ? (
            <Skeleton className="h-7 w-36" />
          ) : (
            <>
              <span className="text-title font-semibold tracking-[-0.02em] text-foreground">{plan.name}</span>
              <span className="text-label text-muted-foreground-1 tabular-nums">{planPrice(plan)}</span>
            </>
          )}
        </div>
        {onChangePlan && (
          <Button type="button" variant="outline" size="sm" disabled={loading || !plan} onClick={onChangePlan}>
            Change plan
          </Button>
        )}
      </div>
      <dl className="grid grid-cols-3 gap-x-4 gap-y-2 @xl:grid-cols-5">
        {(plan ? planFacts(plan) : planFacts(PLACEHOLDER_PLAN)).map((fact) => (
          <div key={fact.label} className="flex min-w-0 flex-col gap-0.5">
            <dt className="text-micro text-muted-foreground-2">{fact.label}</dt>
            <dd className="flex h-4 items-center truncate text-caption text-foreground tabular-nums">
              {loading || !plan ? <Skeleton className="h-3 w-14" /> : fact.value}
            </dd>
          </div>
        ))}
      </dl>
      {account && account.plan.memoryCapGb > 0 && (
        <div className="flex items-center gap-2 text-micro text-muted-foreground-2 tabular-nums">
          <Meter share={account.awakeMemoryGb / account.plan.memoryCapGb} className="w-24" />
          <span>
            {formatCount(account.awakeMemoryGb)} of {formatCount(account.plan.memoryCapGb)} GB awake memory in use
          </span>
        </div>
      )}
    </AdminCard>
  );
}

const PLACEHOLDER_PLAN: BillingPlan = {
  id: "free",
  name: "",
  monthlyPriceMicros: 0,
  includedMachineMinutes: 0,
  includedModelMicros: 0,
  memoryCapGb: 0,
  maxSize: "",
  apiRpm: 0,
  sortOrder: 0,
};

function ChangePlanDialog({
  open,
  onOpenChange,
  currentId,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  currentId: BillingPlan["id"] | undefined;
}): React.JSX.Element {
  const plansQuery = useBillingPlans({ enabled: open });
  const changePlan = useChangePlan();
  const [selected, setSelected] = React.useState<BillingPlan["id"] | undefined>(currentId);
  React.useEffect(() => {
    if (open) setSelected(currentId);
  }, [open, currentId]);
  const plans = (plansQuery.data ?? []).slice().sort((a, b) => a.sortOrder - b.sortOrder);

  const submit = () => {
    if (!selected || selected === currentId) return;
    changePlan.mutate(
      { planId: selected },
      {
        onSuccess: (acct) => {
          toast.success(`Switched to ${acct.plan.name}`);
          onOpenChange(false);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Change plan</DialogTitle>
          <DialogDescription>
            A plan change applies immediately. Included minutes and model credits follow the new plan.
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-1.5" role="radiogroup" aria-label="Plans">
          {plansQuery.isLoading
            ? Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-[58px] w-full rounded-lg" />)
            : plans.map((plan) => {
                const active = selected === plan.id;
                return (
                  <button
                    key={plan.id}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    onClick={() => setSelected(plan.id)}
                    className={cn(
                      "flex min-h-[58px] cursor-pointer items-center gap-3 rounded-lg border-[0.5px] px-3 py-2 text-left transition-colors",
                      active ? "border-ring bg-secondary" : "border-border-2 hover:bg-secondary/60",
                    )}
                  >
                    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <span className="flex items-baseline gap-2">
                        <span className="text-label font-medium text-foreground">{plan.name}</span>
                        <span className="text-caption text-muted-foreground-1 tabular-nums">{planPrice(plan)}</span>
                        {plan.id === currentId && <Pill>Current</Pill>}
                      </span>
                      <span className="truncate text-micro text-muted-foreground-2 tabular-nums">
                        {plan.includedMachineMinutes > 0
                          ? `${formatCount(plan.includedMachineMinutes)} machine minutes · ${formatMicrosShort(plan.includedModelMicros)} model credits · ${formatCount(plan.memoryCapGb)} GB cap`
                          : plan.id === "enterprise"
                            ? "Custom allowances and limits"
                            : "Runs on purchased balance only"}
                      </span>
                    </span>
                    <span className="grid size-4 shrink-0 place-items-center">
                      {active && <Check className="size-4 text-foreground" />}
                    </span>
                  </button>
                );
              })}
          {plansQuery.isError && <span className="text-caption text-destructive">{plansQuery.error.message}</span>}
        </div>
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button variant="plate" type="button" disabled={!selected || selected === currentId || changePlan.isPending} onClick={submit}>
            {changePlan.isPending ? "Switching…" : "Switch plan"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// Credit sources + add balance
// ---------------------------------------------------------------------------

function CreditSourcesCard({
  account,
  loading,
  onAddBalance,
}: {
  account: BillingAccount | undefined;
  loading: boolean;
  /** Operator only (manual grant, no payment); omitted for everyone else. */
  onAddBalance?: () => void;
}): React.JSX.Element {
  const sources = account ? creditSources(account) : null;
  return (
    <AdminCard
      title="Credit sources"
      aside={
        !account ? undefined : !billingEnforced(account) ? (
          "Not billed on this server"
        ) : creditsExhausted(account) ? (
          <span className="text-foreground">Credits used up</span>
        ) : account.outOfCreditsPolicy === "allow_overdraft" ? (
          "Overdraft allowed"
        ) : (
          "Official models and Cloud pause when credits run out"
        )
      }
    >
      <div className="flex flex-col divide-y-[0.5px] divide-border-1">
        {(sources ?? PLACEHOLDER_SOURCES).map((src) => (
          <div key={src.key} className="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1.5 py-2.5 first:pt-0 last:pb-0">
            <div className="flex min-w-0 flex-1 basis-56 flex-col gap-1.5">
              <div className="flex min-w-0 items-baseline justify-between gap-3 text-caption">
                <span className="min-w-0 truncate text-foreground">{src.label}</span>
                <span className="shrink-0 whitespace-nowrap text-muted-foreground-2 tabular-nums">
                  {loading || !sources ? (
                    <Skeleton className="h-3 w-24" />
                  ) : src.resetsAt ? (
                    `Resets ${formatDate(src.resetsAt)}`
                  ) : (
                    "Doesn't expire"
                  )}
                </span>
              </div>
              {src.usedShare !== null ? (
                <SegmentedMeter share={loading ? 0 : src.usedShare} />
              ) : (
                <span className="text-micro text-muted-foreground-3">Used after included allowances run out.</span>
              )}
            </div>
            <div className="flex w-48 shrink-0 flex-col items-end gap-0.5 tabular-nums">
              <span className="flex h-5 items-center text-label font-medium text-foreground">
                {loading || !sources ? <Skeleton className="h-4 w-20" /> : `${src.remaining} left`}
              </span>
              <span className="flex h-4 items-center text-micro text-muted-foreground-2">
                {loading || !sources ? (
                  <Skeleton className="h-3 w-24" />
                ) : src.total ? (
                  `${src.used} of ${src.total} used`
                ) : !onAddBalance ? (
                  "Available balance"
                ) : (
                  <button
                    type="button"
                    onClick={onAddBalance}
                    className="inline-flex cursor-pointer items-center gap-1 text-foreground underline-offset-2 hover:underline"
                  >
                    <Plus className="size-3" />
                    Add balance
                  </button>
                )}
              </span>
            </div>
          </div>
        ))}
      </div>
    </AdminCard>
  );
}

const PLACEHOLDER_SOURCES = [
  { key: "machine_minutes", label: "Included machine minutes", usedShare: 0, used: "", remaining: "", total: "", resetsAt: "" },
  { key: "model_credits", label: "Included model credits", usedShare: 0, used: "", remaining: "", total: "", resetsAt: "" },
  { key: "balance", label: "Purchased balance", usedShare: null, used: "", remaining: "", total: null, resetsAt: null },
] as const;

const SEGMENTS = 20;

/** 20-segment meter: filled segments carry severity, the rest are the track. */
function SegmentedMeter({ share }: { share: number }): React.JSX.Element {
  const filled = Math.round(Math.max(0, Math.min(1, share)) * SEGMENTS);
  const fill = share >= 0.9 ? "bg-destructive" : share >= 0.75 ? "bg-warning" : "bg-foreground/70";
  return (
    <span
      role="meter"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(share * 100)}
      className="flex h-2 w-full gap-0.5"
    >
      {Array.from({ length: SEGMENTS }, (_, i) => (
        <span
          key={i}
          className={cn("h-full flex-1 rounded-[2px] transition-colors duration-300", i < filled ? fill : "bg-secondary")}
        />
      ))}
    </span>
  );
}

function AddBalanceDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const topUp = useTopUp();
  const [choice, setChoice] = React.useState<number | "other">(TOPUP_PRESETS_MICROS[0]!);
  const [other, setOther] = React.useState("");
  const [note, setNote] = React.useState("");
  React.useEffect(() => {
    if (open) {
      setChoice(TOPUP_PRESETS_MICROS[0]!);
      setOther("");
      setNote("");
    }
  }, [open]);

  const otherMicros = parseUsdToMicros(other);
  const amount = choice === "other" ? otherMicros : choice;
  const otherError =
    choice === "other" && other.trim() !== ""
      ? otherMicros === null
        ? "Enter an amount like 25 or 12.50."
        : otherMicros < MIN_TOPUP_MICROS
          ? `The minimum is ${formatMicrosShort(MIN_TOPUP_MICROS)}.`
          : null
      : null;
  const valid = amount !== null && amount >= MIN_TOPUP_MICROS;

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!valid || amount === null) return;
    topUp.mutate(
      { amountMicros: amount, note: note.trim() || undefined },
      {
        onSuccess: (acct) => {
          toast.success(`Added ${formatMicrosShort(amount)} · balance ${formatMicros(acct.balanceMicros)}`);
          onOpenChange(false);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Add balance</DialogTitle>
            <DialogDescription>
              Balance pays for machine time and model usage after the plan's included allowances run out.
            </DialogDescription>
          </DialogHeader>
          <div className="grid grid-cols-4 gap-1.5" role="radiogroup" aria-label="Amount">
            {[...TOPUP_PRESETS_MICROS, "other" as const].map((opt) => {
              const active = choice === opt;
              return (
                <button
                  key={String(opt)}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  onClick={() => setChoice(opt)}
                  className={cn(
                    "h-10 cursor-pointer rounded-lg border-[0.5px] text-label font-medium tabular-nums transition-colors",
                    active ? "border-ring bg-secondary text-foreground" : "border-border-2 text-muted-foreground-1 hover:bg-secondary/60",
                  )}
                >
                  {opt === "other" ? "Other" : formatMicrosShort(opt)}
                </button>
              );
            })}
          </div>
          {choice === "other" && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="topup-other">Amount (USD)</Label>
              <Input
                id="topup-other"
                inputMode="decimal"
                autoFocus
                value={other}
                onChange={(e) => setOther(e.target.value)}
                placeholder="5.00"
                aria-invalid={Boolean(otherError)}
                className="tabular-nums"
              />
              <span className={cn("h-4 text-micro", otherError ? "text-destructive" : "text-muted-foreground-2")}>
                {otherError ?? `Any amount from ${formatMicrosShort(MIN_TOPUP_MICROS)}.`}
              </span>
            </div>
          )}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="topup-note">Note</Label>
            <Input id="topup-note" value={note} onChange={(e) => setNote(e.target.value)} placeholder="Optional, shown in billing activity" />
          </div>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button variant="plate" type="submit" disabled={!valid || topUp.isPending}>
              {topUp.isPending ? "Adding…" : valid && amount !== null ? `Add ${formatMicrosShort(amount)}` : "Add balance"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// Usage report
// ---------------------------------------------------------------------------

type GroupBy = BillingUsageReport["groupBy"];
type UsageWindow = "period" | "7d" | "30d";

const GROUP_OPTIONS: readonly { id: GroupBy; label: string }[] = [
  { id: "day", label: "Day" },
  { id: "model", label: "Model" },
  { id: "machine", label: "Machine" },
  { id: "thread", label: "Thread" },
  { id: "member", label: "Member" },
];

const WINDOW_OPTIONS: readonly { id: UsageWindow; label: string }[] = [
  { id: "period", label: "This period" },
  { id: "7d", label: "7d" },
  { id: "30d", label: "30d" },
];

const DAY_SERIES: ChartSeries[] = [
  { key: "machine", label: "Machines", color: SERIES_COLOR.ink },
  { key: "model", label: "Models", color: SERIES_COLOR.muted },
];

/** Stable "now" per window choice so the query key doesn't churn every render. */
function windowBounds(usageWindow: UsageWindow, account: BillingAccount | undefined): { from?: string; to?: string } {
  if (usageWindow === "period") {
    return account ? { from: account.periodStart, to: account.periodEnd } : {};
  }
  const days = usageWindow === "7d" ? 7 : 30;
  const now = new Date();
  now.setMinutes(0, 0, 0);
  const to = new Date(now.getTime() + 3_600_000);
  const from = new Date(to.getTime() - days * 86_400_000);
  return { from: from.toISOString(), to: to.toISOString() };
}

function bucketCell(groupBy: GroupBy, b: BillingUsageBucket): React.ReactNode {
  const label = b.label || b.key;
  // "Other threads" is a sum without a page of its own.
  switch (b.key ? groupBy : undefined) {
    case "day":
      return <span className="text-foreground tabular-nums">{formatBucketLabel(`${b.key}T12:00:00`, "day")}</span>;
    case "machine":
      return (
        <CellLink to={`/admin/machines/${b.key}`} title={b.key}>
          {label}
        </CellLink>
      );
    case "thread":
      return (
        <CellLink to={`/threads/${b.key}`} title={b.key}>
          {label}
        </CellLink>
      );
    default:
      return (
        <span className="text-foreground" title={b.key}>
          {label}
        </span>
      );
  }
}

function UsageReportSection({ account }: { account: BillingAccount | undefined }): React.JSX.Element {
  const [groupBy, setGroupBy] = React.useState<GroupBy>("day");
  const [usageWindow, setUsageWindow] = React.useState<UsageWindow>("period");
  const bounds = React.useMemo(
    () => windowBounds(usageWindow, account),
    // Only the period bounds matter; the account object changes on every metering tick.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [usageWindow, account?.periodStart, account?.periodEnd],
  );
  const query = useBillingUsage({ groupBy, ...bounds }, { enabled: usageWindow !== "period" || Boolean(account) });
  const report = query.data;
  const loading = query.isLoading || (usageWindow === "period" && !account);
  const totals = report?.totals;

  const buckets = React.useMemo(() => {
    const list = report?.buckets ?? [];
    if (groupBy === "day") return list.slice().sort((a, b) => a.key.localeCompare(b.key));
    return list
      .slice()
      .sort((a, b) => Number(!a.key) - Number(!b.key) || b.machineMicros + b.modelMicros - (a.machineMicros + a.modelMicros) || a.key.localeCompare(b.key));
  }, [report?.buckets, groupBy]);

  const columns = React.useMemo<ColumnBucket[]>(
    () =>
      groupBy === "day"
        ? buckets.map((b) => ({
            key: b.key,
            label: formatBucketLabel(`${b.key}T12:00:00`, "day"),
            title: formatDate(`${b.key}T12:00:00`),
            values: { machine: b.machineMicros, model: b.modelMicros },
          }))
        : [],
    [buckets, groupBy],
  );

  const tableColumns: AdminColumn<BillingUsageBucket>[] = [
    {
      key: "key",
      header: GROUP_OPTIONS.find((g) => g.id === groupBy)?.label ?? "Key",
      cell: (b) => bucketCell(groupBy, b),
    },
    {
      key: "minutes",
      header: "Machine minutes",
      className: "w-[104px] text-right tabular-nums text-muted-foreground-1",
      cell: (b) => formatCount(b.machineMinutes),
    },
    {
      key: "machine",
      header: "Machines",
      className: "w-[96px] text-right tabular-nums",
      cell: (b) => formatMicros(b.machineMicros),
    },
    {
      key: "model",
      header: "Models",
      className: "w-[96px] text-right tabular-nums",
      cell: (b) => formatMicros(b.modelMicros),
    },
    {
      key: "tokens",
      header: "Tokens in · out",
      className: "w-[128px] text-right tabular-nums text-muted-foreground-1",
      cell: (b) => `${formatTokenCount(b.inputTokens)} · ${formatTokenCount(b.outputTokens)}`,
    },
    {
      key: "byok",
      header: "BYOK tokens",
      className: "w-[104px] text-right tabular-nums text-muted-foreground-2",
      cell: (b) => (b.byokTokens > 0 ? formatTokenCount(b.byokTokens) : "—"),
    },
    {
      key: "total",
      header: "Total",
      className: "w-[96px] text-right tabular-nums font-medium",
      cell: (b) => <span className="text-foreground">{formatMicros(b.machineMicros + b.modelMicros)}</span>,
    },
  ];

  const stats = [
    { key: "total", label: "Billed", value: totals ? totals.machineMicros + totals.modelMicros : null, format: formatMicros },
    { key: "machine", label: "Machine time", value: totals?.machineMicros ?? null, format: formatMicros, sub: totals ? formatMachineMinutes(totals.machineMinutes) : "" },
    { key: "model", label: "Model usage", value: totals?.modelMicros ?? null, format: formatMicros, sub: totals ? `${formatTokenCount(totals.inputTokens)} in · ${formatTokenCount(totals.outputTokens)} out` : "" },
    { key: "byok", label: "BYOK tokens", value: totals?.byokTokens ?? null, format: formatTokenCount, sub: "Not billed to credits" },
  ];

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end justify-between gap-2 px-0.5">
        <div className="flex flex-col gap-0.5">
          <h2 className="text-label font-medium text-foreground">Usage</h2>
          <p className="text-caption text-muted-foreground-2">
            What billed credits, split by day, model, machine, thread or member.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Segmented label="Window" options={WINDOW_OPTIONS} value={usageWindow} onChange={setUsageWindow} />
          <Segmented label="Group by" options={GROUP_OPTIONS} value={groupBy} onChange={setGroupBy} />
        </div>
      </div>

      <div className={cn("flex flex-col gap-3 transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
        <div className="grid grid-cols-2 gap-px overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-border-1 shadow-card @3xl:grid-cols-4">
          {stats.map((s) => (
            <div key={s.key} className="flex min-w-0 flex-col gap-1 bg-card px-4 py-3">
              <span className="text-micro text-muted-foreground-2">{s.label}</span>
              <span className="flex h-7 items-center">
                {loading || s.value === null ? (
                  <Skeleton className="h-6 w-20" />
                ) : (
                  <NumberRoll value={s.value} format={s.format} className="font-sans text-title font-semibold tracking-[-0.02em] text-foreground" />
                )}
              </span>
              <span className="h-4 truncate text-micro text-muted-foreground-3 tabular-nums">{loading ? "" : (s.sub ?? "")}</span>
            </div>
          ))}
        </div>

        {groupBy === "day" && (
          <AdminCard title="Daily spend" aside={<ChartLegend series={DAY_SERIES} kind="rect" />}>
            <StackedColumns
              buckets={columns}
              series={DAY_SERIES}
              format={(v) => (v === 0 ? "$0" : formatMicros(v))}
              loading={loading}
            />
          </AdminCard>
        )}

        <AdminTable
          columns={tableColumns}
          rows={buckets}
          rowKey={(b) => b.key}
          loading={loading}
          error={query.error}
          skeletonRows={6}
          empty="No billed usage in this window."
          minWidth={820}
        />
      </div>
    </section>
  );
}

// ---------------------------------------------------------------------------
// Billing activity (ledger)
// ---------------------------------------------------------------------------

function ledgerTypeTone(entry: LedgerEntry): "neutral" | "credit" | "debit" {
  if (entry.amountMicros > 0) return "credit";
  if (entry.amountMicros < 0) return "debit";
  return "neutral";
}

function ledgerDescription(entry: LedgerEntry): React.ReactNode {
  if (entry.description) return entry.description;
  if (entry.entryType === "model_usage" && entry.modelKey) {
    return <ModelName name={entry.modelKey} size={12} />;
  }
  if (entry.machineId) return `Machine ${entry.machineId.slice(0, 8)}`;
  return "—";
}

const LEDGER_COLUMNS: AdminColumn<LedgerEntry>[] = [
  {
    key: "time",
    header: "Time",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (e) => formatTimestamp(e.createdAt),
  },
  {
    key: "type",
    header: "Type",
    className: "w-[128px]",
    skeleton: "w-20",
    cell: (e) => <Pill tone={ledgerTypeTone(e)}>{ledgerTypeLabel(e.entryType)}</Pill>,
  },
  {
    key: "description",
    header: "Description",
    cell: (e) => (
      <span className="inline-flex min-w-0 items-center gap-2">
        <span className="truncate text-foreground">{ledgerDescription(e)}</span>
        {e.threadId && (
          <CellLink to={`/threads/${e.threadId}`} className="shrink-0 text-micro text-muted-foreground-2">
            thread
          </CellLink>
        )}
        {e.machineId && e.description && (
          <CellLink to={`/admin/machines/${e.machineId}`} className="shrink-0 text-micro text-muted-foreground-2">
            machine
          </CellLink>
        )}
      </span>
    ),
  },
  {
    key: "source",
    header: "Source",
    className: "w-[164px] text-muted-foreground-1",
    cell: (e) => (e.source ? (LEDGER_SOURCE_LABEL[e.source] ?? e.source) : "—"),
  },
  {
    key: "minutes",
    header: "Machine minutes",
    className: "w-[100px] text-right tabular-nums text-muted-foreground-1",
    skeleton: "w-10",
    cell: (e) => (e.machineMinutes !== 0 ? formatCount(e.machineMinutes) : <span className="text-muted-foreground-3">—</span>),
  },
  {
    key: "amount",
    header: "Amount",
    className: "w-[108px] text-right tabular-nums",
    cell: (e) => {
      const amount = ledgerAmount(e);
      return (
        <span
          className={cn(
            "font-medium",
            amount.tone === "credit" && "text-success",
            amount.tone === "debit" && "text-destructive",
            amount.tone === "neutral" && "text-muted-foreground-2",
          )}
        >
          {amount.text}
        </span>
      );
    },
  },
];

function BillingActivity(): React.JSX.Element {
  const query = useLedger();
  const { rows, footer } = useCursorRows(query);
  return (
    <AdminTable
      title="Billing activity"
      columns={LEDGER_COLUMNS}
      rows={rows}
      rowKey={(e) => String(e.id)}
      loading={query.isLoading}
      error={query.error}
      skeletonRows={8}
      empty="No billing activity yet."
      minWidth={860}
      footer={<LoadMoreFooter noun="entries" {...footer} />}
    />
  );
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

export function AdminBillingPage(): React.JSX.Element {
  const accountQuery = useBillingAccount();
  const account = accountQuery.data;
  const [planOpen, setPlanOpen] = React.useState(false);
  const [topUpOpen, setTopUpOpen] = React.useState(false);
  // Manual grants (no payment) are for the server operator only (TON-106); workspace admins
  // buy through Settings → Billing.
  const operator = Boolean(account?.operator);

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title="Billing"
        description="Plan, credit sources, usage and billing activity for this workspace."
        actions={
          operator ? (
            <Button variant="outline" type="button" size="sm" disabled={!account} onClick={() => setTopUpOpen(true)}>
              <Plus className="size-3.5" />
              Add balance
            </Button>
          ) : undefined
        }
      />
      {accountQuery.isError && <span className="-mt-3 text-micro text-destructive">{accountQuery.error.message}</span>}

      <div className="grid grid-cols-1 gap-4 @4xl:grid-cols-2">
        <PlanCard account={account} loading={accountQuery.isLoading} onChangePlan={operator ? () => setPlanOpen(true) : undefined} />
        <CreditSourcesCard account={account} loading={accountQuery.isLoading} onAddBalance={operator ? () => setTopUpOpen(true) : undefined} />
      </div>

      {account?.modelFreeService && <FreeModelsCard service={account.modelFreeService} />}

      <UsageReportSection account={account} />

      <BillingActivity />

      <ChangePlanDialog open={planOpen} onOpenChange={setPlanOpen} currentId={account?.planId} />
      <AddBalanceDialog open={topUpOpen} onOpenChange={setTopUpOpen} />
    </div>
  );
}
