import { describe, expect, test } from "bun:test";
import {
  panelAddMenuEntries,
  panelAddMenuGroups,
  type PanelAddMenuInput,
} from "./panel-add-menu-model";

const CAPTAIN_STRIP = ["overview", "flows", "outcomes", "issues", "drive", "memory"];

function input(over: Partial<PanelAddMenuInput>): PanelAddMenuInput {
  return {
    isBot: true,
    visibleTabs: CAPTAIN_STRIP,
    subagentCount: 0,
    openPRCount: 0,
    changedCount: 0,
    hasCheckout: false,
    browserAvailable: false,
    ...over,
  };
}

describe("panel + menu", () => {
  test("regular captains: views omit Integrations and mark already-open tabs (TON-606)", () => {
    const groups = panelAddMenuGroups(input({}));
    expect(groups).toHaveLength(1);
    expect(groups[0]?.id).toBe("views");
    expect(groups[0]?.entries).toEqual([
      { id: "flows", open: true },
      { id: "outcomes", open: true },
      { id: "issues", open: true },
      { id: "drive", open: true },
      { id: "memory", open: true },
      { id: "files" },
      { id: "prs" },
      { id: "automations" },
      { id: "setup" },
    ]);

    // Closing tabs removes `open` so they are clearly reopenable from `+`.
    const afterClose = panelAddMenuEntries(
      input({ visibleTabs: ["overview", "files"] }),
    );
    expect(afterClose.find((e) => e.id === "flows")).toEqual({ id: "flows" });
    expect(afterClose.find((e) => e.id === "outcomes")).toEqual({ id: "outcomes" });
    expect(afterClose.find((e) => e.id === "issues")).toEqual({ id: "issues" });
    expect(afterClose.find((e) => e.id === "drive")).toEqual({ id: "drive" });
    expect(afterClose.find((e) => e.id === "memory")).toEqual({ id: "memory" });
    expect(afterClose.find((e) => e.id === "integrations")).toBeUndefined();
    expect(afterClose.find((e) => e.id === "files")).toEqual({ id: "files", open: true });
  });

  test("managed connector agents: include Integrations with attention count (TON-606)", () => {
    const entries = panelAddMenuEntries(
      input({
        isConnector: true,
        visibleTabs: ["overview", "integrations"],
        integrationAttention: 3,
      }),
    );
    expect(entries.find((e) => e.id === "integrations")).toEqual({
      id: "integrations",
      count: 3,
      open: true,
    });
  });

  test("workstreams: omit Outcomes and Integrations while keeping Flows/Issues/Drive/Memory reopenable", () => {
    const entries = panelAddMenuEntries(
      input({
        isWorkstream: true,
        visibleTabs: ["overview", "issues"],
      }),
    );
    expect(entries).toEqual([
      { id: "flows" },
      { id: "issues", open: true },
      { id: "drive" },
      { id: "memory" },
      { id: "files" },
      { id: "prs" },
      { id: "automations" },
      { id: "setup" },
    ]);
  });

  test("captains: Subagents only when >0, Changes only with checkout, counts only above zero", () => {
    const entries = panelAddMenuEntries(
      input({
        isConnector: true,
        visibleTabs: ["overview"],
        openIssueCount: 4,
        integrationAttention: 2,
        subagentCount: 2,
        openPRCount: 3,
        changedCount: 0,
        hasCheckout: true,
      }),
    );
    expect(entries).toEqual([
      { id: "flows" },
      { id: "outcomes" },
      { id: "issues", count: 4 },
      { id: "drive" },
      { id: "memory" },
      { id: "integrations", count: 2 },
      { id: "files" },
      { id: "prs", count: 3 },
      { id: "changes" },
      { id: "automations" },
      { id: "subagent", count: 2 },
      { id: "setup" },
    ]);
  });

  test("plain threads: Issues / Files / Pull requests + Changes + Browser when available, marking open tabs", () => {
    const entries = panelAddMenuEntries(
      input({
        isBot: false,
        visibleTabs: ["overview", "issues"],
        hasCheckout: true,
        browserAvailable: true,
        changedCount: 4,
      }),
    );
    expect(entries).toEqual([
      { id: "issues", open: true },
      { id: "files" },
      { id: "prs" },
      { id: "changes", count: 4 },
      { id: "browser" },
    ]);

    const afterClosingIssues = panelAddMenuEntries(
      input({
        isBot: false,
        visibleTabs: ["overview"],
      }),
    );
    expect(afterClosingIssues.find((e) => e.id === "issues")).toEqual({ id: "issues" });
  });

  test("Machine group (Shell / Desktop) is separated into its own group and capability-gated", () => {
    const withBoth = panelAddMenuGroups(
      input({ shellAvailable: true, desktopAvailable: true }),
    );
    expect(withBoth.map((g) => g.id)).toEqual(["views", "machine"]);
    expect(withBoth[1]?.entries.map((e) => e.id)).toEqual(["shell", "desktop"]);

    const shellOnly = panelAddMenuGroups(
      input({ isBot: false, visibleTabs: ["overview"], shellAvailable: true, desktopAvailable: false }),
    );
    expect(shellOnly.map((g) => g.id)).toEqual(["views", "machine"]);
    expect(shellOnly[1]?.entries.map((e) => e.id)).toEqual(["shell"]);

    const desktopOnly = panelAddMenuGroups(
      input({ shellAvailable: false, desktopAvailable: true }),
    );
    expect(desktopOnly[1]?.entries.map((e) => e.id)).toEqual(["desktop"]);

    const neither = panelAddMenuGroups(
      input({ shellAvailable: false, desktopAvailable: false }),
    );
    expect(neither.map((g) => g.id)).toEqual(["views"]);
  });
});
