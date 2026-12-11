import * as React from "react";
import { Check, Plus, ShieldCheck } from "lucide-react";
import {
  isAdminPrincipal,
  useCheckoutCredits,
  useCheckoutPlan,
  useLedger,
  usePlatform,
  useUpdateBillingPolicy,
  type AuthMe,
  type BillingAccount,
  type BillingCheckoutResult,
  type BillingPlan,
  type BillingPolicyInput,
  type LedgerEntry,
  type PlatformAdapter,
  type Workspace,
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
  Label,
  NumberRoll,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import {
  LEDGER_SOURCE_LABEL,
  MIN_TOPUP_MICROS,
  TOPUP_PRESETS_MICROS,
  creditSources,
  formatCount,
  formatDate,
  formatMachineMinutes,
  formatMicros,
  formatMicrosShort,
  formatTimestamp,
  ledgerAmount,
  ledgerTypeLabel,
  parseUsdToMicros,
} from "../admin/admin-format";
import {
  AdminTable,
  CellLink,
  LoadMoreFooter,
  Pill,
  useCursorRows,
  type AdminColumn,
} from "../admin/admin-shared";
import { UsageCard } from "../settings/usage/usage-sections";

// ---------------------------------------------------------------------------
// Shared formatting, pricing & checkout helpers
// ---------------------------------------------------------------------------

export type BillingInterval = "monthly" | "annual";

export const ANNUAL_DISCOUNT_PERCENT = 20;

export const FALLBACK_PLANS: readonly BillingPlan[] = [
  {
    id: "free",
    name: "Free",
    monthlyPriceMicros: 0,
    includedMachineMinutes: 0,
    includedModelMicros: 0,
    memoryCapGb: 0,
    maxSize: "",
    apiRpm: 30,
    sortOrder: 0,
  },
  {
    id: "lite",
    name: "Lite",
    monthlyPriceMicros: 20_000_000,
    includedMachineMinutes: 30_000,
    includedModelMicros: 20_000_000,
    memoryCapGb: 128,
    maxSize: "large",
    apiRpm: 60,
    sortOrder: 1,
  },
  {
    id: "pro",
    name: "Pro",
    monthlyPriceMicros: 100_000_000,
    includedMachineMinutes: 150_000,
    includedModelMicros: 100_000_000,
    memoryCapGb: 512,
    maxSize: "ultra",
    apiRpm: 300,
    sortOrder: 2,
  },
  {
    id: "max",
    name: "Max",
    monthlyPriceMicros: 200_000_000,
    includedMachineMinutes: 300_000,
    includedModelMicros: 200_000_000,
    memoryCapGb: 1024,
    maxSize: "hyper",
    apiRpm: 600,
    sortOrder: 3,
  },
];

export const CORE_PLAN_IDS: readonly BillingPlan["id"][] = [
  "free",
  "lite",
  "pro",
  "max",
];

export const PAID_QUICK_PLAN_IDS: readonly BillingPlan["id"][] = [
  "lite",
  "pro",
  "max",
];

export function effectiveMonthlyPriceMicros(
  plan: BillingPlan,
  interval: BillingInterval = "monthly",
): number {
  if (plan.monthlyPriceMicros <= 0) return 0;
  if (interval === "annual") {
    return Math.round((plan.monthlyPriceMicros * (100 - ANNUAL_DISCOUNT_PERCENT)) / 100);
  }
  return plan.monthlyPriceMicros;
}

export function formatPlanPrice(
  plan: BillingPlan,
  interval: BillingInterval = "monthly",
): string {
  if (plan.id === "enterprise") return "Custom";
  if (plan.monthlyPriceMicros === 0) return "$0/mo";
  return `${formatMicrosShort(effectiveMonthlyPriceMicros(plan, interval))}/mo`;
}

export function canManageBilling(
  me: AuthMe | undefined | null,
  workspace?: Workspace | null,
): boolean {
  if (me) {
    if (me.kind === "local_owner") return true;
    const activeWs = me.workspaces?.find(
      (w) => w.id === (me.activeWorkspaceId || me.workspaceId),
    );
    const role = activeWs?.role ?? me.role;
    if (role) return role === "owner" || role === "admin";
    return isAdminPrincipal(me);
  }
  if (workspace?.role) {
    return workspace.role === "owner" || workspace.role === "admin";
  }
  return true;
}

export function openBillingExternalUrl(
  url: string,
  platform: PlatformAdapter,
): void {
  if (platform.isDesktop) {
    void platform.openExternal(url);
    return;
  }
  window.location.assign(url);
}

export function applyCheckoutResult(
  result: BillingCheckoutResult,
  platform: PlatformAdapter,
  options: {
    instantSuccessMessage: string;
    onInstantSuccess?: (account: BillingAccount | undefined) => void;
  },
): void {
  if (result.mode === "stripe" && result.checkoutUrl) {
    openBillingExternalUrl(result.checkoutUrl, platform);
    return;
  }
  toast.success(options.instantSuccessMessage);
  options.onInstantSuccess?.(result.account);
}

// ---------------------------------------------------------------------------
// 20-segment meter + Monthly / Annual interval toggle
// ---------------------------------------------------------------------------

const SEGMENTS = 20;

export function BillingSegmentedMeter({
  share,
  className,
}: {
  share: number;
  className?: string;
}): React.JSX.Element {
  const clamped = Number.isFinite(share) ? Math.max(0, Math.min(1, share)) : 0;
  const filled = Math.round(clamped * SEGMENTS);
  const fill =
    clamped >= 0.9
      ? "bg-destructive"
      : clamped >= 0.75
        ? "bg-warning"
        : "bg-foreground/75";
  return (
    <span
      role="meter"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(clamped * 100)}
      className={cn("flex h-2 w-full gap-0.5", className)}
    >
      {Array.from({ length: SEGMENTS }, (_, i) => (
        <span
          key={i}
          className={cn(
            "h-full flex-1 rounded-[2px] transition-colors duration-300",
            i < filled ? fill : "bg-secondary",
          )}
        />
      ))}
    </span>
  );
}

export function BillingIntervalToggle({
  value,
  onChange,
  className,
}: {
  value: BillingInterval;
  onChange: (value: BillingInterval) => void;
  className?: string;
}): React.JSX.Element {
  return (
    <div
      role="radiogroup"
      aria-label="Billing interval"
      className={cn(
        "inline-flex items-center gap-0.5 rounded-lg bg-secondary p-0.5",
        className,
      )}
    >
      <button
        type="button"
        role="radio"
        aria-checked={value === "monthly"}
        onClick={() => onChange("monthly")}
        className={cn(
          "inline-flex h-7 cursor-pointer items-center rounded-md px-2.5 text-caption font-medium transition-colors",
          value === "monthly"
            ? "bg-card text-foreground shadow-plate"
            : "text-muted-foreground-1 hover:text-foreground",
        )}
      >
        Monthly
      </button>
      <button
        type="button"
        role="radio"
        aria-checked={value === "annual"}
        onClick={() => onChange("annual")}
        className={cn(
          "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2.5 text-caption font-medium transition-colors",
          value === "annual"
            ? "bg-card text-foreground shadow-plate"
            : "text-muted-foreground-1 hover:text-foreground",
        )}
      >
        <span>Annual</span>
        <span className="rounded-sm bg-foreground/10 px-1 py-px text-[10px] font-medium text-foreground tabular-nums">
          Save {ANNUAL_DISCOUNT_PERCENT}%
        </span>
      </button>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Plan & Allowances Card (20-segment meters for minutes, credits, balance, RAM)
// ---------------------------------------------------------------------------

const PLACEHOLDER_SOURCES = [
  {
    key: "machine_minutes" as const,
    label: "Cloud machine minutes",
    usedShare: 0,
    used: "",
    remaining: "",
    total: "",
    resetsAt: "",
  },
  {
    key: "model_credits" as const,
    label: "Included model credits",
    usedShare: 0,
    used: "",
    remaining: "",
    total: "",
    resetsAt: "",
  },
  {
    key: "balance" as const,
    label: "Purchased balance",
    usedShare: null,
    used: "",
    remaining: "",
    total: null,
    resetsAt: null,
  },
];

export function PlanAllowancesCard({
  account,
  loading,
  canManage,
  onAddCredits,
}: {
  account: BillingAccount | undefined;
  loading: boolean;
  canManage: boolean;
  onAddCredits?: () => void;
}): React.JSX.Element {
  const plan = account?.plan;
  const interval: BillingInterval =
    account?.billingInterval === "annual" ? "annual" : "monthly";
  const sources = account ? creditSources(account) : null;
  const memoryCapGb = plan?.memoryCapGb ?? 0;
  const awakeMemoryGb = account?.awakeMemoryGb ?? 0;
  const memoryShare = memoryCapGb > 0 ? awakeMemoryGb / memoryCapGb : 0;

  return (
    <UsageCard
      title="Plan & allowances"
      aside={
        loading ? (
          <Skeleton className="h-4 w-28" />
        ) : account ? (
          <span className="inline-flex items-center gap-2">
            {account.outOfCredits && <Pill tone="danger">Out of credits</Pill>}
            <span>Renews {formatDate(account.periodEnd)}</span>
          </span>
        ) : undefined
      }
    >
      {/* Headline plan strip */}
      <div className="flex flex-wrap items-center justify-between gap-3 border-b-[0.5px] border-border-1 pb-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {loading || !plan ? (
            <Skeleton className="h-7 w-40" />
          ) : (
            <>
              <span className="text-title font-semibold tracking-[-0.02em] text-foreground">
                {plan.name}
              </span>
              <span className="text-label text-muted-foreground-1 tabular-nums">
                {formatPlanPrice(plan, interval)}
              </span>
              {plan.monthlyPriceMicros > 0 && (
                <Pill tone="neutral">
                  {interval === "annual" ? "Annual" : "Monthly"}
                </Pill>
              )}
            </>
          )}
        </div>
        {canManage && onAddCredits && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={loading || !account}
            onClick={onAddCredits}
          >
            <Plus className="size-3.5" />
            <span>Add credits</span>
          </Button>
        )}
      </div>

      {/* 20-segment meters */}
      <div className="flex flex-col divide-y-[0.5px] divide-border-1">
        {(sources ?? PLACEHOLDER_SOURCES).map((src) => {
          const displayLabel =
            src.key === "machine_minutes"
              ? "Cloud machine minutes"
              : src.label;
          return (
            <div
              key={src.key}
              className="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1.5 py-2.5 first:pt-0"
            >
              <div className="flex min-w-0 flex-1 basis-56 flex-col gap-1.5">
                <div className="flex min-w-0 items-baseline justify-between gap-3 text-caption">
                  <span className="min-w-0 truncate text-foreground">
                    {displayLabel}
                  </span>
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
                  <BillingSegmentedMeter share={loading ? 0 : src.usedShare} />
                ) : (
                  <span className="text-micro text-muted-foreground-3">
                    Pays for cloud machine time and official model calls after included allowances run out.
                  </span>
                )}
              </div>

              <div className="flex w-48 shrink-0 flex-col items-end gap-0.5 tabular-nums">
                <span className="flex h-5 items-center text-label font-medium text-foreground">
                  {loading || !sources ? (
                    <Skeleton className="h-4 w-20" />
                  ) : src.key === "balance" && account ? (
                    <NumberRoll
                      value={account.balanceMicros}
                      format={formatMicros}
                      className="font-sans text-label font-medium text-foreground"
                    />
                  ) : (
                    `${src.remaining} left`
                  )}
                </span>
                <span className="flex h-4 items-center text-micro text-muted-foreground-2">
                  {loading || !sources ? (
                    <Skeleton className="h-3 w-24" />
                  ) : src.total ? (
                    `${src.used} of ${src.total} used`
                  ) : canManage && onAddCredits ? (
                    <button
                      type="button"
                      onClick={onAddCredits}
                      className="inline-flex cursor-pointer items-center gap-1 text-foreground underline-offset-2 hover:underline"
                    >
                      <Plus className="size-3" />
                      <span>Add credits</span>
                    </button>
                  ) : (
                    "Available balance"
                  )}
                </span>
              </div>
            </div>
          );
        })}

        {/* Awake memory row */}
        <div className="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1.5 pt-2.5">
          <div className="flex min-w-0 flex-1 basis-56 flex-col gap-1.5">
            <div className="flex min-w-0 items-baseline justify-between gap-3 text-caption">
              <span className="min-w-0 truncate text-foreground">
                Awake memory
              </span>
              <span className="shrink-0 whitespace-nowrap text-muted-foreground-2 tabular-nums">
                {loading ? (
                  <Skeleton className="h-3 w-20" />
                ) : memoryCapGb > 0 ? (
                  `Plan cap ${formatCount(memoryCapGb)} GB`
                ) : account && account.balanceMicros > 0 ? (
                  "128 GB balance cap"
                ) : (
                  "No cloud capacity"
                )}
              </span>
            </div>
            <BillingSegmentedMeter
              share={
                loading
                  ? 0
                  : memoryCapGb > 0
                    ? memoryShare
                    : account && account.balanceMicros > 0
                      ? awakeMemoryGb / 128
                      : 0
              }
            />
          </div>
          <div className="flex w-48 shrink-0 flex-col items-end gap-0.5 tabular-nums">
            <span className="flex h-5 items-center text-label font-medium text-foreground">
              {loading ? (
                <Skeleton className="h-4 w-20" />
              ) : (
                `${formatCount(awakeMemoryGb)} / ${formatCount(
                  memoryCapGb > 0
                    ? memoryCapGb
                    : account && account.balanceMicros > 0
                      ? 128
                      : 0,
                )} GB`
              )}
            </span>
            <span className="flex h-4 items-center text-micro text-muted-foreground-2">
              {loading ? (
                <Skeleton className="h-3 w-24" />
              ) : plan?.maxSize ? (
                `Up to ${plan.maxSize} size · ${formatCount(plan.apiRpm)} rpm`
              ) : (
                "Local & SSH machines cost $0"
              )}
            </span>
          </div>
        </div>
      </div>
    </UsageCard>
  );
}

// ---------------------------------------------------------------------------
// Plan Comparison Grid (Free, Lite, Pro, Max + Monthly / Annual toggle)
// ---------------------------------------------------------------------------

function planBullets(plan: BillingPlan): string[] {
  if (plan.id === "free") {
    return [
      "Local Desktop & SSH devboxes ($0)",
      "Personal BYOK & Magpie relay",
      "Cloud machines via purchased balance",
      `${formatCount(plan.apiRpm)} req/min API rate`,
    ];
  }
  return [
    `${formatCount(plan.includedMachineMinutes)} cloud machine min / mo`,
    `${formatMicrosShort(plan.includedModelMicros)} included model credits`,
    `${formatCount(plan.memoryCapGb)} GB awake memory · up to ${plan.maxSize}`,
    `${formatCount(plan.apiRpm)} req/min API rate`,
  ];
}

export function PlanComparisonGrid({
  plans,
  account,
  loading,
  canManage,
  returnUrl = "/settings/billing",
  onPlanChanged,
}: {
  plans: readonly BillingPlan[] | undefined;
  account: BillingAccount | undefined;
  loading: boolean;
  canManage: boolean;
  returnUrl?: string;
  onPlanChanged?: (account: BillingAccount | undefined) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const checkoutPlan = useCheckoutPlan();
  const [interval, setInterval] = React.useState<BillingInterval>(
    account?.billingInterval === "annual" ? "annual" : "monthly",
  );
  const [pendingPlanId, setPendingPlanId] = React.useState<BillingPlan["id"] | null>(null);

  React.useEffect(() => {
    if (account?.billingInterval === "annual" || account?.billingInterval === "monthly") {
      setInterval(account.billingInterval);
    }
  }, [account?.billingInterval]);

  const orderedPlans = React.useMemo(() => {
    const source = plans && plans.length > 0 ? plans : FALLBACK_PLANS;
    const byId = new Map(source.map((p) => [p.id, p]));
    return CORE_PLAN_IDS.map((id) => byId.get(id)).filter((p): p is BillingPlan =>
      Boolean(p),
    );
  }, [plans]);

  const handleSelectPlan = (plan: BillingPlan) => {
    if (!canManage || checkoutPlan.isPending) return;
    setPendingPlanId(plan.id);
    checkoutPlan.mutate(
      { planId: plan.id, interval, returnUrl },
      {
        onSuccess: (res) => {
          applyCheckoutResult(res, platform, {
            instantSuccessMessage: `Switched to ${res.account?.plan.name ?? plan.name}`,
            onInstantSuccess: onPlanChanged,
          });
        },
        onError: (err) => toast.error(err.message),
        onSettled: () => setPendingPlanId(null),
      },
    );
  };

  const currentPlanId = account?.planId;
  const currentSort =
    orderedPlans.find((p) => p.id === currentPlanId)?.sortOrder ?? 0;

  return (
    <section className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-end justify-between gap-2 px-0.5">
        <div className="flex flex-col gap-0.5">
          <h2 className="text-label font-medium text-foreground">Plans</h2>
          <p className="text-caption text-muted-foreground-2">
            Included cloud machine minutes and official model credits reset every billing cycle.
          </p>
        </div>
        <BillingIntervalToggle value={interval} onChange={setInterval} />
      </div>

      <div className="grid grid-cols-1 gap-3 @xl:grid-cols-2 @4xl:grid-cols-4">
        {loading
          ? Array.from({ length: 4 }, (_, i) => (
              <div
                key={i}
                className="flex h-[240px] flex-col justify-between rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card"
              >
                <div className="flex flex-col gap-2">
                  <Skeleton className="h-5 w-16" />
                  <Skeleton className="h-7 w-24" />
                  <Skeleton className="mt-2 h-3 w-full" />
                  <Skeleton className="h-3 w-5/6" />
                  <Skeleton className="h-3 w-4/6" />
                </div>
                <Skeleton className="h-8 w-full rounded-md" />
              </div>
            ))
          : orderedPlans.map((plan) => {
              const isCurrent = currentPlanId === plan.id;
              const isPending = pendingPlanId === plan.id && checkoutPlan.isPending;
              const isUpgrade = plan.sortOrder > currentSort;
              const monthlyMicros = effectiveMonthlyPriceMicros(plan, interval);
              const showOriginal =
                interval === "annual" && plan.monthlyPriceMicros > 0;

              return (
                <div
                  key={plan.id}
                  className={cn(
                    "flex min-w-0 flex-col justify-between gap-4 rounded-[var(--radius-card)] border-[0.5px] bg-card p-4 shadow-card transition-colors",
                    isCurrent
                      ? "border-ring ring-1 ring-ring/25"
                      : "border-card-hairline",
                  )}
                >
                  <div className="flex flex-col gap-3">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-label font-semibold text-foreground">
                        {plan.name}
                      </span>
                      {isCurrent && <Pill tone="neutral">Current</Pill>}
                    </div>

                    <div className="flex items-baseline gap-1.5 tabular-nums">
                      <span className="text-title font-semibold tracking-[-0.02em] text-foreground">
                        {plan.monthlyPriceMicros === 0
                          ? "$0"
                          : formatMicrosShort(monthlyMicros)}
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        / mo{interval === "annual" && plan.monthlyPriceMicros > 0 ? " · billed yearly" : ""}
                      </span>
                      {showOriginal && (
                        <span className="ml-auto text-micro text-muted-foreground-3 line-through">
                          {formatMicrosShort(plan.monthlyPriceMicros)}
                        </span>
                      )}
                    </div>

                    <ul className="flex flex-col gap-1.5 text-caption text-muted-foreground-1">
                      {planBullets(plan).map((line) => (
                        <li key={line} className="flex items-start gap-1.5">
                          <Check className="mt-0.5 size-3 shrink-0 text-muted-foreground-2" />
                          <span className="min-w-0 leading-snug">{line}</span>
                        </li>
                      ))}
                    </ul>
                  </div>

                  <Button
                    type="button"
                    size="sm"
                    variant={isCurrent ? "outline" : isUpgrade ? "default" : "outline"}
                    disabled={isCurrent || !canManage || checkoutPlan.isPending}
                    onClick={() => handleSelectPlan(plan)}
                    className="w-full"
                  >
                    {isPending ? (
                      <>
                        <DotGridLoader size={10} />
                        <span>Switching…</span>
                      </>
                    ) : isCurrent ? (
                      "Current plan"
                    ) : !canManage ? (
                      "Admin required"
                    ) : isUpgrade ? (
                      `Upgrade to ${plan.name}`
                    ) : (
                      `Switch to ${plan.name}`
                    )}
                  </Button>
                </div>
              );
            })}
      </div>
    </section>
  );
}

// ---------------------------------------------------------------------------
// Add Credits Dialog (Stripe-ready + instant dev fallback)
// ---------------------------------------------------------------------------

export function AddCreditsDialog({
  open,
  onOpenChange,
  stripeConfigured = false,
  returnUrl = "/settings/billing",
  onFunded,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  stripeConfigured?: boolean;
  returnUrl?: string;
  onFunded?: (account: BillingAccount | undefined) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const checkoutCredits = useCheckoutCredits();
  const [choice, setChoice] = React.useState<number | "other">(
    TOPUP_PRESETS_MICROS[0]!,
  );
  const [other, setOther] = React.useState("");

  React.useEffect(() => {
    if (open) {
      setChoice(TOPUP_PRESETS_MICROS[0]!);
      setOther("");
    }
  }, [open]);

  const otherMicros = parseUsdToMicros(other);
  const amount = choice === "other" ? otherMicros : choice;
  const otherError =
    choice === "other" && other.trim() !== ""
      ? otherMicros === null
        ? "Enter an amount like 25 or 12.50."
        : otherMicros < MIN_TOPUP_MICROS
          ? `The minimum top-up is ${formatMicrosShort(MIN_TOPUP_MICROS)}.`
          : null
      : null;
  const valid = amount !== null && amount >= MIN_TOPUP_MICROS;

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!valid || amount === null || checkoutCredits.isPending) return;
    checkoutCredits.mutate(
      { amountMicros: amount, returnUrl },
      {
        onSuccess: (res) => {
          applyCheckoutResult(res, platform, {
            instantSuccessMessage: `Added ${formatMicrosShort(amount)}${
              res.account ? ` · balance ${formatMicros(res.account.balanceMicros)}` : ""
            }`,
            onInstantSuccess: (acct) => {
              onFunded?.(acct);
              onOpenChange(false);
            },
          });
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Add credits</DialogTitle>
            <DialogDescription>
              Purchased credits never expire and cover cloud machine minutes and official model calls after included plan allowances run out.
            </DialogDescription>
          </DialogHeader>

          <div
            className="grid grid-cols-4 gap-1.5"
            role="radiogroup"
            aria-label="Credit amount"
          >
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
                    active
                      ? "border-ring bg-secondary text-foreground"
                      : "border-border-2 text-muted-foreground-1 hover:bg-secondary/60",
                  )}
                >
                  {opt === "other" ? "Other" : formatMicrosShort(opt)}
                </button>
              );
            })}
          </div>

          {choice === "other" && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="billing-credits-other">Amount (USD)</Label>
              <Input
                id="billing-credits-other"
                inputMode="decimal"
                autoFocus
                value={other}
                onChange={(e) => setOther(e.target.value)}
                placeholder="25.00"
                aria-invalid={Boolean(otherError)}
                className="tabular-nums"
              />
              <span
                className={cn(
                  "h-4 text-micro",
                  otherError ? "text-destructive" : "text-muted-foreground-2",
                )}
              >
                {otherError ?? `Minimum ${formatMicrosShort(MIN_TOPUP_MICROS)}.`}
              </span>
            </div>
          )}

          <p className="text-micro text-muted-foreground-2">
            {stripeConfigured
              ? "Continues to Stripe Checkout to complete payment."
              : "Applies immediately to your workspace balance (local / instant billing mode)."}
          </p>

          <DialogFooter>
            <Button
              type="button"
              variant="ghost"
              onClick={() => onOpenChange(false)}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              disabled={!valid || checkoutCredits.isPending}
            >
              {checkoutCredits.isPending ? (
                <>
                  <DotGridLoader size={10} />
                  <span>{stripeConfigured ? "Redirecting…" : "Adding…"}</span>
                </>
              ) : valid && amount !== null ? (
                stripeConfigured ? (
                  `Continue · ${formatMicrosShort(amount)}`
                ) : (
                  `Add ${formatMicrosShort(amount)}`
                )
              ) : (
                "Add credits"
              )}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// Billing Policy Card (Out-of-Credits Policy + Credits Fallback)
// ---------------------------------------------------------------------------

const OUT_OF_CREDITS_OPTIONS: readonly {
  value: NonNullable<BillingPolicyInput["outOfCreditsPolicy"]>;
  label: string;
  description: string;
}[] = [
  {
    value: "block",
    label: "Block new cloud runs & official calls",
    description:
      "Stop starting cloud machines and official model requests once allowances and balance reach $0.",
  },
  {
    value: "allow_overdraft",
    label: "Allow overdraft",
    description:
      "Keep cloud machines and official model calls running smoothly even if balance drops below $0.",
  },
];

const CREDITS_FALLBACK_OPTIONS: readonly {
  value: NonNullable<BillingPolicyInput["creditsFallback"]>;
  label: string;
  description: string;
}[] = [
  {
    value: "ask_before_credits",
    label: "Ask before platform credits",
    description:
      "Prompt before falling back from personal subscriptions or BYOK keys to workspace credits.",
  },
  {
    value: "auto_credits",
    label: "Use platform credits automatically",
    description:
      "Seamlessly fall back to workspace credits when a personal connection is unavailable.",
  },
  {
    value: "block",
    label: "Never use platform credits",
    description:
      "Only allow local machines, SSH devboxes, personal subscriptions, and BYOK keys.",
  },
];

export function BillingPolicyCard({
  account,
  workspace,
  loading,
  canManage,
}: {
  account: BillingAccount | undefined;
  workspace: Workspace | undefined;
  loading: boolean;
  canManage: boolean;
}): React.JSX.Element {
  const updatePolicy = useUpdateBillingPolicy();
  const currentOutOfCredits = account?.outOfCreditsPolicy ?? "block";
  const currentFallback = workspace?.creditsFallback ?? "ask_before_credits";

  const handleUpdate = (patch: BillingPolicyInput, label: string) => {
    if (!canManage || updatePolicy.isPending) return;
    updatePolicy.mutate(patch, {
      onSuccess: () => toast.success(`Updated ${label}`),
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <SettingsSection
      title="Out-of-credits & fallback policy"
      description="Control what happens when workspace allowances run out or when a personal connection isn’t active."
    >
      <SettingsCard>
        <div className="flex flex-col gap-3 px-4 py-3.5">
          <div className="flex items-center justify-between gap-2">
            <span className="text-label font-medium text-foreground">
              Out-of-credits behavior
            </span>
            {!canManage && (
              <span className="inline-flex items-center gap-1 text-micro text-muted-foreground-2">
                <ShieldCheck className="size-3" />
                <span>Admin only</span>
              </span>
            )}
          </div>
          {loading ? (
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Skeleton className="h-[68px] w-full rounded-lg" />
              <Skeleton className="h-[68px] w-full rounded-lg" />
            </div>
          ) : (
            <div
              role="radiogroup"
              aria-label="Out-of-credits behavior"
              className="grid grid-cols-1 gap-2 sm:grid-cols-2"
            >
              {OUT_OF_CREDITS_OPTIONS.map((opt) => {
                const active = currentOutOfCredits === opt.value;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    disabled={!canManage || updatePolicy.isPending}
                    onClick={() => {
                      if (active) return;
                      handleUpdate(
                        { outOfCreditsPolicy: opt.value },
                        "out-of-credits policy",
                      );
                    }}
                    className={cn(
                      "flex min-h-[68px] flex-col gap-1 rounded-lg border-[0.5px] px-3 py-2.5 text-left transition-colors",
                      active
                        ? "border-ring bg-secondary"
                        : "border-border-2 hover:bg-secondary/60",
                      !canManage && "cursor-not-allowed opacity-70",
                      canManage && "cursor-pointer",
                    )}
                  >
                    <span className="flex items-center justify-between gap-2 text-caption font-medium text-foreground">
                      <span>{opt.label}</span>
                      {active && <Check className="size-3.5 shrink-0 text-foreground" />}
                    </span>
                    <span className="text-micro leading-snug text-muted-foreground-2">
                      {opt.description}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </div>

        <SettingsRow
          title="Credits fallback"
          description="How requests behave when a member doesn't have an active BYOK key or Desktop Magpie relay."
          control={
            loading ? (
              <Skeleton className="h-8 w-52 rounded-md" />
            ) : (
              <div
                role="radiogroup"
                aria-label="Credits fallback"
                className="flex w-full flex-col gap-1.5 sm:w-auto sm:min-w-[240px]"
              >
                {CREDITS_FALLBACK_OPTIONS.map((opt) => {
                  const active = currentFallback === opt.value;
                  return (
                    <button
                      key={opt.value}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      disabled={!canManage || updatePolicy.isPending}
                      onClick={() => {
                        if (active) return;
                        handleUpdate(
                          { creditsFallback: opt.value },
                          "credits fallback",
                        );
                      }}
                      title={opt.description}
                      className={cn(
                        "flex items-center justify-between gap-2 rounded-md border-[0.5px] px-2.5 py-1.5 text-left text-caption transition-colors",
                        active
                          ? "border-ring bg-secondary font-medium text-foreground"
                          : "border-border-2 text-muted-foreground-1 hover:bg-secondary/60 hover:text-foreground",
                        !canManage && "cursor-not-allowed opacity-70",
                        canManage && "cursor-pointer",
                      )}
                    >
                      <span className="truncate">{opt.label}</span>
                      {active && <Check className="size-3.5 shrink-0 text-foreground" />}
                    </button>
                  );
                })}
              </div>
            )
          }
        />
      </SettingsCard>
    </SettingsSection>
  );
}

// ---------------------------------------------------------------------------
// Paginated Ledger Table
// ---------------------------------------------------------------------------

function ledgerTypeTone(entry: LedgerEntry): "neutral" | "credit" | "debit" {
  if (entry.amountMicros > 0) return "credit";
  if (entry.amountMicros < 0) return "debit";
  return "neutral";
}

function ledgerDescription(entry: LedgerEntry): React.ReactNode {
  if (entry.description) return entry.description;
  if (entry.entryType === "model_usage" && entry.modelKey) return entry.modelKey;
  if (entry.machineId) return `Machine ${entry.machineId.slice(0, 8)}`;
  return "—";
}

export const BILLING_LEDGER_COLUMNS: AdminColumn<LedgerEntry>[] = [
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
          <CellLink
            to={`/threads/${e.threadId}`}
            className="shrink-0 text-micro text-muted-foreground-2"
          >
            thread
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
    header: "Machine min",
    className: "w-[100px] text-right tabular-nums text-muted-foreground-1",
    skeleton: "w-10",
    cell: (e) =>
      e.machineMinutes !== 0 ? (
        formatCount(e.machineMinutes)
      ) : (
        <span className="text-muted-foreground-3">—</span>
      ),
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

export function BillingLedgerTable({
  title = "Recent ledger",
  skeletonRows = 6,
}: {
  title?: string;
  skeletonRows?: number;
}): React.JSX.Element {
  const query = useLedger();
  const { rows, footer } = useCursorRows(query);
  return (
    <AdminTable
      title={title}
      columns={BILLING_LEDGER_COLUMNS}
      rows={rows}
      rowKey={(e) => String(e.id)}
      loading={query.isLoading}
      error={query.error}
      skeletonRows={skeletonRows}
      empty="No billing activity yet."
      minWidth={780}
      footer={<LoadMoreFooter noun="entries" {...footer} />}
    />
  );
}
