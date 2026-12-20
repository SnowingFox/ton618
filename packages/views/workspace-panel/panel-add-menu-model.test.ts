import { describe, expect, test } from "bun:test";
import {
  panelAddMenuEntries,
  panelAddMenuGroups,
  type PanelAddMenuInput,
} from "./panel-add-menu-model";

const CAPTAIN_STRIP = ["overview", "flows", "outcomes", "issues", "drive", "memory", "integrations"];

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

describe("panel + menu (UI-REVIEW B)", () => {
  test("captains: views group leads with Issues / Files / Pull requests / Drive", () => {
    const groups = panelAddMenuGroups(input({}));
    expect(groups).toHaveLength(1);
    expect(groups[0]?.id).toBe("views");
    expect(groups[0]?.entries.map((e) => e.id)).toEqual([
      "issues",
      "files",
      "prs",
      "drive",
      "memory",
      "automations",
      "setup",
    ]);
  });

  test("captains: Subagents only when >0, Changes only with checkout, counts only above zero", () => {
    const entries = panelAddMenuEntries(
      input({
        openIssueCount: 4,
        subagentCount: 2,
        openPRCount: 3,
        changedCount: 0,
        hasCheckout: true,
      }),
    );
    expect(entries).toEqual([
      { id: "issues", count: 4 },
      { id: "files" },
      { id: "prs", count: 3 },
      { id: "drive" },
      { id: "memory" },
      { id: "changes" },
      { id: "automations" },
      { id: "subagent", count: 2 },
      { id: "setup" },
    ]);
  });

  test("plain threads: Issues / Files / Pull requests + Changes + Browser when available, no Drive", () => {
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
      { id: "issues" },
      { id: "files" },
      { id: "prs" },
      { id: "changes", count: 4 },
      { id: "browser" },
    ]);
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
