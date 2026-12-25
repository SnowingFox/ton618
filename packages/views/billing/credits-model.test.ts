import { describe, expect, test } from "bun:test";
import type { BillingPlan } from "@ton618/core";
import {
  billingEnforced,
  cloudNeedsFunding,
  creditsExhausted,
  creditsNeeds,
  creditsNoticeCopy,
  hasNoOfficialModel,
  officialOffer,
  officialPausedUntil,
  refusedAtTheCap,
  usageCreditsNotice,
  withRefusal,
  type CreditsAccount,
} from "./credits-model";

const freePlan: BillingPlan = {
  id: "free",
  name: "Free",
  monthlyPriceMicros: 0,
  includedMachineMinutes: 0,
  includedModelMicros: 0,
  memoryCapGb: 0,
  maxSize: "",
  apiRpm: 30,
  sortOrder: 0,
};

/** A free workspace with zero credits: what the owner's friend had (TON-92). */
function zeroCredits(over: Partial<CreditsAccount> = {}): CreditsAccount {
  return {
    officialModels: "some",
    workspaceId: "ws",
    planId: "free",
    plan: freePlan,
    periodStart: "2026-12-01T00:00:00Z",
    periodEnd: "2027-01-01T00:00:00Z",
    machineMinutesUsed: 0,
    machineMinutesIncluded: 0,
    modelMicrosUsed: 0,
    modelMicrosIncluded: 0,
    balanceMicros: 0,
    outOfCreditsPolicy: "block",
    awakeMemoryGb: 0,
    outOfCredits: true,
    updatedAt: "2026-12-14T00:00:00Z",
    ...over,
  };
}

const subscription = { usesOfficialModel: false, runsOnCloud: false };
const official = { usesOfficialModel: true, runsOnCloud: false };
const cloud = { usesOfficialModel: false, runsOnCloud: true };

describe("credits on a local / self-hosted server", () => {
  // The server reports billingEnforced=false and outOfCredits=false there; even an old server
  // that still says outOfCredits=true without Stripe must stay quiet.
  for (const account of [
    zeroCredits({ billingEnforced: false, outOfCredits: false }),
    zeroCredits({ billingEnforced: undefined, outOfCredits: true, stripeConfigured: false }),
  ]) {
    test(`never warns (billingEnforced=${String(account.billingEnforced)})`, () => {
      expect(billingEnforced(account)).toBe(false);
      expect(creditsExhausted(account)).toBe(false);
      expect(cloudNeedsFunding(account)).toBe(false);
      for (const ctx of [subscription, official, cloud]) {
        expect(creditsNeeds(account, ctx)).toEqual([]);
      }
      expect(usageCreditsNotice(account, true)).toBeUndefined();
    });
  }
});

describe("credits on hosted ton618 with zero credits", () => {
  const hosted = zeroCredits({ billingEnforced: true, checkout: "stripe" });

  test("a subscription or own-key turn is never gated or warned about", () => {
    expect(creditsNeeds(hosted, subscription)).toEqual([]);
    expect(creditsNoticeCopy(hosted, creditsNeeds(hosted, subscription))).toBeUndefined();
  });

  test("an Official model turn gets one calm message with one action", () => {
    const needs = creditsNeeds(hosted, official);
    expect(needs).toEqual(["official"]);
    const copy = creditsNoticeCopy(hosted, needs)!;
    expect(copy.title).toBe("Official models need credits");
    expect(copy.body).toContain("own subscriptions");
    expect(copy.actionLabel).toBe("Add credits");
    expect(copy.alternative?.kind).toBe("own-model");
    expect(`${copy.title} ${copy.body}`).not.toMatch(/out of credits/i);
  });

  test("a cloud machine on the free plan asks for a plan", () => {
    const needs = creditsNeeds(hosted, cloud);
    expect(needs).toEqual(["cloud"]);
    const copy = creditsNoticeCopy(hosted, needs)!;
    expect(copy.actionLabel).toBe("Choose a plan");
    expect(copy.alternative?.kind).toBe("local");
  });

  test("free Cloud time lets a free account start, and says when it begins again", () => {
    const free = (left: number) => ({ ...hosted, cloudFree: { minutes: 1200, left, resetsAt: "2027-01-01T00:00:00Z" } });
    expect(creditsNeeds(free(1), cloud)).toEqual([]);
    expect(creditsNeeds(free(1), official)).toEqual(["official"]);
    const needs = creditsNeeds(free(0), cloud);
    expect(needs).toEqual(["cloud"]);
    const copy = creditsNoticeCopy(free(0), needs)!;
    expect(copy.title).toBe("Your free Cloud time is used up");
    expect(copy.body).toContain("Jan 1");
    expect(copy.alternative?.kind).toBe("local");
  });

  test("free Official models let a free account send, and say when they begin again", () => {
    const free = (left: number, cap?: boolean) => ({ ...hosted, modelFree: { micros: 1_000_000, left, resetsAt: "2097-01-01T00:00:00Z" }, officialPausedUntil: cap ? "2097-01-01T00:00:00Z" : undefined });
    expect(creditsNeeds(free(1), official)).toEqual([]);
    expect(usageCreditsNotice(free(1), false)).toBeUndefined();
    expect(usageCreditsNotice(free(1), true)!.body).toStartWith("Cloud pauses until");
    const mine = creditsNoticeCopy(free(0), creditsNeeds(free(0), official))!;
    expect(mine.title).toBe("Your free Official models are used up");
    expect(mine.body).toContain("Jan 1");
    const all = creditsNoticeCopy(free(500_000, true), creditsNeeds(free(500_000, true), official))!;
    expect(all.title).toBe("Free models are used up for this month");
    expect(all.alternative?.kind).toBe("own-model");
    // At the cap of the service credits don't help, so nothing offers them.
    expect(all.actionLabel).toBeUndefined();
    expect(all.body).toBe("Official models start again on Jan 1. Your own subscriptions and API keys keep working.");
    expect(creditsNoticeCopy(free(0, true), ["official", "cloud"])!.actionLabel).toBeUndefined();
    expect(usageCreditsNotice(free(500_000, true), false)).toEqual({ title: "Free models are used up for this month", body: "Official models start again on Jan 1. Your own subscriptions, API keys and devices aren't affected.", addCredits: false });
    expect(usageCreditsNotice({ ...free(500_000, true), officialRoutes: false }, false)).toBeUndefined();
    expect(creditsNeeds({ ...free(0, true), outOfCredits: false }, official)).toEqual([]);
    const again = creditsNoticeCopy(free(500_000, true), ["official"], true)!;
    expect(again.title).toBe("Official models start again on Jan 1");
    expect(`${again.title} ${again.body}`).not.toContain("used up");
  });

  test("the cap of the service counts also where nothing is free, and only until it starts again", () => {
    const paused = (until: string) => ({ ...hosted, officialPausedUntil: until });
    const now = paused("2097-01-01T00:00:00Z");
    const copy = creditsNoticeCopy(now, creditsNeeds(now, official))!;
    expect(copy.title).toBe("Free models are used up for this month");
    expect(copy.actionLabel).toBeUndefined();
    expect(officialPausedUntil(now)).toBe("2097-01-01T00:00:00Z");
    expect(officialPausedUntil({ ...now, outOfCredits: false, balanceMicros: 20_000_000 })).toBe("2097-01-01T00:00:00Z");
    // Money still helps Cloud, and an account that was read last month says nothing about this one.
    expect(usageCreditsNotice(now, true)!).toMatchObject({ addCredits: true, title: "Credits used up" });
    const old = paused("2026-01-01T00:00:00Z");
    expect(officialPausedUntil(old)).toBeUndefined();
    expect(usageCreditsNotice(old, false)!).toMatchObject({ addCredits: true, title: "Official models need credits" });
  });

  test("a refusal at the cap takes the place of an offer to pay, until the account is read again", () => {
    const now = new Date("2026-12-26T10:00:00Z");
    const refused = Date.parse("2026-12-26T09:59:00Z");
    const error = { errorCode: "free_models_used_up", modelKey: "official/zai/glm-5.4", startedAt: "2026-12-26T09:59:00Z", completedAt: "2026-12-26T09:59:00Z" };
    const cloudToo = { ...hosted, cloudFree: { minutes: 1200, left: 0, resetsAt: "2027-01-01T00:00:00Z" } };
    // Read before the refusal, or so soon after it that the clocks may differ.
    for (const readAt of [refused - 3_600_000, refused + 60_000]) {
      expect(withRefusal(hosted, readAt, error, now)?.officialPausedUntil).toBe("2027-01-01T00:00:00.000Z");
    }
    // Read well after it: the account knows better, for example when the operator has raised the cap.
    expect(withRefusal(hosted, refused + 3_600_000, error, now)).toBe(hosted);
    expect(withRefusal(hosted, refused, { ...error, errorCode: "free_models_too_little" }, now)).toBe(hosted);
    expect(withRefusal(hosted, refused, undefined, now)).toBe(hosted);
    expect(withRefusal(undefined, refused, error, now)).toBeUndefined();
    expect(withRefusal(hosted, refused, { ...error, startedAt: "2026-11-30T23:59:00Z", completedAt: "2026-11-30T23:59:00Z" }, now)).toBe(hosted);
    // Who has something left to send with isn't stopped here: the server decides.
    const free = { ...hosted, modelFree: { micros: 1_000_000, left: 1, resetsAt: "2027-01-01T00:00:00Z" } };
    expect(withRefusal(free, refused, error, now)).toBe(free);
    // Cloud can still be paid for.
    expect(cloudNeedsFunding(withRefusal(cloudToo, refused, error, now))).toBe(true);
    expect(creditsNeeds(withRefusal(cloudToo, refused, error, now), cloud)).toEqual(["cloud"]);
  });

  test("a refusal at the cap counts in its own month, in UTC", () => {
    const at = (errorCode: string, completedAt: string) => refusedAtTheCap({ errorCode, modelKey: "official/zai/glm-5.4", startedAt: completedAt, completedAt }, new Date("2026-12-31T23:30:00Z"));
    expect(at("free_models_used_up", "2026-12-01T08:00:00+08:00")).toBe(true);
    expect(at("free_models_used_up", "2026-12-01T07:00:00+08:00")).toBe(false);
    expect(at("free_models_used_up", "2025-12-31T12:00:00Z")).toBe(false);
    expect(at("free_models_too_little", "2026-12-31T12:00:00Z")).toBe(false);
    expect(refusedAtTheCap(undefined)).toBe(false);
  });

  test("Usage explains what is paused and what isn't", () => {
    const n = usageCreditsNotice(hosted, true)!;
    expect(n.body).toContain("Official models and Cloud");
    expect(n.body).toContain("aren't affected");
  });

  test("Usage never says that Cloud pauses while free Cloud time is left", () => {
    const free = (left: number, over: Partial<CreditsAccount> = {}) => ({ ...hosted, cloudFree: { minutes: 1200, left, resetsAt: "2027-01-01T00:00:00Z" }, ...over });
    const left = usageCreditsNotice(free(1163), true)!;
    expect(left.title).toBe("Official models need credits");
    expect(left.body).toBe("They pause until you add credits or your plan renews. Your free Cloud time, subscriptions, API keys and devices aren't affected.");
    expect(usageCreditsNotice(free(0), true)!.body).toContain("Official models and Cloud pause");
    // Without Official models, credits pay only for Cloud.
    expect(usageCreditsNotice(free(1163, { officialRoutes: false }), true)).toBeUndefined();
    expect(usageCreditsNotice(free(0, { officialRoutes: false }), true)!.body).toStartWith("Cloud pauses until");
  });

  test("Usage offers no credits where none can be bought", () => {
    for (const over of [{ checkout: "unavailable" as const }, { checkout: undefined, stripeConfigured: false }]) {
      const closed = { ...hosted, ...over };
      for (const n of [usageCreditsNotice(closed, false)!, usageCreditsNotice(closed, true)!]) {
        expect(n.addCredits).toBe(false);
        expect(n.body).toContain("pause for now. Credits can't be bought on this server yet.");
        expect(n.body).not.toMatch(/add credits|plan renews/);
      }
    }
    expect(usageCreditsNotice(hosted, false)!.addCredits).toBe(true);
    // Somebody with a free amount reads when it starts again, with or without a way to pay.
    const free = { ...hosted, modelFree: { micros: 1_000_000, left: 0, resetsAt: "2097-01-01T00:00:00Z" } };
    expect(usageCreditsNotice({ ...free, checkout: "unavailable" }, false)).toEqual({ title: "Your free Official models are used up", body: "They start again on Jan 1. Your own subscriptions, API keys and devices aren't affected.", addCredits: false });
    expect(usageCreditsNotice(free, false)).toMatchObject({ body: "They start again on Jan 1, or go on now with credits. Your own subscriptions, API keys and devices aren't affected.", addCredits: true });
  });

  test("somebody without an Official model reads nothing about credits for them", () => {
    const none = { ...hosted, officialModels: "none" as const };
    expect(usageCreditsNotice(none, false)).toBeUndefined();
    expect(usageCreditsNotice({ ...none, officialPausedUntil: "2097-01-01T00:00:00Z" }, false)).toBeUndefined();
    expect(usageCreditsNotice(none, true)!.body).toStartWith("Cloud pauses until");
    expect(creditsNeeds(none, official)).toEqual([]);
    expect(creditsNeeds(none, cloud)).toEqual(["cloud"]);
    const entry = (routeKind: string) => ({ routeKind }) as never;
    expect(hasNoOfficialModel([entry("byok")])).toBe(true);
    expect(hasNoOfficialModel([])).toBe(true);
    expect(hasNoOfficialModel([entry("byok"), entry("official")])).toBe(false);
    expect(hasNoOfficialModel(undefined)).toBe(false); // not known yet
  });

  test("only a known Official model that can run is worth a payment", () => {
    const until = "2097-01-01T00:00:00Z";
    expect(officialOffer(hosted)).toBe("yes");
    expect(officialOffer({ ...hosted, officialPausedUntil: until })).toBe("paused");
    expect(officialOffer({ ...hosted, outOfCredits: false, balanceMicros: 20_000_000, officialPausedUntil: until })).toBe("paused");
    expect(officialOffer({ ...hosted, officialModels: "none", officialPausedUntil: until })).toBe("none");
    expect(officialOffer({ ...hosted, officialModels: "unknown" })).toBe("unknown");
    expect(officialOffer(undefined)).toBe("unknown");
    // While it isn't known, the need stands, so nothing is sent, but nothing offers a payment for it.
    const unknown = { ...hosted, officialModels: "unknown" as const };
    expect(creditsNeeds(unknown, official)).toEqual(["official"]);
    expect(creditsNoticeCopy(unknown, ["official"])).toBeUndefined();
    expect(creditsNoticeCopy(unknown, ["official", "cloud"])!.title).toBe("Cloud needs a plan or credits");
    expect(usageCreditsNotice(unknown, false)).toBeUndefined();
    expect(usageCreditsNotice(unknown, true)!.body).toStartWith("Cloud pauses until");
  });

  test("Usage names Cloud only to people who have it", () => {
    const off = usageCreditsNotice(hosted, false)!;
    expect(off.title).toBe("Official models need credits");
    expect(off.body).toBe("They pause until you add credits or your plan renews. Your own subscriptions, API keys and devices aren't affected.");
    expect(usageCreditsNotice({ ...hosted, officialRoutes: false }, false)).toBeUndefined();
  });

  test("Usage doesn't name Cloud when the server didn't say whether it is there", () => {
    expect(usageCreditsNotice(hosted, undefined)).toEqual(usageCreditsNotice(hosted, false)!);
    expect(usageCreditsNotice({ ...hosted, officialRoutes: false }, undefined)).toBeUndefined();
  });

  test("overdraft workspaces are never out of credits", () => {
    const overdraft = zeroCredits({ billingEnforced: true, outOfCreditsPolicy: "allow_overdraft" });
    expect(creditsNeeds(overdraft, official)).toEqual([]);
    expect(creditsNeeds(overdraft, cloud)).toEqual([]);
    expect(usageCreditsNotice(overdraft, true)).toBeUndefined();
  });

  test("a paid workspace with credits left says nothing", () => {
    const paid = zeroCredits({ billingEnforced: true, planId: "lite", outOfCredits: false, balanceMicros: 5_000_000 });
    expect(creditsNeeds(paid, official)).toEqual([]);
    expect(creditsNeeds(paid, cloud)).toEqual([]);
  });
});
