import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type AuthMe,
  type BillingAccount,
  type BillingPlan,
  type BootstrapResponse,
  type CloudUsage,
  type PlatformAdapter,
  type UsageSummary,
} from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { BillingSettings } from "../settings/billing-settings";
import { cloudTimeLeft } from "../settings/usage/cloud-time-left";
import { creditsLeft } from "../settings/usage/credits-left";
import { SpendSection } from "../settings/usage/spend-section";
import { rangeBounds } from "../settings/usage/usage-range-control";
import { localTimeZone } from "../settings/usage/usage-summary-model";
import { FALLBACK_PLANS } from "./billing-shared";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const NAV: NavigationAdapter = {
  pathname: "/settings/billing",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

const PLANS: BillingPlan[] = [...FALLBACK_PLANS];
const FREE_PLAN = PLANS.find((p) => p.id === "free")!;
const MAX_PLAN = PLANS.find((p) => p.id === "max")!;

function makeAccount(over: Partial<BillingAccount> = {}): BillingAccount {
  return {
    workspaceId: "ws_1",
    planId: "free",
    plan: FREE_PLAN,
    periodStart: "2026-12-01T00:00:00Z",
    periodEnd: "2027-01-01T00:00:00Z",
    machineMinutesUsed: 0,
    machineMinutesIncluded: 0,
    modelMicrosUsed: 0,
    modelMicrosIncluded: 0,
    balanceMicros: 0,
    outOfCreditsPolicy: "block",
    billingInterval: "monthly",
    checkout: "unavailable",
    awakeMemoryGb: 0,
    billingEnforced: true,
    defaultPlan: "",
    officialRoutes: true,
    outOfCredits: true,
    updatedAt: "2026-12-19T00:00:00Z",
    ...over,
  };
}

function makeSummary(account: BillingAccount, runsOutFirst = false): UsageSummary {
  return {
    from: "2026-12-01T00:00:00Z",
    to: "2026-12-19T00:00:00Z",
    bucket: "day",
    source: "all",
    timeZone: "UTC",
    planId: account.planId,
    planName: account.plan.name,
    period: { start: account.periodStart, end: account.periodEnd, daysLeft: 13 },
    allowances: [
      {
        key: "credits",
        unit: "micros",
        label: "Workspace credits",
        remaining: Math.max(0, account.modelMicrosIncluded - account.modelMicrosUsed) + account.balanceMicros,
        total: account.modelMicrosIncluded + account.balanceMicros,
        fractionLeft: account.modelMicrosIncluded > 0 ? 1 : 0,
        resetsAt: account.periodEnd,
        runsOutFirst: false,
        includedRemaining: account.modelMicrosIncluded,
        balanceMicros: account.balanceMicros,
      },
      {
        key: "machine_minutes",
        unit: "minutes",
        label: "Machine minutes",
        remaining: Math.max(0, account.machineMinutesIncluded - account.machineMinutesUsed),
        total: account.machineMinutesIncluded,
        fractionLeft: account.machineMinutesIncluded > 0 ? 0.99 : 0,
        resetsAt: account.periodEnd,
        runsOutFirst,
      },
    ],
    totals: {
      billedMicros: 0,
      estApiMicros: 0,
      tokens: 0,
      modelBilledMicros: 0,
      machineBilledMicros: 0,
      promptTokens: 0,
      cacheReadTokens: 0,
      cacheReadShare: 0,
      unpricedTokens: 0,
      unpricedModels: [],
    },
    buckets: [],
    splits: { model: [], member: [], private: [] },
  };
}

function seedClient(account: BillingAccount, runsOutFirst = false) {
  const qc = createDefaultQueryClient();
  const me: AuthMe = {
    signedIn: true,
    kind: "user",
    userId: "u_admin",
    workspaceId: "ws_1",
    role: "owner",
  };
  const bootstrap: BootstrapResponse = {
    workspace: { id: "ws_1", slug: "ws", name: "Workspace", kind: "personal", role: "owner" },
  } as BootstrapResponse;
  qc.setQueryData(queryKeys.auth.me(), me);
  qc.setQueryData(queryKeys.bootstrap(), bootstrap);
  qc.setQueryData(queryKeys.billing.plans(), PLANS);
  qc.setQueryData(queryKeys.billing.account(), account);
  qc.setQueryData(queryKeys.billing.ledger(50), { pages: [[]], pageParams: [undefined] });
  qc.setQueryData(
    queryKeys.billing.summary({ ...rangeBounds({ range: "30d" }), source: "all", tz: localTimeZone() }),
    makeSummary(account, runsOutFirst),
  );
  return qc;
}

function renderWithClient(qc: ReturnType<typeof createDefaultQueryClient>, node: React.ReactElement): string {
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={NAV}>{node}</NavigationProvider>
    </CoreProvider>,
  );
}

describe("Billing and Usage modes (TON-214)", () => {
  test("public prod defaults keep prices, Official credits, checkout notice and the wording for Cloud time", () => {
    const account = makeAccount();
    const qc = seedClient(account);

    const billingHtml = renderWithClient(qc, <BillingSettings />);
    expect(billingHtml).toContain("Payments aren’t set up yet");
    expect(billingHtml).toContain("Paid plans open once payments are set up on this server.");
    expect(billingHtml).toContain("Included machine minutes");
    expect(billingHtml).toContain("Included model credits");
    expect(billingHtml).toContain("Model credits");
    expect(billingHtml).toContain(">$0</span><span class=\"text-caption text-muted-foreground-2\">/ mo</span>");
    expect(billingHtml).not.toContain(">$0.00</span><span class=\"text-caption text-muted-foreground-2\">/ mo</span>");
    expect(billingHtml).toContain("$20");
    expect(billingHtml).toContain("$100");
    expect(billingHtml).toContain("$200");
    expect(billingHtml).toContain("Current plan");
    expect(billingHtml).toContain("Out-of-credits &amp; fallback policy");
    expect(billingHtml.toLowerCase()).not.toContain("cloud hours");

    expect(renderWithClient(qc, <SpendSection range={{ range: "30d" }} />)).toContain("Paid from your workspace credits");
    expect(creditsLeft(account, makeSummary(account))).toMatchObject({ label: "Credits left", value: "$0" });
    expect(cloudTimeLeft(makeSummary(account), undefined).lines).toEqual([["Your plan", "No Cloud time"]]);
  });

  test("included Max plan with Official off hides sales copy, prices, downgrade buttons and Official credits", () => {
    const account = makeAccount({
      planId: "max",
      plan: MAX_PLAN,
      machineMinutesIncluded: 300_000,
      modelMicrosIncluded: 200_000_000,
      billingEnforced: false,
      defaultPlan: "max",
      officialRoutes: false,
      outOfCredits: false,
    });
    const qc = seedClient(account, true);

    const billingHtml = renderWithClient(qc, <BillingSettings />);
    expect(billingHtml).toContain("Included machine minutes");
    expect(billingHtml).toContain("Machine minutes");
    expect(billingHtml).toContain("Included");
    expect(billingHtml).not.toContain("Payments aren");
    expect(billingHtml).not.toContain("Paid plans open once payments are set up");
    expect(billingHtml).not.toContain("Included model credits");
    expect(billingHtml).not.toContain("Model credits");
    expect(billingHtml).not.toContain("official model credits");
    expect(billingHtml).not.toContain("Switch to Free");
    expect(billingHtml).not.toContain("Current plan");
    expect(billingHtml).not.toContain("$200");
    expect(billingHtml).not.toContain("$20");
    expect(billingHtml).not.toContain("Out-of-credits &amp; fallback policy");
    expect(billingHtml.toLowerCase()).not.toContain("cloud hours");

    const spendHtml = renderWithClient(qc, <SpendSection range={{ range: "30d" }} />);
    expect(spendHtml).toContain("Cloud charges");
    expect(spendHtml.toLowerCase()).not.toContain("workspace credits");
    expect(creditsLeft(account, makeSummary(account, true))).toBeNull();
    expect(cloudTimeLeft(makeSummary(account, true), undefined).value).toBe("300,000 min");
  });

  test("local-mode included Lite plan marks only Free and Lite as Included, not Pro or Max", () => {
    const litePlan = PLANS.find((p) => p.id === "lite")!;
    const account = makeAccount({
      planId: "lite",
      plan: litePlan,
      machineMinutesIncluded: 30_000,
      modelMicrosIncluded: 20_000_000,
      billingEnforced: false,
      defaultPlan: "lite",
      officialRoutes: true,
      outOfCredits: false,
    });
    const qc = seedClient(account);
    const billingHtml = renderWithClient(qc, <BillingSettings />);
    expect(billingHtml).toContain("Included");
    expect(billingHtml).toContain("$100");
    expect(billingHtml).toContain("$200");
    expect(billingHtml).not.toContain("Switch to Free");
  });
});
