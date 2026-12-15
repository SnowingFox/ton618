import { describe, expect, test } from "bun:test";
import { billingCheckoutAvailable, paidPlansAvailable } from "./billing-checkout-model";

describe("billing checkout availability (TON-106)", () => {
  test("no payment provider: nothing to buy", () => {
    expect(billingCheckoutAvailable({ checkout: "unavailable" })).toBe(false);
    expect(billingCheckoutAvailable({ checkout: "unavailable", stripeConfigured: false })).toBe(false);
    expect(paidPlansAvailable({ billingCheckout: "unavailable", stripeEnabled: false })).toBe(false);
  });

  test("Stripe and the dev-only instant mode can check out", () => {
    expect(billingCheckoutAvailable({ checkout: "stripe", stripeConfigured: true })).toBe(true);
    expect(billingCheckoutAvailable({ checkout: "instant" })).toBe(true);
    expect(paidPlansAvailable({ billingCheckout: "stripe" })).toBe(true);
    expect(paidPlansAvailable({ billingCheckout: "instant" })).toBe(true);
  });

  test("older servers without the field: only Stripe counts", () => {
    expect(billingCheckoutAvailable({})).toBe(false);
    expect(billingCheckoutAvailable({ stripeConfigured: true })).toBe(true);
    expect(paidPlansAvailable({})).toBe(false);
    expect(paidPlansAvailable({ stripeEnabled: true })).toBe(true);
  });

  test("loading: no buy buttons on the account, no flash on onboarding", () => {
    expect(billingCheckoutAvailable(undefined)).toBe(false);
    expect(paidPlansAvailable(undefined)).toBe(true);
  });
});
