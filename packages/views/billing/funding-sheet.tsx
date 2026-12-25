import * as React from "react";
import {
  ArrowRight,
  Check,
  KeyRound,
  Laptop,
  ShieldAlert,
} from "lucide-react";
import {
  useAuthMe,
  useAuthProviders,
  useBillingPlans,
  useBootstrap,
  useCheckoutCredits,
  useCheckoutPlan,
  usePlatform,
  type BillingAccount,
  type BillingPlan,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  IconTile,
  Input,
  OptionCard,
  cn,
  toast,
} from "@ton618/ui";
import {
  MIN_TOPUP_MICROS,
  TOPUP_PRESETS_MICROS,
  formatMicros,
  formatMicrosShort,
  parseUsdToMicros,
} from "../admin/admin-format";
import { AppLink, useOptionalNavigation } from "../navigation";
import {
  PHONE_SHEET,
  PHONE_SHEET_BODY,
  PHONE_SHEET_HEADER,
  useIsPhone,
} from "../settings/responsive";
import { hasIncludedPlan } from "./billing-checkout-model";
import { useCreditsAccount } from "./credits-account";
import { creditsNeeds, officialOffer, type CreditsNeed, type LastTurnError } from "./credits-model";
import { OfficialNoPaymentDialog } from "./official-no-payment-dialog";
import {
  BillingIntervalToggle,
  BillingUnavailableNotice,
  FALLBACK_PLANS,
  PAID_QUICK_PLAN_IDS,
  applyCheckoutResult,
  billingCheckoutAvailable,
  canManageBilling,
  effectiveMonthlyPriceMicros,
  formatCompactCount,
  formatMemoryGb,
  type BillingInterval,
} from "./billing-shared";

// ---------------------------------------------------------------------------
// Funding gate hook
// ---------------------------------------------------------------------------

export type FundingNeed = "machine" | "llm";

export interface CheckFundingInput {
  runsOnCloud: boolean;
  usesOfficialModel: boolean;
}

export interface UseFundingGateResult {
  account: BillingAccount | undefined;
  isLoading: boolean;
  stripeEnabled: boolean;
  checkFunding: (input: CheckFundingInput) => FundingNeed[];
}

/** Maps the credits model's needs onto the funding sheet's. */
export function toFundingNeeds(needs: readonly CreditsNeed[]): FundingNeed[] {
  return needs.map((n) => (n === "official" ? "llm" : "machine"));
}

/**
 * Pre-send funding check. Only billed work can need funding (Official models, cloud
 * machines), only on a server that enforces billing; subscriptions, own keys and local or
 * self-hosted servers never do (TON-92).
 */
export function useFundingGate(lastError?: LastTurnError): UseFundingGateResult {
  const { account, isLoading } = useCreditsAccount({ lastError });
  const providersQuery = useAuthProviders();

  const checkFunding = React.useCallback(
    ({ runsOnCloud, usesOfficialModel }: CheckFundingInput): FundingNeed[] =>
      toFundingNeeds(creditsNeeds(account, { runsOnCloud, usesOfficialModel })),
    [account],
  );

  return {
    account,
    isLoading,
    stripeEnabled: Boolean(
      account?.stripeConfigured || providersQuery.data?.stripeEnabled,
    ),
    checkFunding,
  };
}

// ---------------------------------------------------------------------------
// Capy-style FundingSheet modal
// ---------------------------------------------------------------------------

export interface FundingSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  needs: FundingNeed[];
  onFunded?: () => void;
  onSwitchToLocal?: () => void;
  returnUrl?: string;
}

export function FundingSheet({
  open,
  onOpenChange,
  needs,
  onFunded,
  onSwitchToLocal,
  returnUrl = "/settings/billing",
}: FundingSheetProps): React.JSX.Element | null {
  const isPhone = useIsPhone();
  const platform = usePlatform();
  const nav = useOptionalNavigation();
  const meQuery = useAuthMe({ enabled: open });
  const bootstrapQuery = useBootstrap({ enabled: open });
  const { account, isLoading, modelsLoading, reloadModels } = useCreditsAccount({ enabled: open });
  const plansQuery = useBillingPlans({ enabled: open });
  const checkoutPlan = useCheckoutPlan();
  const checkoutCredits = useCheckoutCredits();

  const [interval, setInterval] = React.useState<BillingInterval>("monthly");
  const [pendingPlanId, setPendingPlanId] = React.useState<
    BillingPlan["id"] | null
  >(null);
  const [creditChoice, setCreditChoice] = React.useState<number | "other">(
    TOPUP_PRESETS_MICROS[0]!,
  );
  const [customUsd, setCustomUsd] = React.useState("");

  React.useEffect(() => {
    if (!open) return;
    setCreditChoice(TOPUP_PRESETS_MICROS[0]!);
    setCustomUsd("");
    if (
      account?.billingInterval === "annual" ||
      account?.billingInterval === "monthly"
    ) {
      setInterval(account.billingInterval);
    }
  }, [open, account?.billingInterval]);

  const included = hasIncludedPlan(account);
  React.useEffect(() => {
    if (open && included) onOpenChange(false);
  }, [open, included, onOpenChange]);
  const canManage = canManageBilling(
    meQuery.data,
    bootstrapQuery.data?.workspace,
  );
  // No payment provider on this server (TON-106): no buy buttons, a calm notice instead.
  const checkoutUnavailable =
    Boolean(account) && !billingCheckoutAvailable(account);
  // `needs` is why this was opened. What a payment brings can change while it is open: the cap, another admin's credits, the
  // model list. So the form and its handlers ask again. Where Official has nothing for this person, or the list can't be
  // loaded, Cloud alone is left.
  const offer = needs.includes("llm") ? officialOffer(account) : undefined;
  const needsLlm = offer === "yes";
  const cloudAlone = needs.includes("machine") && (offer === "none" || (offer === "unknown" && !modelsLoading));
  const noPayment = !offer || offer === "yes" || cloudAlone ? undefined : offer;
  const canBuy = canManage && !checkoutUnavailable && !noPayment;
  const showNonAdminNotice =
    !meQuery.isLoading && !canManage && !checkoutUnavailable;

  const needsMachine = needs.includes("machine") || needs.length === 0;

  const title = needsLlm
    ? "Add credits for Official models"
    : "Cloud needs credits or a plan";

  const subtitle = checkoutUnavailable
    ? needsLlm
      ? "Official models and Cloud run on workspace credits. Your own subscriptions, API keys, local devices and SSH devboxes stay free."
      : "Cloud runs on a plan or a credit balance. Running locally on Desktop or an SSH devbox costs $0."
    : needsLlm
      ? "Official models are billed to your workspace's credits. Your own subscriptions, API keys, local devices and SSH devboxes stay free."
      : "Choose a plan with included machine minutes or add a credit balance to run in the cloud. Running locally on Desktop or an SSH devbox costs $0.";

  const quickPlans = React.useMemo(() => {
    const source =
      plansQuery.data && plansQuery.data.length > 0
        ? plansQuery.data
        : FALLBACK_PLANS;
    const byId = new Map(source.map((p) => [p.id, p]));
    return PAID_QUICK_PLAN_IDS.map((id) => byId.get(id)).filter(
      (p): p is BillingPlan => Boolean(p),
    );
  }, [plansQuery.data]);

  const customMicros = parseUsdToMicros(customUsd);
  const topUpAmount = creditChoice === "other" ? customMicros : creditChoice;
  const customError =
    creditChoice === "other" && customUsd.trim() !== ""
      ? customMicros === null
        ? "Enter an amount like 25 or 12.50."
        : customMicros < MIN_TOPUP_MICROS
          ? `Minimum ${formatMicrosShort(MIN_TOPUP_MICROS)}.`
          : null
      : null;
  const canTopUp =
    canBuy &&
    topUpAmount !== null &&
    topUpAmount >= MIN_TOPUP_MICROS &&
    !checkoutCredits.isPending;

  const handleChoosePlan = (plan: BillingPlan) => {
    if (!canBuy || checkoutPlan.isPending) return;
    setPendingPlanId(plan.id);
    checkoutPlan.mutate(
      { planId: plan.id, interval, returnUrl },
      {
        onSuccess: (res) => {
          applyCheckoutResult(res, platform, {
            instantSuccessMessage: `Switched to ${res.account?.plan.name ?? plan.name}`,
            onInstantSuccess: () => {
              onFunded?.();
              onOpenChange(false);
            },
          });
        },
        onError: (err) => toast.error(err.message),
        onSettled: () => setPendingPlanId(null),
      },
    );
  };

  const handleTopUp = (e: React.FormEvent) => {
    e.preventDefault();
    if (!canTopUp || topUpAmount === null) return;
    checkoutCredits.mutate(
      { amountMicros: topUpAmount, returnUrl },
      {
        onSuccess: (res) => {
          applyCheckoutResult(res, platform, {
            instantSuccessMessage: `Added ${formatMicrosShort(topUpAmount)}${
              res.account
                ? ` · balance ${formatMicros(res.account.balanceMicros)}`
                : ""
            }`,
            onInstantSuccess: () => {
              onFunded?.();
              onOpenChange(false);
            },
          });
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  if (included || (open && isLoading)) return null;
  if (account && noPayment) {
    return <OfficialNoPaymentDialog account={account} offer={noPayment} checking={modelsLoading} onRetry={() => void reloadModels()} open={open} onOpenChange={onOpenChange} />;
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className={cn("gap-0 sm:max-w-[600px]", PHONE_SHEET)}
        initialFocus={!isPhone}
      >
        <DialogHeader className={cn("pb-3", PHONE_SHEET_HEADER)}>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="text-caption leading-relaxed">
            {subtitle}
          </DialogDescription>
        </DialogHeader>

        <div className={cn("flex min-w-0 flex-col gap-4", PHONE_SHEET_BODY)}>
          {/* Non-admin member notice */}
          {showNonAdminNotice && (
            <div className="flex items-start gap-2.5 rounded-[var(--radius-card)] bg-section px-3.5 py-2.5 text-caption">
              <ShieldAlert className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="font-medium text-foreground">
                  Ask a workspace admin to add credits or pick a plan
                </span>
                <span className="text-micro text-muted-foreground-2">
                  You can still run locally on your Desktop or SSH devbox, or connect your own API key below.
                </span>
              </div>
            </div>
          )}

          {checkoutUnavailable && <BillingUnavailableNotice />}

          {!checkoutUnavailable && (
            <>
          {/* Quick Plan Cards */}
          <div className="flex flex-col gap-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-caption font-medium text-foreground">
                Pick a plan
              </span>
              <BillingIntervalToggle value={interval} onChange={setInterval} />
            </div>

            <div
              role="radiogroup"
              aria-label="Quick plan"
              className="grid grid-cols-1 gap-2 sm:grid-cols-3"
            >
              {quickPlans.map((plan) => {
                const isCurrent = account?.planId === plan.id;
                const isPending =
                  pendingPlanId === plan.id && checkoutPlan.isPending;
                const monthlyMicros = effectiveMonthlyPriceMicros(
                  plan,
                  interval,
                );
                return (
                  <OptionCard
                    key={plan.id}
                    selected={isCurrent}
                    disabled={
                      !canBuy || isCurrent || checkoutPlan.isPending
                    }
                    onClick={() => handleChoosePlan(plan)}
                    className="group/plan flex min-w-0 flex-col gap-3 p-3 disabled:opacity-100"
                  >
                    <div className="flex items-baseline justify-between gap-2">
                      <span className="text-label font-semibold text-foreground">
                        {plan.name}
                      </span>
                      <span className="text-label font-semibold text-foreground tabular-nums">
                        {formatMicrosShort(monthlyMicros)}
                        <span className="text-caption font-normal text-muted-foreground-2">
                          {" "}/ mo
                        </span>
                      </span>
                    </div>
                    <dl className="flex flex-col gap-1 text-caption">
                      <div className="flex items-baseline justify-between gap-2">
                        <dt className="truncate text-muted-foreground-2">Machine minutes</dt>
                        <dd className="shrink-0 font-medium text-foreground tabular-nums">
                          {formatCompactCount(plan.includedMachineMinutes)}
                        </dd>
                      </div>
                      {account?.officialRoutes !== false && (
                        <div className="flex items-baseline justify-between gap-2">
                          <dt className="truncate text-muted-foreground-2">Model credits</dt>
                          <dd className="shrink-0 font-medium text-foreground tabular-nums">
                            {formatMicrosShort(plan.includedModelMicros)}
                          </dd>
                        </div>
                      )}
                      <div className="flex items-baseline justify-between gap-2">
                        <dt className="truncate text-muted-foreground-2">Memory cap</dt>
                        <dd className="shrink-0 font-medium text-foreground tabular-nums">
                          {formatMemoryGb(plan.memoryCapGb)}
                        </dd>
                      </div>
                    </dl>
                    <span
                      className={cn(
                        "inline-flex h-[var(--button-height-sm)] w-full items-center justify-center gap-1.5 rounded-md text-caption font-medium transition-colors",
                        isCurrent
                          ? "text-muted-foreground-2"
                          : "border-[0.5px] border-border-2 bg-button text-foreground shadow-plate group-hover/plan:bg-button-hover",
                        !canManage && !isCurrent && "opacity-60",
                      )}
                    >
                      {isPending ? (
                        <>
                          <DotGridLoader size={9} />
                          <span>Switching…</span>
                        </>
                      ) : isCurrent ? (
                        <>
                          <Check className="size-3.5" />
                          <span>Current plan</span>
                        </>
                      ) : (
                        `Choose ${plan.name}`
                      )}
                    </span>
                  </OptionCard>
                );
              })}
            </div>
          </div>

          {/* Quick Credits Top-up row */}
          <form
            onSubmit={handleTopUp}
            className="flex flex-col gap-2.5 rounded-[var(--radius-card)] bg-section p-3"
          >
            <div className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
              <span className="text-caption font-medium text-foreground">
                Or add credits
              </span>
              <span className="text-micro text-muted-foreground-2">
                Never expire · pay as you go
              </span>
            </div>

            <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
              <div
                role="radiogroup"
                aria-label="Quick credit amount"
                className="grid flex-1 grid-cols-4 gap-1.5"
              >
                {[...TOPUP_PRESETS_MICROS, "other" as const].map((opt) => {
                  const active = creditChoice === opt;
                  return (
                    <OptionCard
                      key={String(opt)}
                      selected={active}
                      disabled={!canManage}
                      onClick={() => setCreditChoice(opt)}
                      className={cn(
                        "h-[var(--button-height-default)] min-w-0 rounded-md bg-card px-2 text-center text-caption font-medium tabular-nums",
                        active
                          ? "bg-card text-foreground shadow-plate"
                          : "text-muted-foreground-1 hover:bg-card hover:text-foreground",
                      )}
                    >
                      {opt === "other" ? "Custom" : formatMicrosShort(opt)}
                    </OptionCard>
                  );
                })}
              </div>

              <Button variant="plate"
                type="submit"
                disabled={!canTopUp}
                className="shrink-0 sm:min-w-[104px]"
              >
                {checkoutCredits.isPending ? (
                  <>
                    <DotGridLoader size={9} />
                    <span>Adding…</span>
                  </>
                ) : topUpAmount !== null && topUpAmount >= MIN_TOPUP_MICROS ? (
                  `Add ${formatMicrosShort(topUpAmount)}`
                ) : (
                  "Add credits"
                )}
              </Button>
            </div>

            {creditChoice === "other" && (
              <div className="flex flex-col gap-1">
                <Input
                  inputMode="decimal"
                  value={customUsd}
                  disabled={!canManage}
                  onChange={(e) => setCustomUsd(e.target.value)}
                  placeholder="Enter USD amount (min $5)"
                  aria-label="Custom USD amount"
                  aria-invalid={Boolean(customError)}
                  className="tabular-nums"
                  autoFocus
                />
                <span
                  className={cn(
                    "h-4 text-micro",
                    customError ? "text-destructive" : "text-muted-foreground-2",
                  )}
                >
                  {customError ?? `Minimum ${formatMicrosShort(MIN_TOPUP_MICROS)}.`}
                </span>
              </div>
            )}
          </form>

            </>
          )}

          {/* Escape hatches ($0 alternatives) */}
          {((needsMachine && onSwitchToLocal) || needsLlm) && (
            <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-2">
              {needsMachine && onSwitchToLocal && (
                <div className="flex items-center justify-between gap-3 px-3 py-2.5">
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <IconTile size="sm">
                      <Laptop />
                    </IconTile>
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="text-caption font-medium text-foreground">
                        Run locally instead
                      </span>
                      <span className="truncate text-micro text-muted-foreground-2">
                        Your Desktop or SSH devbox, at $0 machine cost.
                      </span>
                    </div>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    onClick={() => {
                      onSwitchToLocal();
                      onOpenChange(false);
                    }}
                  >
                    Switch to local
                  </Button>
                </div>
              )}

              {needsLlm && (
                <div className="flex items-center justify-between gap-3 px-3 py-2.5">
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <IconTile size="sm">
                      <KeyRound />
                    </IconTile>
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="text-caption font-medium text-foreground">
                        Use your own API key or Desktop Magpie
                      </span>
                      <span className="truncate text-micro text-muted-foreground-2">
                        No markup on keys and subscriptions you bring.
                      </span>
                    </div>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    onClick={() => {
                      onOpenChange(false);
                      nav?.push("/settings/models");
                    }}
                  >
                    <span>Models</span>
                    <ArrowRight className="size-3" />
                  </Button>
                </div>
              )}
            </div>
          )}

          {/* Footer link to full billing page */}
          <div className="-mx-4 -mb-4 flex items-center justify-between gap-3 border-t-[0.5px] border-border-1 px-4 py-3 text-micro text-muted-foreground-2">
            <span className="min-w-0 truncate">
              {account?.stripeConfigured
                ? "Payments processed securely by Stripe."
                : account?.checkout === "instant"
                  ? "Development server: credits apply without a payment."
                  : "Local machines and your own keys always cost $0."}
            </span>
            {nav ? (
              <AppLink
                to="/settings/billing"
                onClick={() => onOpenChange(false)}
                className="inline-flex shrink-0 items-center gap-1 font-medium text-foreground underline-offset-4 hover:underline"
              >
                <span>Open billing</span>
                <ArrowRight className="size-3" />
              </AppLink>
            ) : null}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
