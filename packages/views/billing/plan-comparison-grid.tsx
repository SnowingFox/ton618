import * as React from "react";
import { Check } from "lucide-react";
import {
  useCheckoutPlan,
  usePlatform,
  type BillingAccount,
  type BillingPlan,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  Pill as UiPill,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { formatCount, formatMicrosShort } from "../admin/admin-format";
import {
  billingCheckoutAvailable,
  hasIncludedPlan,
} from "./billing-checkout-model";
import {
  ANNUAL_DISCOUNT_PERCENT,
  BillingIntervalToggle,
  CORE_PLAN_IDS,
  FALLBACK_PLANS,
  applyCheckoutResult,
  effectiveMonthlyPriceMicros,
  formatMemoryGb,
  type BillingInterval,
} from "./billing-plans-model";

/** The same lines in every card, so that they can be compared across. */
function planSpecs(plan: BillingPlan, official: boolean): { label: string; value: string }[] {
  const none = "—";
  return [
    ...(official ? [{ label: "Credits", value: plan.includedModelMicros > 0 ? formatMicrosShort(plan.includedModelMicros) : none }] : []),
    { label: "Machine minutes", value: plan.includedMachineMinutes > 0 ? formatCount(plan.includedMachineMinutes) : none },
    { label: "Memory at once", value: formatMemoryGb(plan.memoryCapGb) },
    { label: "Largest sandbox", value: plan.maxVcpu > 0 ? `${plan.maxVcpu} vCPU, ${formatMemoryGb(plan.maxMemoryGb)}` : "Any" },
    { label: "Drive", value: plan.driveGb > 0 ? formatMemoryGb(plan.driveGb) : none },
    { label: "Snapshots", value: plan.snapshotGb > 0 ? formatMemoryGb(plan.snapshotGb) : none },
  ];
}

export function PlanComparisonGrid({
  plans,
  account,
  loading,
  canManage,
  returnUrl = "/settings/billing",
  onPlanChanged,
  children,
}: {
  plans: readonly BillingPlan[] | undefined;
  account: BillingAccount | undefined;
  loading: boolean;
  canManage: boolean;
  returnUrl?: string;
  onPlanChanged?: (account: BillingAccount | undefined) => void;
  /** Below the four cards. */
  children?: React.ReactNode;
}): React.JSX.Element {
  const platform = usePlatform();
  const checkoutPlan = useCheckoutPlan();
  const [interval, setInterval] = React.useState<BillingInterval>(
    account?.billingInterval === "annual" ? "annual" : "monthly",
  );
  const [pendingPlanId, setPendingPlanId] = React.useState<
    BillingPlan["id"] | null
  >(null);

  React.useEffect(() => {
    if (
      account?.billingInterval === "annual" ||
      account?.billingInterval === "monthly"
    ) {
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
  const canBuy = (plan: BillingPlan) =>
    Boolean(account) && !included && (checkoutAvailable || plan.id === "free");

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
            {loading ? (
              <Skeleton className="inline-block h-3 w-72 max-w-full align-middle" />
            ) : account?.billingEnforced === false ? (
              "No limits on this server."
            ) : official ? (
              "Included machine minutes and official model credits reset every billing cycle."
            ) : (
              "Included machine minutes reset every billing cycle."
            )}
          </p>
        </div>
        {!loading && !included && (
          <BillingIntervalToggle value={interval} onChange={setInterval} />
        )}
      </div>

      <div className="grid grid-cols-1 gap-3 @xl:grid-cols-2 @4xl:grid-cols-4">
        {loading
          ? Array.from({ length: 4 }, (_, i) => (
              <div
                key={i}
                aria-hidden="true"
                className="flex min-h-[294px] flex-col justify-between gap-4 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card"
              >
                <div className="flex flex-col gap-3">
                  <Skeleton className="h-5 w-16" />
                  <Skeleton className="h-8 w-24" />
                  <div className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3">
                    <Skeleton className="h-3.5 w-full" />
                    <Skeleton className="h-3.5 w-5/6" />
                    <Skeleton className="h-3.5 w-full" />
                    <Skeleton className="h-3.5 w-4/6" />
                    <Skeleton className="h-3.5 w-full" />
                    <Skeleton className="h-3.5 w-3/6" />
                  </div>
                </div>
                <Skeleton className="h-[var(--button-height-sm)] w-full rounded-md" />
              </div>
            ))
          : orderedPlans.map((plan) => {
              const isCurrent = currentPlanId === plan.id;
              const isIncludedTier = included && plan.sortOrder <= currentSort;
              const isPending =
                pendingPlanId === plan.id && checkoutPlan.isPending;
              const isUpgrade = plan.sortOrder > currentSort;
              const isPrimary =
                canManage &&
                !included &&
                checkoutAvailable &&
                plan.id === nextUpgradeId;
              const monthlyMicros = effectiveMonthlyPriceMicros(plan, interval);
              const showOriginal =
                !included &&
                interval === "annual" &&
                plan.monthlyPriceMicros > 0;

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
                      {!isIncludedTier && (
                        <span className="text-caption text-muted-foreground-2">
                          / mo
                        </span>
                      )}
                      {showOriginal && (
                        <span className="ml-auto text-caption text-muted-foreground-3 line-through">
                          {formatMicrosShort(plan.monthlyPriceMicros)}
                        </span>
                      )}
                    </div>

                    <dl className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3 text-caption">
                      {planSpecs(plan, official).map((spec) => (
                        <div
                          key={spec.label}
                          // The longest row is 4px too wide for four cards beside each other.
                          className={cn("flex min-w-0 flex-wrap items-baseline justify-between gap-x-1 gap-y-0.5", spec.label === "Largest sandbox" && "tracking-[-0.02em]")}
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
                      disabled={
                        isCurrent ||
                        !canManage ||
                        !canBuy(plan) ||
                        checkoutPlan.isPending
                      }
                      onClick={() => handleSelectPlan(plan)}
                      className="w-full"
                    >
                      {included ? (
                        "Included"
                      ) : isPending ? (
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
      {children}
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
