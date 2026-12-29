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

  test("New issue reserves its single primary action for submission", () => {
    const composer = readFileSync(join(ROOT, "issues/new-issue-dialog.tsx"), "utf8");
    const primaryButtons = composer.match(/<Button\b[^>]*\bvariant="primary"[^>]*>/g) ?? [];
    expect(primaryButtons).toHaveLength(1);
    expect(primaryButtons[0]).toContain('type="submit"');
  });

  test("only designated dialogs, forms and decision surfaces use solid primary actions", () => {
    const allowed = new Set([
      // Outcome decision cards & rows (TON-181, TON-226, TON-227)
      "outcomes/decision-primary.ts",
      "outcomes/budget-decision.tsx",
      "outcomes/outcome-action-card.tsx",
      // Thread decision cards/trays: tool approval, plan approval, agent questions (TON-227)
      "thread/approval-card.tsx",
      "thread/approval-tray.tsx",
      "thread/plan-card.tsx",
      "thread/plan-tray.tsx",
      "thread/question-tray.tsx",
      // Captain-drafted automation approval (TON-227)
      "automations/automation-detail-page.tsx",
      // Onboarding: workspace invite Accept (TON-197) + Finish setting up next-step CTA (TON-227)
      "onboarding/invite-link-page.tsx",
      "setup/setup-checklist.tsx",
      // Creation dialogs use a single primary submit action.
      "issues/new-issue-dialog.tsx",
      "workstreams/new-workstream-dialog.tsx",
      "captains/captain-dialog.tsx",
      "connectors-hub/add-connector-dialog.tsx",
      "connectors-hub/add-connector-manual-step.tsx",
      "shell/create-workspace-dialog.tsx",
      // The same, in Settings: an MCP server, and the question about Enterprise (TON-622).
      "settings/add-mcp-server-dialog.tsx",
      "billing/enterprise-card.tsx",
      // Hold or resume new turns for the whole server: the one decision this page is for (TON-386).
      "admin/updates-page.tsx",
      // Share a project only you see: a dialog with one submit, and there is no way back (TON-369).
      "projects/project-access-row.tsx",
      // A project's drawer: "Open project" is its one next step (TON-408).
      "projects/project-drawer.tsx",
      // Feishu/Lark connected dialog & inline success card: one clear next-step CTA ("Open chat in Feishu" or "Done", TON-602).
      "settings/connectors/lark-connected-moment.tsx",
      "settings/connectors/lark-connect-dialog.tsx",
      "settings/connectors/captain-lark-pane.tsx",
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
