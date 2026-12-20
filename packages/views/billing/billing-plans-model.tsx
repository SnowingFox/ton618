import * as React from "react";
import { CreditCard } from "lucide-react";
import {
  isAdminPrincipal,
  type AuthMe,
  type BillingAccount,
  type BillingCheckoutResult,
  type BillingPlan,
  type PlatformAdapter,
  type Workspace,
} from "@ton618/core";
import {
  Pill as UiPill,
  SegmentedControl,
  SegmentedControlItem,
  cn,
  toast,
} from "@ton618/ui";
import { formatCount, formatMicrosShort } from "../admin/admin-format";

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
    return Math.round(
      (plan.monthlyPriceMicros * (100 - ANNUAL_DISCOUNT_PERCENT)) / 100,
    );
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
