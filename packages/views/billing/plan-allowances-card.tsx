import * as React from "react";
import { Plus } from "lucide-react";
import type { BillingAccount } from "@ton618/core";
import {
  NumberRoll,
  Pill as UiPill,
  Pressable,
  Skeleton,
} from "@ton618/ui";
import {
  creditSources,
  formatCount,
  formatDate,
  formatMicros,
} from "../admin/admin-format";
import { Pill } from "../admin/admin-shared";
import { UsageCard } from "../settings/usage/usage-sections";
import { hasIncludedPlan } from "./billing-checkout-model";
import {
  BillingSegmentedMeter,
  formatPlanPrice,
  type BillingInterval,
} from "./billing-plans-model";
import { creditsExhausted } from "./credits-model";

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
            {creditsExhausted(account) && (
              <Pill tone="neutral">Credits used up</Pill>
            )}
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
          if (included && src.key === "balance" && !account?.balanceMicros) {
            return null;
          }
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
                    <Pressable
                      type="button"
                      onClick={onAddCredits}
                      className="inline-flex cursor-pointer items-center gap-1 text-foreground underline-offset-2 hover:underline focus-visible:ring-0"
                    >
                      <Plus className="size-3" />
                      <span>Add credits</span>
                    </Pressable>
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
