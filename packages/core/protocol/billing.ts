/** Billing — mirrors server/internal/billing + api handlers_billing.go. Money is integer micro-USD. */

export interface BillingPlan {
  id: "free" | "lite" | "pro" | "max" | "enterprise";
  name: string;
  monthlyPriceMicros: number;
  includedMachineMinutes: number;
  includedModelMicros: number;
  /** Memory of all sandboxes that run at once. */
  memoryCapGb: number;
  /** Largest machine size (id of the machine ladder). Sandboxes: maxVcpu and maxMemoryGb. */
  maxSize: string;
  /** The largest sandbox. 0: any. */
  maxVcpu: number;
  maxMemoryGb: number;
  /** Included storage. 0: none for snapshots, no limit on Enterprise. */
  driveGb: number;
  snapshotGb: number;
  apiRpm: number;
  sortOrder: number;
}

export interface BillingAccount {
  workspaceId: string;
  planId: BillingPlan["id"];
  plan: BillingPlan;
  periodStart: string;
  periodEnd: string;
  machineMinutesUsed: number;
  machineMinutesIncluded: number;
  modelMicrosUsed: number;
  modelMicrosIncluded: number;
  /** What was paid in and is left, for models and machines alike. A turn that ran when it ended can leave it slightly below zero. */
  balanceMicros: number;
  billingInterval?: "monthly" | "annual";
  stripeConfigured?: boolean;
  hasStripeCustomer?: boolean;
  /**
   * How self-serve checkout works on this server: "stripe" (Stripe Checkout), "instant"
   * (loopback dev server with TON618_BILLING_INSTANT_TOPUP; grants without payment) or
   * "unavailable" (no payment provider: checkout returns 503 billing_unavailable).
   */
  checkout?: BillingCheckoutMode;
  /** The caller is the server operator (may grant credits and plans by hand). */
  operator?: boolean;
  /** Awake machine memory right now vs plan cap. */
  awakeMemoryGb: number;
  /**
   * Whether this server charges credits (hosted ton618). False on a local or self-hosted
   * server: nothing is gated and `outOfCredits` is always false. Older servers omit it.
   */
  billingEnforced?: boolean;
  /** Server default for untouched workspaces. Empty when new workspaces start on Free. */
  defaultPlan?: string;
  /** Older servers always offered Official routes. */
  officialRoutes?: boolean;
  /**
   * True when billing is enforced and included allowances and balance are used up. Only Official models and cloud machines are affected; a user's own
   * subscription or key never is.
   */
  outOfCredits: boolean;
  /** The caller's own free Cloud time this month, over all their workspaces, in minutes of 1 vCPU / 4 GiB. */
  cloudFree?: { minutes: number; left: number; resetsAt: string };
  /** The caller's own free Official models this month, over all their workspaces, in micro-USD. They pay before credits. */
  modelFree?: { micros: number; left: number; resetsAt: string };
  /** The cap of the service is reached: no Official model runs until then, also not with credits (TON-490). */
  officialPausedUntil?: string;
  /** What all calls of Official models cost this month, against the cap of the service (operator only). */
  modelFreeService?: { capMicros: number; usedMicros: number; heldMicros: number; resetsAt: string };
  updatedAt: string;
}

export type LedgerEntryType =
  | "machine_time"
  | "sandbox_time"
  | "model_usage"
  | "topup"
  | "plan_change"
  | "plan_grant"
  | "adjustment"
  | "period_reset";

export interface LedgerEntry {
  id: number;
  workspaceId: string;
  entryType: LedgerEntryType;
  source: "included_minutes" | "included_model" | "balance" | "external" | "free" | "unbilled" | "";
  amountMicros: number;
  machineMinutes: number;
  quantity?: Record<string, unknown>;
  machineId?: string;
  threadId?: string;
  turnId?: string;
  userId?: string;
  apiKeyId?: string;
  modelKey?: string;
  description?: string;
  createdAt: string;
}

export interface BillingUsageBucket {
  /** day (YYYY-MM-DD) or key (model/machine/thread) depending on groupBy. */
  key: string;
  label?: string;
  machineMinutes: number;
  awakeSeconds?: number;
  machineMicros: number;
  modelMicros: number;
  inputTokens: number;
  outputTokens: number;
  byokTokens: number;
}

export interface BillingUsageReport {
  from: string;
  to: string;
  groupBy: "day" | "model" | "machine" | "thread" | "member";
  totals: BillingUsageBucket;
  buckets: BillingUsageBucket[];
}

/** GET /api/usage/summary: what's left this period, plus spend and tokens over a range. */
export type UsageSummarySource = "all" | "ton618" | "own";
export type UsageSummaryBucket = "hour" | "day";

export interface UsageSummaryMetrics {
  /** Drawn from workspace credits (included model credits + balance), micro-USD. */
  billedMicros: number;
  /** Own plans and keys priced at catalog list price (not billed), micro-USD. */
  estApiMicros: number;
  tokens: number;
}

export interface UsageSummaryTotals extends UsageSummaryMetrics {
  modelBilledMicros: number;
  machineBilledMicros: number;
  promptTokens: number;
  cacheReadTokens: number;
  /** cacheReadTokens / promptTokens, 0..1. */
  cacheReadShare: number;
  /** Own-plan tokens on models no catalog prices (left out of estApiMicros). */
  unpricedTokens: number;
  unpricedModels: string[];
}

export interface UsageSummaryBucketPoint extends UsageSummaryMetrics {
  /** Bucket start (RFC3339, UTC); buckets are local hours or days in `timeZone`. */
  start: string;
}

export interface UsageSummarySeries {
  key: string;
  label: string;
  totals: UsageSummaryMetrics;
  /** Per-bucket values aligned with UsageSummary.buckets. */
  billed: number[];
  estApi: number[];
  tokens: number[];
}

export interface UsageAllowanceCard {
  key: "credits" | "machine_minutes";
  unit: "micros" | "minutes";
  label: string;
  remaining: number;
  /** 0 when the plan includes none. */
  total: number;
  fractionLeft: number;
  resetsAt: string;
  runsOutFirst: boolean;
  includedRemaining?: number;
  balanceMicros?: number;
}

export interface UsageSummary {
  from: string;
  to: string;
  bucket: UsageSummaryBucket;
  source: UsageSummarySource;
  timeZone: string;
  planId: string;
  planName: string;
  period: { start: string; end: string; daysLeft: number };
  allowances: UsageAllowanceCard[];
  totals: UsageSummaryTotals;
  buckets: UsageSummaryBucketPoint[];
  splits: {
    model: UsageSummarySeries[];
    member: UsageSummarySeries[];
    private: UsageSummarySeries[];
  };
  /** Cloud sandbox time over the range (TON-203); absent when Cloud is off here. */
  cloud?: import("./cloud").CloudUsage;
  /** Cloud time of the billing period, whatever range was asked for. */
  cloudPeriod?: import("./cloud").CloudPeriodUsage;
}

/** POST /api/admin/billing/topup (server operator only): a manual grant, no payment. */
export interface TopUpInput {
  amountMicros: number;
  note?: string;
  /** Another workspace to credit (support); default the caller's. */
  workspaceId?: string;
}

/** POST /api/admin/billing/plan (server operator only): a manual plan change, no payment. */
export interface ChangePlanInput {
  planId: BillingPlan["id"];
  workspaceId?: string;
}

export type BillingCheckoutMode = "stripe" | "instant" | "unavailable";

export interface BillingCheckoutResult {
  mode: "stripe" | "instant";
  checkoutUrl?: string;
  account?: BillingAccount;
}
