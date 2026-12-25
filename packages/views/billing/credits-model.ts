import type { BillingAccount, ModelCatalogEntry, TurnRecord } from "@ton618/core";
import { billingCheckoutAvailable } from "./billing-checkout-model";

/**
 * Credits only matter for what ton618 bills: Official models and cloud machines (TON-92).
 * A user's own subscription or API key never needs ton618 credits, and a local or
 * self-hosted server never enforces credits at all. This module decides when a credits
 * message is worth showing, and what it says, so the UI never cries "Out of credits" at
 * someone it doesn't affect.
 */

export type CreditsNeed = "official" | "cloud";

export interface CreditsContext {
  /** The chosen model runs on ton618's Official gateway (billed). */
  usesOfficialModel: boolean;
  /** The chosen target is a ton618 cloud machine (billed). */
  runsOnCloud: boolean;
}

/** Whether the composer's model choice runs on ton618's Official gateway (billed). */
export function isOfficialSelection(
  routeId: string | undefined,
  modelKey: string | undefined,
  routeKind?: string,
): boolean {
  return routeKind === "official" || routeId === "official" || Boolean(modelKey?.startsWith("official/"));
}

/**
 * The person's own model list has no Official model: the operator has no supply for them (TON-502). The gateway can still be
 * connected, for somebody else. False while the list isn't there.
 */
export function hasNoOfficialModel(models: readonly ModelCatalogEntry[] | undefined): boolean {
  return Boolean(models) && !models!.some((m) => m.routeKind === "official");
}

/** The account for questions about paying: what the server said, plus what the app knows besides (`useCreditsAccount`). */
export type CreditsAccount = BillingAccount & {
  /** Whether the person's own model list has Official models. "unknown" while it isn't there, also after it failed to load. */
  officialModels: "some" | "none" | "unknown";
};

/**
 * What a payment for Official models brings this person right now (TON-502). Only "yes" may offer one. Everything that offers
 * or submits a payment asks this again when the account or the model list changes, also while it is open.
 */
export type OfficialOffer = "yes" | "paused" | "none" | "unknown";

export function officialOffer(account: CreditsAccount | undefined): OfficialOffer {
  if (!account) return "unknown";
  if (account.officialModels === "none") return "none";
  if (officialPausedUntil(account)) return "paused";
  return account.officialModels === "some" ? "yes" : "unknown";
}

/** Whether this server charges credits at all. Older servers omit the flag: infer it. */
export function billingEnforced(account: BillingAccount | undefined): boolean {
  if (!account) return false;
  if (typeof account.billingEnforced === "boolean") return account.billingEnforced;
  // Older servers: Stripe means hosted ton618; otherwise assume self-hosted (no warnings).
  return Boolean(account.stripeConfigured);
}

/** True when the workspace genuinely can't pay for billed work on a hosted server. */
export function creditsExhausted(account: BillingAccount | undefined): boolean {
  if (!account || !billingEnforced(account)) return false;
  if (account.outOfCreditsPolicy === "allow_overdraft") return false;
  return account.outOfCredits;
}

/**
 * Until when no Official model runs, also not with credits: the calls of all people have cost what the service allows in a
 * month (TON-490). An account that was read before that moment says nothing after it.
 */
export function officialPausedUntil(account: BillingAccount | undefined): string | undefined {
  const until = account?.officialPausedUntil;
  return until && Date.parse(until) > Date.now() ? until : undefined;
}

/** What the caller can still spend of their free Official models, in micro-USD. */
export function freeModelsLeft(account: BillingAccount | undefined): number {
  return account?.modelFree && !officialPausedUntil(account) ? account.modelFree.left : 0;
}

/** The thread's last turn, when it failed. */
export type LastTurnError = Pick<TurnRecord, "errorCode" | "modelKey" | "startedAt" | "completedAt">;

/** The last turn was refused at the cap of the month that still runs. In a new month that says nothing any more. */
export function refusedAtTheCap(error: LastTurnError | undefined, now = new Date()): boolean {
  if (error?.errorCode !== "free_models_used_up") return false;
  const at = new Date(error.completedAt ?? error.startedAt);
  return at.getUTCFullYear() === now.getUTCFullYear() && at.getUTCMonth() === now.getUTCMonth();
}

/** An account that was read this long after a refusal knows better than the refusal. Wide enough for clocks that differ. */
const REFUSAL_COUNTS_MS = 5 * 60_000;

/**
 * The account, read at readAt, with what a refusal at the cap adds: Official is paused until the month ends. The refusal can
 * be here before the account is read again, and until then the account would offer a payment that doesn't help. It only takes
 * the place of such an offer: whoever can send by the account still can, and the server decides, because the operator may
 * have raised the cap.
 */
export function withRefusal<A extends BillingAccount>(account: A | undefined, readAt: number, error: LastTurnError | undefined, now = new Date()): A | undefined {
  if (!account || !error || !refusedAtTheCap(error, now) || officialPausedUntil(account) || freeModelsLeft(account) > 0) return account;
  if (readAt > Date.parse(error.completedAt ?? error.startedAt) + REFUSAL_COUNTS_MS) return account;
  return { ...account, officialPausedUntil: new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + 1, 1)).toISOString() };
}

const FREE_MODELS_USED_UP = "Free models are used up for this month";

/** The month begins at the same time for everybody: UTC, like on the server. */
const freeAgain = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

/** True when Cloud can't start: no free time left, and no plan and no balance, or out of credits. */
export function cloudNeedsFunding(account: BillingAccount | undefined): boolean {
  if (!account || !billingEnforced(account)) return false;
  if (account.outOfCreditsPolicy === "allow_overdraft") return false;
  if ((account.cloudFree?.left ?? 0) > 0) return false;
  return (account.planId === "free" && account.balanceMicros <= 0) || account.outOfCredits;
}

/** Which billed things the current choice needs and can't get. Empty = nothing to say. */
export function creditsNeeds(
  account: CreditsAccount | undefined,
  ctx: CreditsContext,
): CreditsNeed[] {
  const needs: CreditsNeed[] = [];
  // Without an Official model for them the thread says so, and names the way out: another model.
  if (ctx.usesOfficialModel && officialOffer(account) !== "none" && creditsExhausted(account) && freeModelsLeft(account) <= 0) needs.push("official");
  if (ctx.runsOnCloud && cloudNeedsFunding(account)) needs.push("cloud");
  return needs;
}

export interface CreditsNoticeCopy {
  title: string;
  body: string;
  /** The one action: add credits (or pick a plan when there is none). Undefined when money doesn't help. */
  actionLabel?: string;
  /** A quiet alternative that avoids credits entirely. */
  alternative?: { kind: "own-model" | "local"; label: string };
}

/** Calm, specific copy for the composer notice. Undefined when there's nothing to say. */
export function creditsNoticeCopy(
  account: CreditsAccount | undefined,
  needs: readonly CreditsNeed[],
  /** The last turn's notice, right above, says already that the free models are used up. */
  saidAbove = false,
): CreditsNoticeCopy | undefined {
  const official = needs.includes("official") && officialOffer(account) !== "unknown";
  const cloud = needs.includes("cloud");
  if (!official && !cloud) return undefined;
  const noPlan = account?.planId === "free" && (account?.balanceMicros ?? 0) <= 0;
  const actionLabel = cloud && noPlan && !official ? "Choose a plan" : "Add credits";

  const paused = officialPausedUntil(account);
  if (official && paused) {
    const again = freeAgain(paused);
    return {
      title: saidAbove ? `Official models start again on ${again}` : FREE_MODELS_USED_UP,
      body: `${saidAbove ? "" : `Official models start again on ${again}. `}Your own subscriptions and API keys keep working.`,
      alternative: { kind: "own-model", label: "Pick another model" },
    };
  }
  if (official && cloud) {
    return {
      title: "Official models and Cloud need credits",
      body: "Your workspace has used its credits. Add credits to send this, or switch to your own model and machine.",
      actionLabel,
      alternative: { kind: "own-model", label: "Use your own subscription" },
    };
  }
  if (official && account?.modelFree) {
    return {
      title: "Your free Official models are used up",
      body: `They start again on ${freeAgain(account.modelFree.resetsAt)}. Your own subscriptions and API keys keep working.`,
      actionLabel,
      alternative: { kind: "own-model", label: "Use your own subscription" },
    };
  }
  if (official) {
    return {
      title: "Official models need credits",
      body: "Your workspace has used its credits. Your own subscriptions and API keys keep working.",
      actionLabel,
      alternative: { kind: "own-model", label: "Use your own subscription" },
    };
  }
  if (account?.cloudFree) {
    const again = freeAgain(account.cloudFree.resetsAt);
    return {
      title: "Your free Cloud time is used up",
      body: `It starts again on ${again}. Your own devices are free.`,
      actionLabel,
      alternative: { kind: "local", label: "Run on your device" },
    };
  }
  return {
    title: noPlan ? "Cloud needs a plan or credits" : "Cloud needs credits",
    body: noPlan
      ? "Pick a plan or add credits to run in the cloud. Your own devices are free."
      : "Your workspace has used its credits. Your own devices are free.",
    actionLabel,
    alternative: { kind: "local", label: "Run on your device" },
  };
}

/** The Usage page line: only on hosted servers, only when something is actually blocked. */
export function usageCreditsNotice(
  account: CreditsAccount | undefined,
  /** Cloud is offered to this person. Undefined when the server didn't say: then the line doesn't name Cloud. */
  cloudOn: boolean | undefined,
): { title: string; body: string; /** Whether money helps. */ addCredits: boolean } | undefined {
  if (!creditsExhausted(account)) return undefined;
  const offer = account?.officialRoutes === false ? "none" : officialOffer(account);
  const paused = offer === "paused" ? officialPausedUntil(account) : undefined;
  const official = offer === "yes" && freeModelsLeft(account) <= 0;
  // Where nothing can be bought, neither the text nor a link says "add credits" (TON-502).
  const addCredits = billingCheckoutAvailable(account);
  const until = addCredits ? "until you add credits or your plan renews" : "for now. Credits can't be bought on this server yet";
  if (paused && (!cloudOn || !cloudNeedsFunding(account))) {
    return {
      title: FREE_MODELS_USED_UP,
      body: `Official models start again on ${freeAgain(paused)}. Your ${cloudOn ? "free Cloud time," : "own"} subscriptions, API keys and devices aren't affected.`,
      addCredits: false,
    };
  }
  if (!cloudOn || !cloudNeedsFunding(account)) {
    // No Cloud here, or free Cloud time is left: credits stop only Official models.
    if (official && account?.modelFree) {
      return {
        title: "Your free Official models are used up",
        body: `They start again on ${freeAgain(account.modelFree.resetsAt)}${addCredits ? ", or go on now with credits" : ""}. Your ${cloudOn ? "free Cloud time," : "own"} subscriptions, API keys and devices aren't affected.`,
        addCredits,
      };
    }
    return official
      ? {
          title: "Official models need credits",
          body: `They pause ${until}. Your ${cloudOn ? "free Cloud time," : "own"} subscriptions, API keys and devices aren't affected.`,
          addCredits,
        }
      : undefined;
  }
  return {
    title: "Credits used up",
    body: `${official ? "Official models and Cloud pause" : "Cloud pauses"} ${until}. Your own subscriptions, API keys and devices aren't affected.`,
    addCredits,
  };
}
