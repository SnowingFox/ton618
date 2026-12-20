import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type OutcomeRequestDetail,
  type PlatformAdapter,
} from "@ton618/core";
import { OutcomeActionCard } from "./outcome-action-card";
import { OutcomeActionCardError } from "./outcome-action-card-states";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

function renderWithClient(qc: ReturnType<typeof createDefaultQueryClient>): string {
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
      <OutcomeActionCard entityId="oc-1" requestId="req-1" kind="approve" />
    </CoreProvider>,
  );
}

describe("OutcomeActionCard loading, error, and loaded states (TON-307)", () => {
  test("renders skeleton while query is pending", () => {
    const qc = createDefaultQueryClient();
    const html = renderWithClient(qc);
    expect(html).toContain('data-slot="outcome-action-card-skeleton"');
    expect(html).not.toContain('data-slot="outcome-action-card-error"');
  });

  test("renders calm error + Retry button instead of infinite skeleton when query fails", async () => {
    const qc = createDefaultQueryClient();
    qc.setDefaultOptions({ queries: { retry: false, retryOnMount: false } });
    await qc
      .fetchQuery({
        queryKey: queryKeys.outcomes.request("oc-1", "req-1"),
        queryFn: async () => {
          throw new Error("Outcome request unavailable");
        },
        retry: false,
      })
      .catch(() => undefined);

    const html = renderWithClient(qc);
    expect(html).not.toContain('data-slot="outcome-action-card-skeleton"');
    expect(html).toContain('data-slot="outcome-action-card-error"');
    expect(html).toContain('role="alert"');
    expect(html).toContain("Outcome request unavailable");
    expect(html).toContain("Retry");
  });

  test("renders fallback copy and Retrying state in OutcomeActionCardError", () => {
    const defaultHtml = renderToStaticMarkup(
      <OutcomeActionCardError onRetry={() => undefined} />,
    );
    expect(defaultHtml).toContain("Couldn’t load this request.");
    expect(defaultHtml).toContain("Retry");

    const retryingHtml = renderToStaticMarkup(
      <OutcomeActionCardError message="Timeout" retrying onRetry={() => undefined} />,
    );
    expect(retryingHtml).toContain("Timeout");
    expect(retryingHtml).toContain("Retrying…");
  });

  test("renders loaded card once query resolves", () => {
    const qc = createDefaultQueryClient();
    const data: OutcomeRequestDetail = {
      outcome: {
        id: "oc-1",
        code: "OC-1",
        captainId: "cap-1",
        title: "Cut CI latency",
        metric: "CI p90",
        unit: "min",
        direction: "lower",
        kind: "one_time",
        baseline: 8,
        target: 5,
        current: 8,
        progress: 0,
        status: "proposed",
        cadence: "daily",
        budget: { oneTimeUsd: 45, totalUsd: 45, spentUsd: 0, leftUsd: 45, approved: false },
        tasks: [],
        readings: [],
        links: [],
        createdAt: "2026-12-20T00:00:00Z",
        updatedAt: "2026-12-20T00:00:00Z",
      },
      request: {
        id: "req-1",
        outcomeId: "oc-1",
        kind: "track",
        state: "accepted",
        payload: { title: "Cut CI latency" },
        createdAt: "2026-12-20T00:00:00Z",
      },
    };
    qc.setQueryData(queryKeys.outcomes.request("oc-1", "req-1"), data);

    const html = renderWithClient(qc);
    expect(html).not.toContain('data-slot="outcome-action-card-skeleton"');
    expect(html).not.toContain('data-slot="outcome-action-card-error"');
    expect(html).toContain("Track outcome: CI p90");
  });
});
