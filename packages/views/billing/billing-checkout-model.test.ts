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
  test("only true when billing is not enforced, checkout is unavailable, defaultPlan is paid, and workspace is not Free", () => {
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "max", planId: "max", checkout: "unavailable" })).toBe(true);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "lite", planId: "lite", checkout: "unavailable" })).toBe(true);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "max", planId: "free", checkout: "unavailable" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "lite", planId: "lite", checkout: "instant" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "max", planId: "max", stripeConfigured: true })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: true, defaultPlan: "max", planId: "max" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: true, defaultPlan: "", planId: "free" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "free", planId: "free" })).toBe(false);
    expect(hasIncludedPlan({ billingEnforced: false, defaultPlan: "", planId: "free" })).toBe(false);
    expect(hasIncludedPlan({ planId: "free" })).toBe(false);
    expect(hasIncludedPlan(undefined)).toBe(false);
  });
});
