import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { SectionHeader } from "./issue-primitives";
import { SECTION_BAR, SECTION_BAR_INTERACTIVE } from "./section-bar";

/*
 * Overview section header bars keep one light grey fill (TON-335, TON-357): every bar and its
 * placeholder uses the shared value, and the content cards under them have no background.
 */

const read = (rel: string) => readFileSync(join(import.meta.dir, "..", rel), "utf8");

describe("Overview section headers keep the grey pill fill", () => {
  test("the fill is the full secondary grey, not a fraction of it (a 3% grey was too faint to see)", () => {
    expect(SECTION_BAR.split(" ")).toContain("bg-secondary");
    expect(SECTION_BAR_INTERACTIVE.split(" ")).toEqual(["bg-secondary", "hover:bg-secondary-hover"]);
  });

  test("the shared SectionHeader (Flows, Needs you, In progress, Threads, Pull requests, Subagents, Stack) has it", () => {
    const html = renderToStaticMarkup(<SectionHeader label="Issues" open onToggle={() => undefined} />);
    expect(html).toContain(SECTION_BAR_INTERACTIVE);
    expect(html).not.toContain("bg-transparent");
  });

  test.each([
    ["workspace-panel/integrations-summary.tsx", 1],
    ["workspace-panel/outcomes-tab.tsx", 1],
    ["workspace-panel/pr-stacks-section.tsx", 1],
    ["workspace-panel/bot-overview-settling.tsx", 2],
    ["workspace-panel/issues-tab.tsx", 1],
    ["drive/drive-overview-card.tsx", 2],
    ["memory/memory-overview-card.tsx", 2],
  ])("%s header bars (and their skeletons) use the shared fill", (file, count) => {
    const src = read(file);
    expect(src.split(/className=\{cn\("[^"]*", SECTION_BAR(?:_INTERACTIVE)?\)\}/).length - 1).toBe(count);
    expect(src).not.toContain("bg-secondary/65");
  });

  test("Drive and Memory content cards under the headers have no background or border", () => {
    for (const file of ["drive/drive-overview-card.tsx", "memory/memory-overview-card.tsx"]) {
      const src = read(file);
      expect(src).not.toMatch(/bg-card\/(40|55|60)/);
      expect(src).not.toContain("rounded-lg border-[0.5px] border-border-1");
    }
  });

  test("Drive thumbnails don't move or grow on hover (TON-464)", () => {
    for (const file of ["drive/drive-overview-card.tsx", "drive/drive-browser-views.tsx"]) {
      expect(read(file)).not.toMatch(/hover:-?(scale|translate|rotate)/);
    }
  });
});
