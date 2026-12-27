import * as React from "react";
import type { BillingPlan } from "@ton618/core";
import { Button, DotGridLoader, Pill, Skeleton, cn } from "@ton618/ui";
import { BillingIntervalToggle } from "../billing/billing-shared";
import { StepHeader } from "./bare-route-chrome";
import { PLAN_TIERS, formatCompactCount, formatMaxSize } from "./onboarding-model";

export interface OnboardingPlanStepProps {
  loading: boolean;
  included: boolean;
  includedPlanName?: string;
  official: boolean;
  paidPlansAvailable: boolean;
  interval: "monthly" | "annual";
  onIntervalChange: (interval: "monthly" | "annual") => void;
  serverPlansById: Map<string, BillingPlan>;
  submittingPlan: string | null;
  onSelectPlan: (planId: "lite" | "pro" | "max") => void;
}

export function OnboardingPlanStep({
  loading,
  included,
  includedPlanName,
  official,
  paidPlansAvailable,
  interval,
  onIntervalChange,
  serverPlansById,
  submittingPlan,
  onSelectPlan,
}: OnboardingPlanStepProps): React.JSX.Element {
  if (loading) {
    return (
      <div className="flex flex-col gap-5" aria-hidden="true">
        <div className="flex flex-col gap-2">
          <Skeleton className="h-5 w-36 rounded-[3px]" />
          <Skeleton className="h-4 w-72 rounded-[3px]" />
        </div>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-[248px] w-full rounded-[var(--radius-card)]" />
          ))}
        </div>
      </div>
    );
  }

  if (included) {
    return (
      <StepHeader
        title={`${includedPlanName ?? "Plan"} included`}
        description="Your workspace plan is included on this server."
      />
    );
  }

  return (
    <div className="flex flex-col gap-5">
      <StepHeader
        title="Pick a plan"
        description={
          official
            ? "Machine minutes and model credits. Change or cancel anytime."
            : "Machine minutes. Change or cancel anytime."
        }
        action={<BillingIntervalToggle value={interval} onChange={onIntervalChange} />}
      />

      <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
        {PLAN_TIERS.map((tier) => {
          const serverPlan = serverPlansById.get(tier.id);
          const maxSize = formatMaxSize(serverPlan?.maxSize, tier.maxSizeFallback);
          const priceUsd = interval === "annual" ? tier.annualMonthlyUsd : tier.monthlyUsd;
          const isBusy = submittingPlan === tier.id;

          return (
            <div
              key={tier.id}
              className={cn(
                "relative flex min-w-0 flex-col justify-between gap-5 rounded-[var(--radius-card)] border-[0.5px] p-4 transition-[border-color,box-shadow]",
                tier.popular ? "border-ring/40 bg-card" : "border-border-2",
              )}
            >
              <div className="flex flex-col gap-4">
                <div className="flex h-5 items-center justify-between gap-2">
                  <span className="text-label font-semibold text-foreground">{tier.name}</span>
                  {tier.popular && <Pill tone="neutral">Recommended</Pill>}
                </div>

                <div className="flex items-baseline gap-1 tabular-nums">
                  <span className="text-display-sm font-semibold tracking-[-0.03em] text-foreground">
                    ${priceUsd}
                  </span>
                  <span className="text-caption text-muted-foreground-2">/ mo</span>
                  {interval === "annual" && (
                    <span className="ml-auto text-caption text-muted-foreground-3 line-through">
                      ${tier.monthlyUsd}
                    </span>
                  )}
                </div>

                <dl className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3.5 text-caption">
                  <PlanSpecRow
                    label="Machine minutes"
                    value={`${formatCompactCount(tier.includedMachineMinutes)} / mo`}
                  />
                  {official && (
                    <PlanSpecRow label="Model credits" value={`$${tier.includedModelUsd}`} />
                  )}
                  <PlanSpecRow label="Concurrent RAM" value={tier.concurrentRamLabel} />
                  <PlanSpecRow label="Max machine size" value={maxSize} />
                </dl>
              </div>

              <Button
                type="button"
                variant={tier.popular && paidPlansAvailable ? "default" : "outline"}
                className="w-full"
                disabled={Boolean(submittingPlan) || !paidPlansAvailable}
                onClick={() => onSelectPlan(tier.id)}
              >
                {!paidPlansAvailable ? (
                  <span>Not available yet</span>
                ) : isBusy ? (
                  <>
                    <DotGridLoader size={12} label={`Starting ${tier.name}`} />
                    <span>Starting {tier.name}…</span>
                  </>
                ) : (
                  <span>Start {tier.name}</span>
                )}
              </Button>
            </div>
          );
        })}
      </div>

      <p className="text-center text-caption text-muted-foreground-2">
        {paidPlansAvailable
          ? "Cloud runs on a plan or a credit balance. The Free plan keeps your subscriptions and keys on devices you connect."
          : "Payments aren’t set up on this server yet, so paid plans aren’t available. Continue on Free with your own subscriptions and keys."}
      </p>
    </div>
  );
}

function PlanSpecRow({ label, value }: { label: string; value: string }): React.JSX.Element {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <dt className="min-w-0 truncate text-muted-foreground-2">{label}</dt>
      <dd className="shrink-0 font-medium text-foreground tabular-nums">{value}</dd>
    </div>
  );
}
