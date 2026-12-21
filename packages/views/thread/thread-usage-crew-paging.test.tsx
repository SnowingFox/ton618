import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { TooltipProvider } from "@ton618/ui";
import {
  ThreadUsageBreakdown,
  USAGE_MEMBERS_PAGE_SIZE,
  type MemberUsageRow,
} from "./thread-usage-breakdown";
import type { ThreadUsageTotals } from "./thread-metrics";

/*
 * TON-338: the footer cost popover's Crew list (a captain can have hundreds of crew) renders a
 * first page and a quiet "Show N more" row inside its fixed-height scroll box, instead of every
 * row at once. The tab badge keeps the full crew count.
 */

const usage = {
  totalTokens: 14_141_600_000,
  inputTokens: 1_000_000,
  outputTokens: 2_000_000,
  cacheReadTokens: 14_000_000_000,
  cacheWriteTokens: 138_600_000,
  totalCostUsd: 5733,
  turnCount: 900,
  byModel: [],
} as unknown as ThreadUsageTotals;

function rows(count: number): MemberUsageRow[] {
  return Array.from({ length: count }, (_, i) => ({
    id: i === 0 ? "this" : `crew-${i}`,
    title: i === 0 ? "This thread" : `Crew ${i}`,
    totalTokens: 1_000_000 * (count - i),
    costUsd: count - i,
    isCurrent: i === 0,
    navigable: i > 0,
    dotClass: "bg-sky-500",
  }));
}

function renderCrew(memberRows: MemberUsageRow[]): string {
  return renderToStaticMarkup(
    <TooltipProvider>
      <ThreadUsageBreakdown
        usage={usage}
        tokensLabel="14141.6M"
        costLabel="$5733"
        isCaptain
        hasSecondaryTab
        activeTab="secondary"
        onTabChange={() => undefined}
        hoveredSeg={null}
        onHoverSeg={() => undefined}
        models={[]}
        memberRows={memberRows}
        crewLoaded
        crewLoading={false}
        crewCount={memberRows.length - 1}
        subagentCount={0}
        onNavigateThread={() => undefined}
      />
    </TooltipProvider>,
  );
}

const memberCount = (html: string) => (html.match(/title="(This thread|Crew \d+)"/g) ?? []).length;

describe("cost popover Crew list paging", () => {
  test("a list that fits one page shows every row and no Show more", () => {
    const html = renderCrew(rows(USAGE_MEMBERS_PAGE_SIZE));
    expect(memberCount(html)).toBe(USAGE_MEMBERS_PAGE_SIZE);
    expect(html).not.toContain('data-slot="thread-usage-members-show-more"');
  });

  test("200 crew render the first page, Show 20 more, and the full count on the tab", () => {
    const html = renderCrew(rows(201));
    expect(memberCount(html)).toBe(USAGE_MEMBERS_PAGE_SIZE);
    expect(html).toContain('data-slot="thread-usage-members-show-more"');
    expect(html).toContain(`Show ${USAGE_MEMBERS_PAGE_SIZE} more`);
    // The tab badge still counts every crew member, not the rendered page.
    expect(html).toContain(">200</span>");
    // "This thread" stays first in the first page.
    expect(html.indexOf('title="This thread"')).toBeLessThan(html.indexOf('title="Crew 1"'));
  });

  test("the list keeps its fixed-height scroll box so the popover never grows", () => {
    const html = renderCrew(rows(201));
    const box = html.match(/<div[^>]*data-slot="thread-usage-members"[^>]*>/)?.[0] ?? "";
    expect(box).toContain("max-h-[260px]");
    expect(box).toContain("overflow-y-auto");
  });

  test("one row past a page shows Show 1 more", () => {
    const html = renderCrew(rows(USAGE_MEMBERS_PAGE_SIZE + 1));
    expect(memberCount(html)).toBe(USAGE_MEMBERS_PAGE_SIZE);
    expect(html).toContain("Show 1 more");
  });
});
