import * as React from "react";
import { Check, CreditCard, Plus, ShieldCheck } from "lucide-react";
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
  OptionCard,
  Pill as UiPill,
  SegmentedControl,
  SegmentedControlItem,
  SelectionIndicator,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  cn,
  toast,
  ModelName,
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
import { billingCheckoutAvailable, hasIncludedPlan } from "./billing-checkout-model";
import { creditsExhausted } from "./credits-model";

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

export { billingCheckoutAvailable } from "./billing-checkout-model";

/**
 * Calm, neutral notice for servers without a payment provider: no buy buttons, no red.
 * Same footprint in every surface so swapping it in for the buy controls doesn't jump.
 */
export function BillingUnavailableNotice({
  className,
  compact = false,
}: {
  className?: string;
  compact?: boolean;
}): React.JSX.Element {
  return (
    <div
      role="status"
      className={cn(
        "flex items-start gap-2.5 rounded-[var(--radius-card)] bg-section px-3.5 py-2.5 text-caption",
        className,
      )}
    >
      <CreditCard className="mt-0.5 size-4 shrink-0 text-muted-foreground-2" />
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="font-medium text-foreground">
          Payments aren’t set up yet
        </span>
        <span className="text-micro text-muted-foreground-2">
          {compact
            ? "Plans and credits can’t be bought on this server right now."
            : "Plans and credits can’t be bought on this server right now. Your current plan and balance keep working."}
        </span>
      </div>
    </div>
  );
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
    <SegmentedControl aria-label="Billing interval" className={className}>
      <SegmentedControlItem
        active={value === "monthly"}
        onClick={() => onChange("monthly")}
      >
        Monthly
      </SegmentedControlItem>
      <SegmentedControlItem
        active={value === "annual"}
        onClick={() => onChange("annual")}
        className="pr-1.5"
      >
        <span>Annual</span>
        <UiPill tone="neutral" size="sm" className="tabular-nums">
          Save {ANNUAL_DISCOUNT_PERCENT}%
        </UiPill>
      </SegmentedControlItem>
    </SegmentedControl>
  );
}

// ---------------------------------------------------------------------------
// Plan & Allowances Card (20-segment meters for minutes, credits, balance, RAM)
// ---------------------------------------------------------------------------

const PLACEHOLDER_SOURCES = [
  {
    key: "machine_minutes" as const,
    label: "Included machine minutes",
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
  const included = hasIncludedPlan(account);
  const official = account?.officialRoutes !== false;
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
            {creditsExhausted(account) && <Pill tone="neutral">Credits used up</Pill>}
            <span>Renews {formatDate(account.periodEnd)}</span>
          </span>
        ) : undefined
      }
    >
      {/* Headline plan strip */}
      <div className="flex min-h-11 flex-wrap items-center justify-between gap-3 border-b-[0.5px] border-border-1 pb-3">
        <div className="flex min-w-0 flex-wrap items-baseline gap-2">
          {loading || !plan ? (
            <Skeleton className="h-7 w-40" />
          ) : (
            <>
              <span className="text-title font-semibold tracking-[-0.02em] text-foreground">
                {plan.name}
              </span>
              <span className="text-label text-muted-foreground-2 tabular-nums">
                {included ? "Included" : formatPlanPrice(plan, interval)}
              </span>
              {!included && plan.monthlyPriceMicros > 0 && (
                <UiPill tone="neutral" className="self-center">
                  {interval === "annual" ? "Annual" : "Monthly"}
                </UiPill>
              )}
            </>
          )}
        </div>
      </div>

      {/* 20-segment meters */}
      <div className="flex flex-col divide-y-[0.5px] divide-border-1">
        {(sources ?? PLACEHOLDER_SOURCES).map((src) => {
          if (!official && src.key === "model_credits") return null;
          if (included && src.key === "balance" && !account?.balanceMicros) return null;
          return (
            <div
              key={src.key}
              className="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1.5 py-2.5 first:pt-0"
            >
              <div className="flex min-w-0 flex-1 basis-56 flex-col gap-1.5">
                <div className="flex min-w-0 items-baseline justify-between gap-3 text-caption">
                  <span className="min-w-0 truncate text-foreground">
                    {src.label}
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
                    {official
                      ? "Covers machine minutes and official model calls beyond included allowances."
                      : "Covers machine minutes beyond the plan allowance."}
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
                    <Button
                      type="button" variant="link"
                      onClick={onAddCredits}
                      className="inline-flex cursor-pointer items-center gap-1 text-foreground underline-offset-2 hover:underline"
                    >
                      <Plus className="size-3" />
                      <span>Add credits</span>
                    </Button>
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

/** 30000 → "30k", 150000 → "150k", 1500 → "1.5k". */
export function formatCompactCount(n: number): string {
  if (n >= 1_000_000) return `${Number((n / 1_000_000).toFixed(1))}M`;
  if (n >= 1_000) return `${Number((n / 1_000).toFixed(1))}k`;
  return formatCount(n);
}

/** 128 → "128 GB", 1024 → "1 TB". */
export function formatMemoryGb(gb: number): string {
  if (gb >= 1024 && gb % 1024 === 0) return `${gb / 1024} TB`;
  return `${formatCount(gb)} GB`;
}

function capitalize(raw: string): string {
  const v = raw.trim();
  return v ? v.charAt(0).toUpperCase() + v.slice(1) : v;
}

/**
 * Short label/value specs so plan cards stay one line per row even in the
 * 4-up grid (`30k / mo` instead of `30,000 machine minutes / mo`).
 */
function planSpecs(plan: BillingPlan, official: boolean, included: boolean): { label: string; value: string }[] {
  if (plan.id === "free") {
    return [
      { label: "Local & SSH", value: included ? "Included" : "$0" },
      { label: "BYOK & Magpie", value: "Included" },
      { label: "Machine minutes", value: included ? "0" : "Prepaid" },
      { label: "API rate", value: `${formatCount(plan.apiRpm)} rpm` },
    ];
  }
  return [
    {
      label: "Machine minutes",
      value: `${formatCompactCount(plan.includedMachineMinutes)} / mo`,
    },
    ...(official ? [{ label: "Model credits", value: formatMicrosShort(plan.includedModelMicros) }] : []),
    { label: "Awake memory", value: formatMemoryGb(plan.memoryCapGb) },
    ...(plan.maxSize ? [{ label: "Max size", value: capitalize(plan.maxSize) }] : []),
    { label: "API rate", value: `${formatCount(plan.apiRpm)} rpm` },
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

  const included = hasIncludedPlan(account);
  const official = account?.officialRoutes !== false;
  const checkoutAvailable = billingCheckoutAvailable(account);
  // Paid plans need a payment; moving to Free never does.
  const canBuy = (plan: BillingPlan) => Boolean(account) && !included && (checkoutAvailable || plan.id === "free");

  const handleSelectPlan = (plan: BillingPlan) => {
    if (!canManage || checkoutPlan.isPending || !canBuy(plan)) return;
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
  // Exactly one primary CTA: the next tier up from the current plan.
  const nextUpgradeId = orderedPlans.find((p) => p.sortOrder > currentSort)?.id;

  return (
    <section className="flex min-w-0 flex-col gap-2.5">
      <div className="flex flex-wrap items-end justify-between gap-2 px-0.5">
        <div className="flex flex-col gap-0.5">
          <h2 className="text-label font-medium text-foreground">Plans</h2>
          <p className="text-caption text-muted-foreground-2">
            {official
              ? "Included machine minutes and official model credits reset every billing cycle."
              : "Included machine minutes reset every billing cycle."}
          </p>
        </div>
        {!loading && !included && <BillingIntervalToggle value={interval} onChange={setInterval} />}
      </div>

      <div className="grid grid-cols-1 gap-3 @xl:grid-cols-2 @4xl:grid-cols-4">
        {loading
          ? Array.from({ length: 4 }, (_, i) => (
              <div
                key={i}
                aria-hidden="true"
                className="flex min-h-[260px] flex-col justify-between gap-4 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card"
              >
                <div className="flex flex-col gap-3">
                  <Skeleton className="h-5 w-16" />
                  <Skeleton className="h-8 w-24" />
                  <div className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3">
                    <Skeleton className="h-3.5 w-full" />
                    <Skeleton className="h-3.5 w-5/6" />
                    <Skeleton className="h-3.5 w-full" />
                    <Skeleton className="h-3.5 w-4/6" />
                  </div>
                </div>
                <Skeleton className="h-[var(--button-height-sm)] w-full rounded-md" />
              </div>
            ))
          : orderedPlans.map((plan) => {
              const isCurrent = currentPlanId === plan.id;
              const isIncludedTier = included && plan.sortOrder <= currentSort;
              const isPending = pendingPlanId === plan.id && checkoutPlan.isPending;
              const isUpgrade = plan.sortOrder > currentSort;
              const isPrimary = canManage && !included && checkoutAvailable && plan.id === nextUpgradeId;
              const monthlyMicros = effectiveMonthlyPriceMicros(plan, interval);
              const showOriginal =
                !included && interval === "annual" && plan.monthlyPriceMicros > 0;

              return (
                <div
                  key={plan.id}
                  className={cn(
                    "flex min-w-0 flex-col justify-between gap-4 rounded-[var(--radius-card)] border-[0.5px] bg-card p-4 shadow-card transition-[border-color,box-shadow]",
                    isCurrent ? "border-ring/45" : "border-card-hairline",
                  )}
                >
                  <div className="flex flex-col gap-3">
                    <div className="flex h-5 items-center justify-between gap-2">
                      <span className="text-label font-semibold text-foreground">
                        {plan.name}
                      </span>
                      {isCurrent && (
                        <UiPill tone="neutral">
                          <Check />
                          <span>Current</span>
                        </UiPill>
                      )}
                    </div>

                    <div className="flex items-baseline gap-1 tabular-nums">
                      <span className="text-display-sm font-semibold tracking-[-0.03em] text-foreground">
                        {isIncludedTier
                          ? "Included"
                          : plan.monthlyPriceMicros === 0
                            ? "$0"
                            : formatMicrosShort(monthlyMicros)}
                      </span>
                      {!isIncludedTier && <span className="text-caption text-muted-foreground-2">/ mo</span>}
                      {showOriginal && (
                        <span className="ml-auto text-caption text-muted-foreground-3 line-through">
                          {formatMicrosShort(plan.monthlyPriceMicros)}
                        </span>
                      )}
                    </div>

                    <dl className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3 text-caption">
                      {planSpecs(plan, official, isIncludedTier).map((spec) => (
                        <div
                          key={spec.label}
                          className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-1 gap-y-0.5"
                        >
                          <dt className="min-w-0 truncate text-muted-foreground-2">
                            {spec.label}
                          </dt>
                          <dd className="shrink-0 font-medium text-foreground tabular-nums">
                            {spec.value}
                          </dd>
                        </div>
                      ))}
                    </dl>
                  </div>

                  {(!included || isCurrent) && (
                    <Button
                      type="button"
                      size="sm"
                      variant={isPrimary ? "default" : "outline"}
                      disabled={isCurrent || !canManage || !canBuy(plan) || checkoutPlan.isPending}
                      onClick={() => handleSelectPlan(plan)}
                      className="w-full"
                    >
                      {included ? "Included" : isPending ? (
                        <>
                          <DotGridLoader size={10} />
                          <span>Switching…</span>
                        </>
                      ) : isCurrent ? (
                        "Current plan"
                      ) : !canManage ? (
                        "Admin required"
                      ) : !canBuy(plan) ? (
                        "Not available yet"
                      ) : isUpgrade ? (
                        `Upgrade to ${plan.name}`
                      ) : (
                        `Switch to ${plan.name}`
                      )}
                    </Button>
                  )}
                </div>
              );
            })}
      </div>
      {!loading && account && !included && (
        <p className="px-0.5 text-micro text-muted-foreground-2">
          {!checkoutAvailable
            ? "Paid plans open once payments are set up on this server."
            : interval === "annual"
              ? "Annual prices are shown per month and billed yearly."
              : `Prices are billed monthly. Switch to annual billing to save ${ANNUAL_DISCOUNT_PERCENT}%.`}
        </p>
      )}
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
  available = true,
  official = true,
  returnUrl = "/settings/billing",
  onFunded,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  stripeConfigured?: boolean;
  /** False when the server has no payment provider: the dialog explains, never grants. */
  available?: boolean;
  official?: boolean;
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
  const valid = available && amount !== null && amount >= MIN_TOPUP_MICROS;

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

  if (!available) {
    return (
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="sm:max-w-md">
          <div className="flex flex-col gap-4">
            <DialogHeader>
              <DialogTitle>Add credits</DialogTitle>
              <DialogDescription>
                Purchased credits cover machine minutes{official ? " and official model calls" : ""} beyond included allowances.
              </DialogDescription>
            </DialogHeader>
            <BillingUnavailableNotice />
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                Close
              </Button>
            </DialogFooter>
          </div>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Add credits</DialogTitle>
            <DialogDescription>
              Purchased credits never expire and cover machine minutes{official ? " and official model calls" : ""} beyond included allowances.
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
                <OptionCard
                  key={String(opt)}
                  selected={active}
                  onClick={() => setChoice(opt)}
                  className={cn(
                    "h-10 rounded-md text-center text-label font-medium tabular-nums",
                    active ? "text-foreground" : "text-muted-foreground-1",
                  )}
                >
                  {opt === "other" ? "Other" : formatMicrosShort(opt)}
                </OptionCard>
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
              : "Development server: applies immediately without a payment."}
          </p>

          <DialogFooter>
            <Button
              type="button"
              variant="ghost"
              onClick={() => onOpenChange(false)}
            >
              Cancel
            </Button>
            <Button variant="outline"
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

function outOfCreditsOptions(official: boolean): readonly {
  value: NonNullable<BillingPolicyInput["outOfCreditsPolicy"]>;
  label: string;
  description: string;
}[] {
  return [
    {
      value: "block",
      label: official ? "Block new cloud runs & official calls" : "Block new cloud runs",
      description: official
        ? "Stop starting Cloud sandboxes and official model requests once allowances and balance reach $0."
        : "Stop starting Cloud sandboxes once allowances and balance reach $0.",
    },
    {
      value: "allow_overdraft",
      label: "Allow overdraft",
      description: official
        ? "Keep Cloud and official model calls running smoothly even if balance drops below $0."
        : "Keep Cloud sandboxes running smoothly even if balance drops below $0.",
    },
  ];
}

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
  const official = account?.officialRoutes !== false;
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
              {outOfCreditsOptions(official).map((opt) => {
                const active = currentOutOfCredits === opt.value;
                // Overdraft runs past $0 on credit nobody collects: only the server operator
                // may turn it on (TON-106). Anyone who manages billing may turn it off.
                const operatorOnly = opt.value === "allow_overdraft" && !account?.operator;
                return (
                  <OptionCard
                    key={opt.value}
                    selected={active}
                    disabled={!canManage || updatePolicy.isPending || (operatorOnly && !active)}
                    onClick={() => {
                      if (active) return;
                      handleUpdate(
                        { outOfCreditsPolicy: opt.value },
                        "out-of-credits policy",
                      );
                    }}
                    className="flex min-h-[68px] flex-col gap-1 px-3 py-2.5"
                  >
                    <span className="flex items-center justify-between gap-2 text-caption font-medium text-foreground">
                      <span>{opt.label}</span>
                      <SelectionIndicator checked={active} />
                    </span>
                    <span className="pr-6 text-micro leading-snug text-muted-foreground-2">
                      {operatorOnly && !active
                        ? "Only the server operator can allow overdraft."
                        : opt.description}
                    </span>
                  </OptionCard>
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
                    <OptionCard
                      key={opt.value}
                      selected={active}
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
                        "flex items-center justify-between gap-2 rounded-md px-2.5 py-1.5 text-caption",
                        active
                          ? "font-medium text-foreground"
                          : "text-muted-foreground-1 hover:text-foreground",
                      )}
                    >
                      <span className="truncate">{opt.label}</span>
                      <SelectionIndicator checked={active} className="size-3.5" />
                    </OptionCard>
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
  if (entry.entryType === "model_usage" && entry.modelKey) {
    return <ModelName name={entry.modelKey} size={12} />;
  }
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
    header: "Machine minutes",
    className: "w-[132px] text-right tabular-nums text-muted-foreground-1",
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
