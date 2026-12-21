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

  test("the solid primary is used only for decision cards/rows and onboarding setup CTA", () => {
    const allowed = new Set([
      // Outcome decision cards & rows (TON-181, TON-226, TON-227)
      "outcomes/decision-primary.ts",
      "outcomes/budget-decision.tsx",
      "outcomes/outcome-action-card.tsx",
      "outcomes/outcome-detail.tsx",
      // Thread decision cards/trays: tool approval, plan approval, agent questions (TON-227)
      "thread/approval-card.tsx",
      "thread/approval-tray.tsx",
      "thread/plan-card.tsx",
      "thread/plan-tray.tsx",
      "thread/question-tray.tsx",
      "thread/needs-you-ask-dock.tsx",
      // Captain-drafted automation approval (TON-227)
      "automations/automation-detail-page.tsx",
      // Onboarding: workspace invite Accept (TON-197) + Finish setting up next-step CTA (TON-227)
      "onboarding/invite-link-page.tsx",
      "setup/setup-checklist.tsx",
      // Start workstream is the New Workstream dialog's one decision (TON-228, TON-227 rule).
      "workstreams/new-workstream-dialog.tsx",
    ]);
    const primaryPattern =
      /variant=["']primary["']|variant=\{["']primary["']\}|variant:\s*["']primary["']|data-variant=["']primary["']|decisionPrimary\b/;
    const offenders = sources(ROOT)
      .filter((f) => primaryPattern.test(readFileSync(f, "utf8")))
      .map((f) => relative(ROOT, f))
      .filter((f) => !allowed.has(f));
    expect(offenders).toEqual([]);
  });
});
