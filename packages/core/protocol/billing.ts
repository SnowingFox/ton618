/** Billing (Capy-aligned) — mirrors server/internal/billing + api handlers_billing.go. Money is integer micro-USD. */

export interface BillingPlan {
  id: "free" | "lite" | "pro" | "max" | "enterprise";
  name: string;
  monthlyPriceMicros: number;
  includedMachineMinutes: number;
  includedModelMicros: number;
  memoryCapGb: number;
  maxSize: string;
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
  balanceMicros: number;
  outOfCreditsPolicy: "block" | "allow_overdraft";
  billingInterval?: "monthly" | "annual";
  stripeConfigured?: boolean;
  hasStripeCustomer?: boolean;
  /** Awake machine memory right now vs plan cap. */
  awakeMemoryGb: number;
  /** True when included allowances and balance are exhausted. */
  outOfCredits: boolean;
  updatedAt: string;
}

export type LedgerEntryType =
  | "machine_time"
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
  source: "included_minutes" | "included_model" | "balance" | "external" | "";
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

export interface TopUpInput {
  amountMicros: number;
  note?: string;
}

export interface ChangePlanInput {
  planId: BillingPlan["id"];
}

export interface BillingPolicyInput {
  outOfCreditsPolicy?: "block" | "allow_overdraft";
  creditsFallback?: "ask_before_credits" | "auto_credits" | "block";
}

export interface BillingCheckoutResult {
  mode: "stripe" | "instant";
  checkoutUrl?: string;
  account?: BillingAccount;
}
