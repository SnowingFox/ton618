import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { FlowStep } from "@galaxia/core";
import { FlowChecklist } from "./flow-checklist";
import { isStepWorking, layoutRun, stepIdleLabel } from "./flow-model";
import { JobCard, fitGeo, wantsTallJobs } from "./flow-runs";

/*
 * TON-205: a step that sat still (in progress or needs you, nothing moving for the idle window)
 * shows a quiet muted "idle 14h" after its note. No red, no badge; a step at work never says it.
 */

const NOW = Date.parse("2026-12-18T12:00:00Z");
const hoursAgo = (h: number) => new Date(NOW - h * 3_600_000).toISOString();

function step(key: string, status: FlowStep["status"], extra: Partial<FlowStep> = {}): FlowStep {
  return { id: key, key, title: `Step ${key}`, position: 1, status, after: [], updatedAt: hoursAgo(14), ...extra };
}

describe("stepIdleLabel", () => {
  test("coarse, quiet durations", () => {
    expect(stepIdleLabel({ idle: { since: hoursAgo(14) } }, NOW)).toBe("idle 14h");
    expect(stepIdleLabel({ idle: { since: hoursAgo(0.5) } }, NOW)).toBe("idle 30m");
    expect(stepIdleLabel({ idle: { since: hoursAgo(0) } }, NOW)).toBe("idle 1m");
    expect(stepIdleLabel({ idle: { since: hoursAgo(47) } }, NOW)).toBe("idle 47h");
    expect(stepIdleLabel({ idle: { since: hoursAgo(80) } }, NOW)).toBe("idle 3d");
  });
  test("nothing when not idle or at work", () => {
    expect(stepIdleLabel({}, NOW)).toBe("");
    expect(stepIdleLabel({ idle: { since: hoursAgo(14) } }, NOW, true)).toBe("");
  });
});

describe("idle job card", () => {
  const runnerSize = step("runner-size", "needs_you", { note: "等合入后白天样本再决定", override: "needs_you", idle: { since: hoursAgo(14) } });

  test("shows the hint after the note, muted, and makes the run tall", () => {
    expect(wantsTallJobs({ steps: [step("a", "todo"), { ...step("b", "in_progress"), idle: { since: hoursAgo(13) } }] } as never, new Set())).toBe(true);
    const geo = fitGeo(720, layoutRun([runnerSize]), true);
    const html = renderToStaticMarkup(<JobCard step={runnerSize} geo={geo} now={NOW} working={false} />);
    expect(html).toContain('data-slot="job-idle"');
    expect(html).toContain("idle 14h");
    expect(html.indexOf("等合入后白天样本再决定")).toBeLessThan(html.indexOf("idle 14h"));
    const hint = /<span data-slot="job-idle"[^>]*class="([^"]*)"/.exec(html)?.[1] ?? "";
    expect(hint).toContain("text-muted-foreground-3");
    expect(hint).not.toMatch(/red|destructive|danger|badge|bg-/);
  });

  test("no hint without idle, nor while the crew works", () => {
    const geo = fitGeo(720, layoutRun([runnerSize]), true);
    const fresh = renderToStaticMarkup(<JobCard step={{ ...runnerSize, idle: undefined }} geo={geo} now={NOW} working={false} />);
    expect(fresh).not.toContain("idle ");
    const working = { ...step("w", "in_progress", { startedAt: hoursAgo(1), idle: { since: hoursAgo(14) } }) };
    const busy = renderToStaticMarkup(<JobCard step={working} geo={geo} now={NOW} working />);
    expect(busy).not.toContain("job-idle");
  });

  test("an idle in-progress step with no crew is not at work (no loader)", () => {
    expect(isStepWorking(step("x", "in_progress"))).toBe(true);
    expect(isStepWorking(step("x", "in_progress", { idle: { since: hoursAgo(13) } }))).toBe(false);
  });

  test("checklist rows show it too", () => {
    const html = renderToStaticMarkup(<FlowChecklist flow={{ steps: [runnerSize, step("b", "done")] }} working={new Set()} now={NOW} />);
    expect(html).toContain('data-slot="step-idle"');
    expect((html.match(/idle 14h/g) ?? []).length).toBe(1);
  });
});
