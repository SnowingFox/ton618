import { describe, expect, test } from "bun:test";
import { panelAddMenuEntries, type PanelAddMenuInput } from "./panel-add-menu-model";

const CAPTAIN_STRIP = ["overview", "flows", "outcomes", "issues", "drive", "integrations"];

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

describe("panel + menu (TON-176)", () => {
  test("captains: a short page list, never a tab that is always in the strip", () => {
    const ids = panelAddMenuEntries(input({})).map((e) => e.id);
    expect(ids).toEqual(["automations", "prs", "files", "setup"]);
    for (const resident of CAPTAIN_STRIP) expect(ids).not.toContain(resident);
  });

  test("captains: Subagents only when there are any, Changes only with a checkout, counts only above zero", () => {
    const entries = panelAddMenuEntries(
      input({ subagentCount: 2, openPRCount: 3, changedCount: 0, hasCheckout: true }),
    );
    expect(entries).toEqual([
      { id: "automations" },
      { id: "prs", count: 3 },
      { id: "subagent", count: 2 },
      { id: "files" },
      { id: "changes" },
      { id: "setup" },
    ]);
  });

  test("plain threads: their own set, with Browser when it can open", () => {
    const ids = panelAddMenuEntries(
      input({ isBot: false, visibleTabs: ["overview", "issues"], hasCheckout: true, browserAvailable: true, changedCount: 4 }),
    );
    expect(ids).toEqual([{ id: "files" }, { id: "changes", count: 4 }, { id: "prs" }, { id: "browser" }]);
  });

  test("a plain thread without Issues in its strip keeps a way to it", () => {
    const ids = panelAddMenuEntries(input({ isBot: false, visibleTabs: ["overview"] })).map((e) => e.id);
    expect(ids).toEqual(["issues", "files", "prs"]);
  });

  test("Shell appears in + menu only when provider supports PTY (TON-224)", () => {
    const plainWithShell = panelAddMenuEntries(
      input({ isBot: false, visibleTabs: ["overview", "issues"], shellAvailable: true }),
    ).map((e) => e.id);
    expect(plainWithShell).toEqual(["files", "prs", "shell"]);

    const plainWithoutShell = panelAddMenuEntries(
      input({ isBot: false, visibleTabs: ["overview", "issues"], shellAvailable: false }),
    ).map((e) => e.id);
    expect(plainWithoutShell).not.toContain("shell");

    const captainWithShell = panelAddMenuEntries(input({ shellAvailable: true })).map((e) => e.id);
    expect(captainWithShell).toEqual(["automations", "prs", "files", "shell", "setup"]);
  });

  test("Desktop is provider-gated: shown only when desktopAvailable is true (TON-225)", () => {
    const plain = panelAddMenuEntries(
      input({ isBot: false, visibleTabs: ["overview", "issues"], desktopAvailable: true }),
    ).map((e) => e.id);
    expect(plain).toContain("desktop");

    const plainOff = panelAddMenuEntries(
      input({ isBot: false, visibleTabs: ["overview", "issues"], desktopAvailable: false }),
    ).map((e) => e.id);
    expect(plainOff).not.toContain("desktop");

    const captain = panelAddMenuEntries(input({ desktopAvailable: true })).map((e) => e.id);
    expect(captain).toContain("desktop");
  });
});
