import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { SectionHeader } from "./issue-primitives";

/*
 * TON-335 (owner, image-43/44): Overview section header bars keep their light grey pill fill
 * (bg-secondary/65, hover bg-secondary/90); the content cards under them have no background.
 */

const VIEWS = join(import.meta.dir, "..");
const read = (rel: string) => readFileSync(join(VIEWS, rel), "utf8");
const FILL = "bg-secondary/65";

describe("Overview section headers keep the grey pill fill", () => {
  test("the shared panel SectionHeader (Flows, Issues, Needs you) has the fill and hover", () => {
    const html = renderToStaticMarkup(<SectionHeader label="Issues" open onToggle={() => undefined} />);
    expect(html).toContain(FILL);
    expect(html).toContain("hover:bg-secondary/90");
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
  ])("%s header bars (and their skeletons) use the fill", (file, count) => {
    expect(read(file).split(FILL).length - 1).toBe(count);
  });

  test("Drive and Memory content cards under the headers have no background or border", () => {
    for (const file of ["drive/drive-overview-card.tsx", "memory/memory-overview-card.tsx"]) {
      const src = read(file);
      expect(src).not.toMatch(/bg-card\/(40|55|60)/);
      expect(src).not.toContain("rounded-lg border-[0.5px] border-border-1");
    }
  });
});
