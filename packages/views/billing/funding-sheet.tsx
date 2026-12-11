import * as React from "react";
import {
  AlertTriangle,
  ArrowRight,
  KeyRound,
  Laptop,
  ShieldAlert,
} from "lucide-react";
import {
  useAuthMe,
  useAuthProviders,
  useBillingAccount,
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
  Input,
  cn,
  toast,
} from "@ton618/ui";
import {
  MIN_TOPUP_MICROS,
  TOPUP_PRESETS_MICROS,
  formatCount,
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
import {
  BillingIntervalToggle,
  FALLBACK_PLANS,
  PAID_QUICK_PLAN_IDS,
  applyCheckoutResult,
  canManageBilling,
  effectiveMonthlyPriceMicros,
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

export function useFundingGate(): UseFundingGateResult {
  const accountQuery = useBillingAccount();
  const providersQuery = useAuthProviders();
  const account = accountQuery.data;

  const checkFunding = React.useCallback(
    ({ runsOnCloud, usesOfficialModel }: CheckFundingInput): FundingNeed[] => {
      if (!account) return [];
      if (account.outOfCreditsPolicy === "allow_overdraft") return [];

      const needs: FundingNeed[] = [];
      if (
        runsOnCloud &&
        ((account.planId === "free" && account.balanceMicros <= 0) ||
          account.outOfCredits)
      ) {
        needs.push("machine");
      }
      if (usesOfficialModel && account.outOfCredits) {
        needs.push("llm");
      }
      return needs;
    },
    [account],
  );

  return {
    account,
    isLoading: accountQuery.isLoading,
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
}: FundingSheetProps): React.JSX.Element {
  const isPhone = useIsPhone();
  const platform = usePlatform();
  const nav = useOptionalNavigation();
  const meQuery = useAuthMe({ enabled: open });
  const bootstrapQuery = useBootstrap({ enabled: open });
  const accountQuery = useBillingAccount({ enabled: open });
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
      accountQuery.data?.billingInterval === "annual" ||
      accountQuery.data?.billingInterval === "monthly"
    ) {
      setInterval(accountQuery.data.billingInterval);
    }
  }, [open, accountQuery.data?.billingInterval]);

  const account = accountQuery.data;
  const canManage = canManageBilling(
    meQuery.data,
    bootstrapQuery.data?.workspace,
  );
  const showNonAdminNotice = !meQuery.isLoading && !canManage;

  const needsLlm = needs.includes("llm");
  const needsMachine = needs.includes("machine") || needs.length === 0;

  const title = needsLlm
    ? "Your workspace is out of credits"
    : "Cloud machines need credits or a plan";

  const subtitle = needsLlm
    ? "Add credits or upgrade your plan to keep using cloud machines and the official model gateway. Local machines, SSH devboxes, personal subscriptions, and BYOK keys cost $0."
    : "Choose a plan with included cloud machine minutes or add a credit balance to start cloud machines. Running locally on Desktop or an SSH devbox costs $0.";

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
    canManage &&
    topUpAmount !== null &&
    topUpAmount >= MIN_TOPUP_MICROS &&
    !checkoutCredits.isPending;

  const handleChoosePlan = (plan: BillingPlan) => {
    if (!canManage || checkoutPlan.isPending) return;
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
            <div className="flex items-start gap-2.5 rounded-lg border-[0.5px] border-border-2 bg-secondary/70 px-3.5 py-2.5 text-caption">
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

          {/* Quick Plan Cards */}
          <div className="flex flex-col gap-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-caption font-medium text-foreground">
                Pick a plan
              </span>
              <BillingIntervalToggle value={interval} onChange={setInterval} />
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              {quickPlans.map((plan) => {
                const isCurrent = account?.planId === plan.id;
                const isPending =
                  pendingPlanId === plan.id && checkoutPlan.isPending;
                const monthlyMicros = effectiveMonthlyPriceMicros(
                  plan,
                  interval,
                );
                return (
                  <button
                    key={plan.id}
                    type="button"
                    disabled={
                      !canManage || isCurrent || checkoutPlan.isPending
                    }
                    onClick={() => handleChoosePlan(plan)}
                    className={cn(
                      "flex min-w-0 flex-col justify-between gap-3 rounded-lg border-[0.5px] bg-card p-3 text-left transition-colors",
                      isCurrent
                        ? "border-ring bg-secondary/40"
                        : "border-border-2 hover:border-ring/60 hover:bg-secondary/50",
                      (!canManage || isCurrent) &&
                        "cursor-not-allowed opacity-70",
                      canManage && !isCurrent && "cursor-pointer",
                    )}
                  >
                    <div className="flex flex-col gap-1">
                      <div className="flex items-baseline justify-between gap-2">
                        <span className="text-label font-semibold text-foreground">
                          {plan.name}
                        </span>
                        <span className="text-caption font-medium text-foreground tabular-nums">
                          {formatMicrosShort(monthlyMicros)}/mo
                        </span>
                      </div>
                      <span className="text-micro leading-snug text-muted-foreground-2 tabular-nums">
                        {formatCount(plan.includedMachineMinutes)} machine min ·{" "}
                        {formatMicrosShort(plan.includedModelMicros)} model
                        credits · {formatCount(plan.memoryCapGb)} GB cap
                      </span>
                    </div>
                    <span className="inline-flex h-7 w-full items-center justify-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-secondary/70 text-caption font-medium text-foreground">
                      {isPending ? (
                        <>
                          <DotGridLoader size={9} />
                          <span>Switching…</span>
                        </>
                      ) : isCurrent ? (
                        "Current plan"
                      ) : (
                        `Choose ${plan.name}`
                      )}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>

          {/* Quick Credits Top-up row */}
          <form
            onSubmit={handleTopUp}
            className="flex flex-col gap-2 rounded-lg border-[0.5px] border-card-hairline bg-section/50 p-3"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-caption font-medium text-foreground">
                Or add credits
              </span>
              <span className="text-micro text-muted-foreground-2">
                Never expires · pay as you go
              </span>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <div
                role="radiogroup"
                aria-label="Quick credit amount"
                className="flex flex-1 flex-wrap items-center gap-1.5"
              >
                {[...TOPUP_PRESETS_MICROS, "other" as const].map((opt) => {
                  const active = creditChoice === opt;
                  return (
                    <button
                      key={String(opt)}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      disabled={!canManage}
                      onClick={() => setCreditChoice(opt)}
                      className={cn(
                        "h-8 min-w-[60px] flex-1 rounded-md border-[0.5px] px-2.5 text-caption font-medium tabular-nums transition-colors",
                        active
                          ? "border-ring bg-card text-foreground shadow-plate"
                          : "border-border-2 bg-card/50 text-muted-foreground-1 hover:bg-card hover:text-foreground",
                        canManage ? "cursor-pointer" : "cursor-not-allowed opacity-60",
                      )}
                    >
                      {opt === "other" ? "Custom" : formatMicrosShort(opt)}
                    </button>
                  );
                })}
              </div>

              <Button
                type="submit"
                size="sm"
                disabled={!canTopUp}
                className="shrink-0"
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
              <div className="flex items-center gap-2 pt-0.5">
                <Input
                  inputMode="decimal"
                  value={customUsd}
                  disabled={!canManage}
                  onChange={(e) => setCustomUsd(e.target.value)}
                  placeholder="Enter USD amount (min $5)"
                  aria-label="Custom USD amount"
                  className="h-8 flex-1 tabular-nums"
                />
                {customError && (
                  <span className="shrink-0 text-micro text-destructive">
                    {customError}
                  </span>
                )}
              </div>
            )}
          </form>

          {/* Escape hatches ($0 alternatives) */}
          {((needsMachine && onSwitchToLocal) || needsLlm) && (
            <div className="flex flex-col gap-2">
              {needsMachine && onSwitchToLocal && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border-[0.5px] border-border-1 bg-card px-3.5 py-2.5">
                  <div className="flex min-w-0 flex-1 items-start gap-2.5">
                    <Laptop className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="text-caption font-medium text-foreground">
                        Run locally instead
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        Use your Desktop machine or SSH devbox at $0 machine cost.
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
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border-[0.5px] border-border-1 bg-card px-3.5 py-2.5">
                  <div className="flex min-w-0 flex-1 items-start gap-2.5">
                    <KeyRound className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="text-caption font-medium text-foreground">
                        Use your own API key or Desktop Magpie
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        Bring your own API key or Desktop Magpie at $0 markup.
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
          <div className="flex items-center justify-between border-t-[0.5px] border-border-1 pt-2.5 text-micro text-muted-foreground-2">
            <span>
              {account?.stripeConfigured
                ? "Payments processed securely by Stripe."
                : "Instant workspace billing active."}
            </span>
            {nav ? (
              <AppLink
                to="/settings/billing"
                onClick={() => onOpenChange(false)}
                className="inline-flex items-center gap-1 font-medium text-foreground underline-offset-4 hover:underline"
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

// ---------------------------------------------------------------------------
// LowCreditsPill & LowCreditsBanner
// ---------------------------------------------------------------------------

interface LowCreditsState {
  visible: boolean;
  severity: "out" | "low";
  shortLabel: string;
  detailLabel: string;
  needs: FundingNeed[];
}

function resolveLowCreditsState(
  account: BillingAccount | undefined,
): LowCreditsState {
  if (!account || account.outOfCreditsPolicy === "allow_overdraft") {
    return {
      visible: false,
      severity: "low",
      shortLabel: "",
      detailLabel: "",
      needs: [],
    };
  }

  if (account.outOfCredits) {
    return {
      visible: true,
      severity: "out",
      shortLabel: "Out of credits",
      detailLabel:
        "Workspace credits are exhausted. Add credits or upgrade to keep cloud runs going.",
      needs: ["machine", "llm"],
    };
  }

  const isPaid = account.planId !== "free";
  if (isPaid && account.balanceMicros <= 0) {
    const minutesShareLeft =
      account.machineMinutesIncluded > 0
        ? Math.max(
            0,
            account.machineMinutesIncluded - account.machineMinutesUsed,
          ) / account.machineMinutesIncluded
        : 1;
    const modelShareLeft =
      account.modelMicrosIncluded > 0
        ? Math.max(0, account.modelMicrosIncluded - account.modelMicrosUsed) /
          account.modelMicrosIncluded
        : 1;
    const lowMinutes =
      account.machineMinutesIncluded > 0 && minutesShareLeft < 0.15;
    const lowModels = account.modelMicrosIncluded > 0 && modelShareLeft < 0.15;

    if (lowMinutes || lowModels) {
      const pctLeft = Math.max(
        0,
        Math.round(Math.min(minutesShareLeft, modelShareLeft) * 100),
      );
      const needs: FundingNeed[] = [];
      if (lowMinutes) needs.push("machine");
      if (lowModels) needs.push("llm");
      return {
        visible: true,
        severity: "low",
        shortLabel: `Low credits · ${pctLeft}% left`,
        detailLabel: `Less than 15% of your ${account.plan.name} plan allowance remains this period.`,
        needs,
      };
    }
  }

  return {
    visible: false,
    severity: "low",
    shortLabel: "",
    detailLabel: "",
    needs: [],
  };
}

export function LowCreditsPill({
  onClick,
  to,
  className,
}: {
  onClick?: () => void;
  to?: string;
  className?: string;
}): React.JSX.Element | null {
  const accountQuery = useBillingAccount();
  const [sheetOpen, setSheetOpen] = React.useState(false);
  const state = resolveLowCreditsState(accountQuery.data);

  if (!state.visible) return null;

  const pillClasses = cn(
    "inline-flex h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] px-2.5 text-micro font-medium tabular-nums transition-colors",
    state.severity === "out"
      ? "border-destructive/30 bg-destructive-soft/50 text-destructive hover:bg-destructive-soft/80"
      : "border-border-2 bg-secondary/80 text-foreground hover:bg-secondary",
    className,
  );

  if (to && !onClick) {
    return (
      <AppLink to={to} className={pillClasses} title={state.detailLabel}>
        <AlertTriangle className="size-3 shrink-0" />
        <span className="truncate">{state.shortLabel}</span>
      </AppLink>
    );
  }

  return (
    <>
      <button
        type="button"
        onClick={onClick ?? (() => setSheetOpen(true))}
        title={state.detailLabel}
        className={pillClasses}
      >
        <AlertTriangle className="size-3 shrink-0" />
        <span className="truncate">{state.shortLabel}</span>
      </button>
      {!onClick && (
        <FundingSheet
          open={sheetOpen}
          onOpenChange={setSheetOpen}
          needs={state.needs}
        />
      )}
    </>
  );
}

export function LowCreditsBanner({
  onClick,
  className,
}: {
  onClick?: () => void;
  className?: string;
}): React.JSX.Element | null {
  const accountQuery = useBillingAccount();
  const [sheetOpen, setSheetOpen] = React.useState(false);
  const state = resolveLowCreditsState(accountQuery.data);

  if (!state.visible) return null;

  return (
    <>
      <div
        role="status"
        className={cn(
          "flex flex-wrap items-center justify-between gap-2.5 rounded-lg border-[0.5px] px-3.5 py-2 text-caption",
          state.severity === "out"
            ? "border-destructive/30 bg-destructive-soft/35 text-foreground"
            : "border-border-2 bg-secondary/70 text-foreground",
          className,
        )}
      >
        <div className="flex min-w-0 items-center gap-2">
          <AlertTriangle
            className={cn(
              "size-3.5 shrink-0",
              state.severity === "out"
                ? "text-destructive"
                : "text-muted-foreground-1",
            )}
          />
          <span className="truncate">{state.detailLabel}</span>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            size="xs"
            variant={state.severity === "out" ? "default" : "outline"}
            onClick={onClick ?? (() => setSheetOpen(true))}
          >
            Add credits
          </Button>
          <AppLink
            to="/settings/billing"
            className="text-micro font-medium text-muted-foreground-1 underline-offset-4 hover:text-foreground hover:underline"
          >
            Billing
          </AppLink>
        </div>
      </div>
      {!onClick && (
        <FundingSheet
          open={sheetOpen}
          onOpenChange={setSheetOpen}
          needs={state.needs}
        />
      )}
    </>
  );
}
