import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import type { AdminUsageOverview } from "@ton618/core";
import { visibleAdminPages } from "./admin-registry";
import { buildOverviewKpis, describeAdminDay } from "./overview-model";
import { OverviewPeopleCard } from "./overview-people-card";

const sampleOverview: AdminUsageOverview = {
  range: "30d",
  scope: "all",
  timeZone: "UTC",
  to: "2026-12-28T08:00:00Z",
  totals: {
    activeUsers: 4,
    totalUsers: 12,
    activeWorkspaces: 2,
    totalWorkspaces: 5,
    turns: 120,
    completedTurns: 114,
    failedTurns: 6,
    successRate: 0.95,
    inputTokens: 1_000_000,
    outputTokens: 250_000,
    cacheReadTokens: 3_000_000,
    cacheWriteTokens: 100_000,
    totalTokens: 4_350_000,
    modelSpendUsd: 48.25,
    runningSandboxes: 3,
    pausedSandboxes: 2,
    liveMemoryMb: 12_288,
    cloudMinutes: 145.5,
    cloudCostUsd: 3.6,
  },
  daily: [
    { day: "2026-12-28", turns: 18, failedTurns: 1, tokens: 620_000, modelSpendUsd: 6.4, cloudMinutes: 24, intensity: 4 },
  ],
  people: [
    {
      userId: "u-1",
      name: "Alice Dev",
      workspaceName: "Acme",
      turns: 64,
      failedTurns: 2,
      tokens: 2_100_000,
      modelSpendUsd: 26.5,
      cloudMinutes: 82,
      runningSandboxes: 2,
      pausedSandboxes: 1,
      lastActiveAt: "2026-12-28T07:50:00Z",
    },
  ],
  totalPeople: 1,
  byModel: [{ key: "claude-opus-5-6", label: "Claude Opus 5.6", turns: 80, sessions: 12, tokens: 3_000_000, spendUsd: 36.0 }],
  byHarness: [{ key: "claude-code", label: "Claude Code", turns: 80, sessions: 12, tokens: 3_000_000, spendUsd: 36.0 }],
  errors: [{ code: "rate_limited", count: 4, lastSeenAt: "2026-12-28T07:45:00Z" }],
};

describe("admin navigation visibility", () => {
  test("workspace admins see only workspace observability and settings pages", () => {
    const slugs = visibleAdminPages({ operator: false, machines: false }).map((p) => p.slug);
    expect(slugs).toEqual(["overview", "runs", "stability", "gateway", "billing", "permissions"]);
    expect(slugs).not.toContain("cloud");
    expect(slugs).not.toContain("updates");
    expect(slugs).not.toContain("machines");
  });

  test("server operators see Cloud providers and Updates, and legacy Machines only when enabled", () => {
    const withoutMachines = visibleAdminPages({ operator: true, machines: false }).map((p) => p.slug);
    expect(withoutMachines).toContain("cloud");
    expect(withoutMachines).toContain("updates");
    expect(withoutMachines).not.toContain("machines");

    const withMachines = visibleAdminPages({ operator: true, machines: true }).map((p) => p.slug);
    expect(withMachines).toContain("machines");
  });
});

describe("admin overview model and people card", () => {
  test("builds 4 real KPI tiles with no legacy machine/checkpoint/prebuild metrics", () => {
    const kpis = buildOverviewKpis(sampleOverview, "all");
    expect(kpis.map((k) => k.label)).toEqual(["Active users", "Turns", "Model spend", "Running sandboxes"]);
    expect(kpis[0]?.detail).toContain("2/5 workspaces");
    expect(kpis[2]?.format(kpis[2].value!)).toBe("$48.25");
    expect(kpis[3]?.format(kpis[3].value!)).toBe("3");
    expect(kpis[3]?.detail).toContain("2 paused");
    expect(kpis[3]?.detail).toContain("12 GB RAM");
    expect(kpis[3]?.detail2).toContain("2h 25m");
    expect(kpis[3]?.detail2).toContain("$3.60");

    const wsKpis = buildOverviewKpis(sampleOverview, "workspace");
    expect(wsKpis[0]?.detail).toBe("of 12 in workspace");
  });

  test("describes a daily point cleanly", () => {
    const text = describeAdminDay(sampleOverview.daily[0]!);
    expect(text).toContain("18 turns");
    expect(text).toContain("620K tokens");
    expect(text).toContain("$6.40");
    expect(text).toContain("24m cloud");
  });

  test("renders per-person table with optional workspace column and progressive show-more", () => {
    const htmlAll = renderToStaticMarkup(
      <OverviewPeopleCard people={sampleOverview.people} totalPeople={1} showWorkspace loading={false} />,
    );
    expect(htmlAll).toContain("Alice Dev");
    expect(htmlAll).toContain("Acme");
    expect(htmlAll).toContain("$26.50");
    expect(htmlAll).toContain("2 live, 1 paused");

    const htmlWs = renderToStaticMarkup(
      <OverviewPeopleCard people={sampleOverview.people} totalPeople={1} showWorkspace={false} loading={false} />,
    );
    expect(htmlWs).toContain("Alice Dev");
    expect(htmlWs).not.toContain(">Acme<");

    const many = Array.from({ length: 12 }, (_, i) => ({
      ...sampleOverview.people[0]!,
      userId: `u-${i}`,
      name: `User ${i}`,
    }));
    const htmlMany = renderToStaticMarkup(
      <OverviewPeopleCard people={many} totalPeople={12} showWorkspace={false} loading={false} />,
    );
    expect(htmlMany).toContain("Show 2 more");
  });
});
