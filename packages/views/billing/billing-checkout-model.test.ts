import { describe, expect, test } from "bun:test";
import { billingCheckoutAvailable, hasIncludedPlan, paidPlansAvailable } from "./billing-checkout-model";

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

describe("hasIncludedPlan (TON-214)", () => {
  test("only true when billing is not enforced and defaultPlan is a paid tier", () => {
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "max" })).toBe(true);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "lite" })).toBe(true);
    expect(hasIncludedPlan({ billingEnforced: true, defaultPlan: "max" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: true, defaultPlan: "" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "free" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "" })).toBe(false);
    expect(hasIncludedPlan({})).toBe(false);
    expect(hasIncludedPlan(undefined)).toBe(false);
  });
});
