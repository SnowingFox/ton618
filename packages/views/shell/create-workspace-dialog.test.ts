import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, test } from "bun:test";

// Base UI portals DialogContent, so static markup of this dialog is empty; check the footer source.
const SOURCE = readFileSync(resolve(import.meta.dir, "create-workspace-dialog.tsx"), "utf8");

describe("CreateWorkspaceDialog", () => {
  test("has one solid primary Create and no redundant Cancel (× and Esc close)", () => {
    const footer = SOURCE.slice(SOURCE.indexOf("<DialogFooter"), SOURCE.indexOf("</DialogFooter>"));
    expect(footer.match(/<Button\b/g)?.length).toBe(1);
    expect(footer).toMatch(/<Button[^>]*type="submit"[^>]*variant="primary"/);
    expect(footer).not.toContain("Cancel");
  });
});
