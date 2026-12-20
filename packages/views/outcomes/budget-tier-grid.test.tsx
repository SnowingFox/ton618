import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  type Outcome,
  type OutcomeRequestView,
  type PlatformAdapter,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { ApproveGoalCard } from "./outcome-action-card";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function renderApproveCard(): string {
  const outcome: Outcome = {
    id: "oc-1",
    code: "OC-1",
    workspaceId: "ws-1",
    captainId: "cap-1",
    title: "Tests for 6 untested Go packages",
    goal: "Add unit tests for 6 packages.",
    metric: "Go packages with tests",
    unit: "packages",
    direction: "higher",
    kind: "one_time",
    baseline: 42,
    target: 48,
    cadence: "daily",
    status: "proposed",
    canManage: true,
    machine: "cloud:large",
    machineLabel: "Cloud · Large (4 vCPU, 8 GB)",
    models: "Opus 5.5, Gemini 4 Neon",
    proof: "Every package has a test file.",
    budget: { approved: false, oneTimeUsd: 0, totalUsd: 0, spentUsd: 0, leftUsd: 0 },
    tasks: [],
    readings: [],
    links: [],
    createdAt: "2026-12-20T00:00:00Z",
    updatedAt: "2026-12-20T00:00:00Z",
  };
  const request: OutcomeRequestView = {
    id: "req-1",
    outcomeId: "oc-1",
    kind: "approve",
    state: "pending",
    payload: {
      tiers: [
        { oneTimeUsd: 15, label: "Pilot wave covering blobstore and handoff" },
        { oneTimeUsd: 45, label: "Full six-package sweep with race detector", suggested: true },
        { oneTimeUsd: 120, label: "Sweep plus follow-up integration guards" },
      ],
    },
    createdAt: "2026-12-20T00:00:00Z",
  };
  return renderToStaticMarkup(
    <CoreProvider
      platform={STUB_PLATFORM}
      queryClient={createDefaultQueryClient()}
      autoConnectWorkspaceEvents={false}
    >
      <TooltipProvider>
        <ApproveGoalCard request={request} outcome={outcome} />
      </TooltipProvider>
    </CoreProvider>,
  );
}

describe("ApproveGoalCard polish (UI-REVIEW B rows 53-55)", () => {
  test("uses container-query 2x2 under 720px / 4-col above, 1-line truncation, 1px foreground ring, and ghost Dismiss", () => {
    const html = renderApproveCard();
    expect(html).toContain("@container/approve-card");
    expect(html).toContain("grid-cols-2 gap-2 @[720px]/approve-card:grid-cols-4");
    expect(html).not.toContain("sm:grid-cols-4");
    expect(html).not.toContain("line-clamp-2");
    expect(html).toContain('data-slot="budget-tier-description"');

    // Selected tier (tier 2, suggested) uses 1px foreground ring with clean bg-card (no grey fill).
    const selectedMatch = html.match(/<button[^>]*data-tier="2"[^>]*>/);
    expect(selectedMatch).not.toBeNull();
    expect(selectedMatch![0]).toContain("ring-1 ring-foreground");
    expect(selectedMatch![0]).toContain("bg-card");
    expect(selectedMatch![0]).not.toContain("bg-secondary/75");

    // Dismiss button uses tertiary ghost variant (no border-border-2 outline class).
    const dismissMatch = html.match(/<button[^>]*>Dismiss<\/button>/);
    expect(dismissMatch).not.toBeNull();
    expect(dismissMatch![0]).toContain('data-slot="button"');
    expect(dismissMatch![0]).not.toContain("border-border-2");
  });
});
