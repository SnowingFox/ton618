import type { AuthProviders, BillingAccount } from "@ton618/core";

/**
 * A non-Free default is bundled only on servers that turn off credit enforcement and have no
 * active self-serve checkout, and only while the workspace is not explicitly downgraded to Free.
 */
export function hasIncludedPlan(
  account:
    | Pick<BillingAccount, "defaultPlan" | "billingEnforced" | "planId" | "checkout" | "stripeConfigured">
    | undefined,
): boolean {
  if (!account || account.billingEnforced !== false) return false;
  if (billingCheckoutAvailable(account)) return false;
  if (!account.defaultPlan || account.defaultPlan === "free") return false;
  if (account.planId === "free") return false;
  return true;
}

/**
 * No limit holds on this server and nothing can be bought (TON-633): Billing shows every plan as included, without prices and
 * without a word about payments, also where nobody has a default plan.
 */
export function everythingIncluded(
  account: Pick<BillingAccount, "billingEnforced" | "checkout" | "stripeConfigured"> | undefined,
): boolean {
  return account?.billingEnforced === false && !billingCheckoutAvailable(account);
}

/**
 * Whether self-serve checkout can take a payment on this server (TON-106). Servers without a
 * payment provider report "unavailable": checkout is 503 and nothing is granted, so the UI
 * shows a calm notice instead of buy buttons. Older servers that don't send the field fall
 * back to `stripeConfigured` (no Stripe, no checkout). Unknown while loading: false.
 */
export function billingCheckoutAvailable(
  account: Pick<BillingAccount, "checkout" | "stripeConfigured"> | undefined,
): boolean {
  if (!account) return false;
  if (account.checkout) return account.checkout !== "unavailable";
  return Boolean(account.stripeConfigured);
}

/**
 * The same answer from GET /api/auth/providers (onboarding has no billing account yet).
 * Optimistic while loading so the plan step doesn't flash a disabled state.
 */
export function paidPlansAvailable(
  providers: Pick<AuthProviders, "billingCheckout" | "stripeEnabled"> | undefined,
): boolean {
  if (!providers) return true;
  if (providers.billingCheckout) return providers.billingCheckout !== "unavailable";
  return Boolean(providers.stripeEnabled);
}
