import { describe, expect, test } from "bun:test";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { decisionPrimary } from "./decision-primary";

const ROOT = join(import.meta.dir, "..");

function sources(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    if (name === "node_modules") continue;
    const p = join(dir, name);
    if (statSync(p).isDirectory()) sources(p, out);
    else if (/\.tsx?$/.test(name) && !/\.test\./.test(name)) out.push(p);
  }
  return out;
}

describe("decision primary (TON-181)", () => {
  test("solid primary variant, pill shape (owner's pick)", () => {
    expect(decisionPrimary).toEqual({ variant: "primary", shape: "pill" });
  });

  test("the black primary is used only for decision cards and rows (no black buttons elsewhere)", () => {
    const allowed = new Set([
      "outcomes/decision-primary.ts",
      "outcomes/budget-decision.tsx",
      "outcomes/outcome-action-card.tsx",
      "outcomes/outcome-detail.tsx",
      // Accept on a workspace invite link is that page's one decision (TON-197 brief).
      "onboarding/invite-link-page.tsx",
      // Start workstream is the New Workstream dialog's one decision (TON-228, TON-227 rule).
      "workstreams/new-workstream-dialog.tsx",
    ]);
    const offenders = sources(ROOT)
      .filter((f) => /variant="primary"|variant=\{"primary"\}|decisionPrimary\b/.test(readFileSync(f, "utf8")))
      .map((f) => relative(ROOT, f))
      .filter((f) => !allowed.has(f));
    expect(offenders).toEqual([]);
  });
});
