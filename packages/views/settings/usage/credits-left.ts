import type { BillingAccount, UsageSummary } from "@ton618/core";
import { officialPausedUntil } from "../../billing/credits-model";
import { formatAllowance } from "./usage-summary-model";

export const monthDay = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

/** At or below this share something says that little is left. */
export const LITTLE_LEFT = 0.1;

export interface CreditsLeft {
  label: "Credits left" | "Free models left";
  value: string;
  low: boolean;
  lines: (readonly [string, string])[];
}

/** What is left for Official models. Null where there are none, or nothing is charged and nobody has credits. */
export function creditsLeft(account: BillingAccount | undefined, summary: UsageSummary | undefined): CreditsLeft | null {
  if (account?.officialRoutes === false) return null;
  const card = summary?.allowances.find((a) => a.key === "credits");
  const free = account?.modelFree, paused = officialPausedUntil(account);
  const money = (micros: number) => formatAllowance(micros, "micros");
  const freeLeft = paused ? 0 : (free?.left ?? 0);
  const freeLine = free && (["Free models", `${money(freeLeft)} of ${money(free.micros)}, again ${monthDay(paused ?? free.resetsAt)}`] as const);
  const pausedLine = paused && (["Official models start again", monthDay(paused)] as const);
  if (!card || card.total <= 0) {
    if (free) return { label: "Free models left", value: money(freeLeft), low: freeLeft <= free.micros * LITTLE_LEFT, lines: [freeLine, pausedLine].filter((l) => !!l) };
    if (!card || account?.billingEnforced === false) return null;
    return { label: "Credits left", value: money(0), low: false, lines: pausedLine ? [pausedLine] : [["Your plan", "No credits"]] };
  }
  const balance = card.balanceMicros ?? 0, included = card.total - balance;
  const plan = included > 0 && (["Plan", `${money(card.includedRemaining ?? card.remaining - balance)} of ${money(included)}, again ${monthDay(card.resetsAt)}`] as const);
  return {
    label: "Credits left",
    value: money(card.remaining),
    low: card.fractionLeft <= LITTLE_LEFT,
    lines: [plan, balance > 0 && (["Balance", money(balance)] as const), freeLine, pausedLine].filter((l) => !!l),
  };
}
