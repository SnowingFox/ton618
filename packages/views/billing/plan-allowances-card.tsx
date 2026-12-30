import * as React from "react";
import { Plus } from "lucide-react";
import { useBillingMode, type BillingAccount, type BillingMode, type PlanLimits } from "@ton618/core";
import {
  NumberRoll,
  Pill as UiPill,
  Pressable,
  Skeleton,
} from "@ton618/ui";
import { formatDate, formatMicros } from "../admin/admin-format";
import { Pill } from "../admin/admin-shared";
import { UsageCard } from "../settings/usage/usage-parts";
import { everythingIncluded } from "./billing-checkout-model";
import {
  BillingSegmentedMeter,
  formatPlanPrice,
  type BillingInterval,
} from "./billing-plans-model";
import { creditsExhausted } from "./credits-model";
import { allowanceRows, type AllowanceRow } from "./plan-allowances-model";

/** As many rows as there will be, as far as it is known while they load. */
function loadingRows(mode: BillingMode | undefined, account: BillingAccount | undefined): AllowanceRow["key"][] {
  if (mode === "none") return ["machine_minutes", "model_credits"];
  return ["machine_minutes", "model_credits", "balance", "memory", "drive", ...(account?.plan.snapshotGb ? (["snapshots"] as const) : [])];
}

export function PlanAllowancesCard({
  account,
  limits,
  loading,
  limitsLoading,
  canManage,
  onAddCredits,
}: {
  account: BillingAccount | undefined;
  limits: PlanLimits | undefined;
  loading: boolean;
  limitsLoading: boolean;
  canManage: boolean;
  onAddCredits?: () => void;
}): React.JSX.Element {
  const plan = account?.plan;
  const interval: BillingInterval =
    account?.billingInterval === "annual" ? "annual" : "monthly";
  const included = everythingIncluded(account);
  const mode = useBillingMode();
  // All rows at once: the caps come with a second answer.
  const rows = account && !loading && !limitsLoading ? allowanceRows(account, limits) : undefined;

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
        {(rows ?? loadingRows(mode, account).map((key) => ({ key, share: 0 }) as Partial<AllowanceRow> & Pick<AllowanceRow, "key">)).map((row) => (
          <div
            key={row.key}
            className="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1.5 py-2.5 first:pt-0 last:pb-0"
          >
            <div className="flex min-w-0 flex-1 basis-56 flex-col gap-1.5">
              <div className="flex min-w-0 items-baseline justify-between gap-3 text-caption">
                <span className="min-w-0 truncate text-foreground">
                  {row.label ?? <Skeleton className="h-3 w-32" />}
                </span>
                <span className="shrink-0 whitespace-nowrap text-muted-foreground-2 tabular-nums">
                  {rows ? row.aside : <Skeleton className="h-3 w-24" />}
                </span>
              </div>
              {row.share !== undefined ? (
                <BillingSegmentedMeter share={row.share} />
              ) : row.hint ? (
                <span className="text-micro text-muted-foreground-3">{row.hint}</span>
              ) : null}
            </div>

            <div className="flex w-48 shrink-0 flex-col items-end gap-0.5 tabular-nums">
              <span className="flex h-5 items-center text-label font-medium text-foreground">
                {!rows ? (
                  <Skeleton className="h-4 w-20" />
                ) : row.key === "balance" && account ? (
                  <NumberRoll
                    value={account.balanceMicros}
                    format={formatMicros}
                    className="font-sans text-label font-medium text-foreground"
                  />
                ) : (
                  row.value
                )}
              </span>
              <span className="flex h-4 items-center text-micro text-muted-foreground-2">
                {!rows ? (
                  <Skeleton className="h-3 w-24" />
                ) : row.key !== "balance" ? (
                  row.note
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
        ))}
      </div>
    </UsageCard>
  );
}
