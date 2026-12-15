import type { AuthProviders, BillingAccount } from "@ton618/core";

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
