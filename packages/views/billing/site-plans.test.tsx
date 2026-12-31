import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { BILLING_PLANS, CoreProvider, createDefaultQueryClient, type PlatformAdapter } from "@ton618/core";
import { planPrice, planRows } from "../../../apps/site/lib/plan-rows";
import { PlanComparisonGrid } from "./plan-comparison-grid";

// The website shows the plans of Settings → Billing (TON-619): the same lines with the same values, from the same list.

const platform: PlatformAdapter = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined };
const text = (html: string) => html.replace(/<[^>]+>/g, "").trim();

describe("the plans on the website", () => {
  const html = renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <PlanComparisonGrid plans={undefined} account={undefined} loading={false} canManage />
    </CoreProvider>,
  );
  const cards = html.split("<dl").slice(1).map((card) => {
    const lines = card.slice(0, card.indexOf("</dl>"));
    const all = (tag: string) => [...lines.matchAll(new RegExp(`<${tag}[^>]*>(.*?)</${tag}>`, "gs"))].map((m) => text(m[1]!));
    return all("dt").map((label, i) => ({ label, value: all("dd")[i]! }));
  });

  test("have the lines of the cards in Settings", () => {
    expect(cards).toHaveLength(4);
    expect(BILLING_PLANS.map(planRows)).toEqual(cards);
  });

  test("have their names and prices", () => {
    for (const plan of BILLING_PLANS) expect(text(html)).toContain(`${plan.name}${planPrice(plan)}/ mo`);
  });
});
