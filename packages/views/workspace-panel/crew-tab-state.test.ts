import { expect, test } from "bun:test";
import { openCrewTabState, openSideTabState, openWorkspacePanelTabState, type WorkspacePanelThreadState } from "./workspace-panel-store";

const start = { activeTab: "overview", openTabs: ["overview", "flows", "issues", "drive"] } as unknown as WorkspacePanelThreadState;

test("a crew thread opens right beside Overview, and an open one comes back there", () => {
  const one = openCrewTabState(start, "crew-1");
  expect(one.openTabs).toEqual(["overview", "side:crew-1", "flows", "issues", "drive"]);
  expect(one.activeTab).toBe("side:crew-1");
  const two = openCrewTabState(one, "crew-2");
  expect(two.openTabs.slice(0, 3)).toEqual(["overview", "side:crew-2", "side:crew-1"]);
  const again = openCrewTabState(openWorkspacePanelTabState(two, "overview"), "crew-1");
  expect(again.openTabs).toEqual(["overview", "side:crew-1", "side:crew-2", "flows", "issues", "drive"]);
  expect(again.activeTab).toBe("side:crew-1");
});

test("a side thread still opens at the end", () => {
  expect(openSideTabState(start, "side-1").openTabs.at(-1)).toBe("side:side-1");
});
