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
import { CloudTimeLeft, UsageSummarySections } from "../settings/usage/usage-summary-sections";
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

function seedClient(account: BillingAccount, runsOutFirst = false, billing: BootstrapResponse["billing"] = "limits") {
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
    billing,
  } as BootstrapResponse;
  qc.setQueryData(queryKeys.auth.me(), me);
  qc.setQueryData(queryKeys.bootstrap(), bootstrap);
  qc.setQueryData(queryKeys.billing.plans(), PLANS);
  qc.setQueryData(queryKeys.billing.account(), account);
  qc.setQueryData(queryKeys.billing.ledger(50), { pages: [[]], pageParams: [undefined] });
  qc.setQueryData(
    queryKeys.billing.summary({ source: "all", tz: localTimeZone() }),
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
  test("a server without limits that takes payments keeps its prices and buttons", () => {
    const account = makeAccount({ billingEnforced: false, outOfCredits: false, checkout: "stripe", stripeConfigured: true });
    const qc = seedClient(account, false, "use");
    qc.setQueryData(queryKeys.billing.limits(), {
      enforced: false, planId: "free", memoryMb: { used: 0, limit: 0 }, largestSize: { vcpu: 0, memoryGb: 0 },
      driveBytes: { used: 0, limit: 0 }, snapshotBytes: { used: 0, limit: 0 }, waiting: 0, automationMinutes: 5,
    });
    const text = renderWithClient(qc, <BillingSettings />).replace(/<[^>]+>/g, " ");
    for (const there of ["No limits on this server.", "$20", "Upgrade to Lite", "Add credits", "Purchased balance", "Save 20%"]) expect(text).toContain(there);
  });

  test("public prod defaults keep prices, Official credits, checkout notice and the wording for Cloud time", () => {
    const account = makeAccount();
    const qc = seedClient(account);
    qc.setQueryData(queryKeys.billing.limits(), {
      enforced: true, planId: "free", memoryMb: { used: 0, limit: 8192 }, largestSize: { vcpu: 2, memoryGb: 8 },
      driveBytes: { used: 0, limit: 2 * 1024 ** 3 }, snapshotBytes: { used: 0, limit: 0 }, waiting: 0, automationMinutes: 5,
    });

    const billingHtml = renderWithClient(qc, <BillingSettings />);
    // Payments aren't connected: it says so once, and nothing offers credits.
    expect(billingHtml.match(/Payments aren’t set up yet/g)).toHaveLength(1);
    expect(billingHtml).not.toContain("Add credits");
    expect(billingHtml.match(/>Not available yet</g)).toHaveLength(3);
    expect(billingHtml).toContain("Machine minutes");
    expect(billingHtml).toContain("Memory at once");
    expect(billingHtml).toContain("Contact us");
    expect(billingHtml).toContain("Included model credits");
    expect(billingHtml).toContain("Purchased balance");
    expect(billingHtml).toContain("Recent ledger");
    expect(billingHtml).toContain("Save 20%");
    expect(billingHtml).not.toContain("No limits on this server.");
    expect(billingHtml).toContain(">$0</span><span class=\"text-caption text-muted-foreground-2\">/ mo</span>");
    expect(billingHtml).not.toContain(">$0.00</span><span class=\"text-caption text-muted-foreground-2\">/ mo</span>");
    expect(billingHtml).toContain("$20");
    expect(billingHtml).toContain("$100");
    expect(billingHtml).toContain("$200");
    expect(billingHtml).toContain("Current plan");
    // Used up is used up: no choice to go on without credits (TON-621).
    expect(billingHtml).not.toContain("fallback policy");
    expect(billingHtml.toLowerCase()).not.toContain("overdraft");
    expect(billingHtml.toLowerCase()).not.toContain("cloud hours");

    const usageHtml = renderWithClient(qc, <><UsageSummarySections /><CloudTimeLeft /></>);
    expect(usageHtml).toContain("Workspace credits");
    expect(usageHtml).toContain("Cloud time");
    expect(usageHtml).toContain("Your plan has no Cloud time");
    expect(usageHtml.toLowerCase()).not.toContain("cloud hours");
  });

  for (const [name, over] of [
    ["an included Max plan, Official off", { planId: "max", plan: MAX_PLAN, defaultPlan: "max", officialRoutes: false }],
    ["an included Lite plan in local mode", { planId: "lite", plan: PLANS.find((p) => p.id === "lite")!, defaultPlan: "lite" }],
    ["no default plan", {}],
  ] as const) {
    test(`a server without limits has the page with its plans, and no limit: ${name}`, () => {
      const account = makeAccount({ ...over, billingEnforced: false, outOfCredits: false, machineMinutesUsed: 21_350, modelMicrosUsed: 4_200_000 });
      const qc = seedClient(account, true, "use");
      qc.setQueryData(queryKeys.billing.limits(), {
        enforced: false, planId: account.planId, memoryMb: { used: 0, limit: 0 }, largestSize: { vcpu: 0, memoryGb: 0 },
        driveBytes: { used: 3 * 1024 ** 3, limit: 0 }, snapshotBytes: { used: 0, limit: 0 }, waiting: 0, automationMinutes: 5,
      });
      const billingHtml = renderWithClient(qc, <BillingSettings />);
      const text = billingHtml.replace(/<[^>]+>/g, " ");
      expect(text.match(/No limits on this server\./g)).toHaveLength(1);
      expect(text).toContain("21,350 min");
      expect(text).toContain("3 GB");
      expect(text.includes("$4.20")).toBe(account.officialRoutes !== false);
      expect(billingHtml.match(/<dl/g)).toHaveLength(4);
      // Nothing can be bought and nothing has to be: every plan is included, and no word about payments (TON-633).
      expect(billingHtml.match(/tracking-\[-0.03em\][^>]*>Included</g)).toHaveLength(4);
      for (const none of [/Payments/, /payments/, /\/ ?mo\b/, /Monthly/, /Annual/, /Not available yet/, /Switch to/, /Upgrade/]) expect(text).not.toMatch(none);
      expect(text).toContain("Recent ledger");
      expect(billingHtml).not.toContain('role="meter"');
      for (const none of [/\bof [\d$]/, /\bleft\b/, /Plan cap/, /Resets/, /reset every/, /Enterprise/, /Monthly limits/]) expect(text).not.toMatch(none);

      const usage = renderWithClient(qc, <><UsageSummarySections /><CloudTimeLeft /></>).replace(/<[^>]+>/g, " ");
      expect(usage).toContain("Spend and tokens");
      expect(usage).not.toMatch(/What's left|What&#x27;s left|minutes left|credits|Your plan|Manage billing/i);
    });
  }
});
