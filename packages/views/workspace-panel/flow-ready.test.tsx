import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { FlowStep } from "@ton618/core";
import { FlowChecklist } from "./flow-checklist";
import { layoutRun, stepIdleHoverLine, stepIdleLabel, stepIdleTitle, stepStateLabel } from "./flow-model";
import { JobCard, fitGeo, wantsTallJobs } from "./flow-runs";
import { RunHeader } from "./flow-run-header";

/*
 * TON-350: a gate step with nothing linked whose predecessors are all finished reads "ready" (a
 * quiet muted word, never auto-completed); after the ready window it says how long it waited, and
 * work whose crew finished its turn says so in the hover.
 */

const NOW = Date.parse("2026-12-22T12:00:00Z");
const hoursAgo = (h: number) => new Date(NOW - h * 3_600_000).toISOString();

function step(key: string, status: FlowStep["status"], extra: Partial<FlowStep> = {}): FlowStep {
  return { id: key, key, title: `Step ${key}`, position: 1, status, after: [], updatedAt: hoursAgo(1), ...extra };
}

describe("ready gate steps", () => {
  test("labels: ready, then how long it waited", () => {
    expect(stepIdleLabel({ ready: true }, NOW)).toBe("ready");
    expect(stepIdleLabel({ ready: true, idle: { since: hoursAgo(3) } }, NOW)).toBe("ready 3h");
    expect(stepIdleLabel({ ready: true }, NOW, true)).toBe("");
    expect(stepStateLabel({ status: "todo", ready: true })).toBe("Ready");
    expect(stepStateLabel({ status: "todo", waiting: true })).toBe("Waiting");
    expect(stepStateLabel({ status: "done", ready: true })).toBe("Done");
  });

  test("hover lines say why", () => {
    expect(stepIdleHoverLine({ ready: true }, NOW)).toBe("ready · everything before it is finished");
    expect(stepIdleHoverLine({ idle: { since: hoursAgo(3), quiet: true } }, NOW)).toBe("idle 3h · crew finished its turn");
    expect(stepIdleHoverLine({ idle: { since: hoursAgo(3), released: true } }, NOW)).toBe("idle 3h · crew released");
    expect(stepIdleHoverLine({}, NOW)).toBe("");
    expect(stepIdleTitle({ ready: true })).toContain("Everything before it is finished");
    expect(stepIdleTitle({ idle: { since: hoursAgo(3), quiet: true } })).toContain("finished its turn");
  });

  test("never claims the captain was asked before a nudge was delivered (TON-350 L2)", () => {
    expect(stepIdleTitle({ ready: true, idle: { since: hoursAgo(2) } })).not.toContain("asked");
    expect(stepIdleTitle({ idle: { since: hoursAgo(3), quiet: true } })).not.toContain("asked");
    expect(stepIdleTitle({ idle: { since: hoursAgo(14) } })).not.toContain("asked");
    expect(stepIdleTitle({ ready: true, idle: { since: hoursAgo(2), nudged: true } })).toContain("the captain has been asked to start or settle it");
    expect(stepIdleTitle({ idle: { since: hoursAgo(3), released: true, nudged: true } })).toContain("the captain has been asked to update it");
  });

  test("the run card shows a quiet ready word and goes tall", () => {
    const review = step("review", "todo", { title: "Review & ship", ready: true, after: ["a"] });
    expect(wantsTallJobs({ steps: [step("a", "done"), review] } as never, new Set())).toBe(true);
    const geo = fitGeo(720, layoutRun([review]), true);
    const html = renderToStaticMarkup(<JobCard step={review} geo={geo} now={NOW} working={false} />);
    expect(html).toContain('data-slot="job-idle"');
    expect(html).toContain(">ready<");
    const hint = /<span data-slot="job-idle"[^>]*class="([^"]*)"/.exec(html)?.[1] ?? "";
    expect(hint).toContain("text-muted-foreground-3");
    expect(hint).not.toMatch(/red|destructive|danger|badge|bg-/);
  });

  test("checklist rows show it too", () => {
    const html = renderToStaticMarkup(
      <FlowChecklist flow={{ steps: [step("a", "done"), step("review", "todo", { ready: true })] }} working={new Set()} now={NOW} />,
    );
    expect((html.match(/>ready</g) ?? []).length).toBe(1);
  });
});

describe("person-reopened flows awaiting close (TON-350 review v5)", () => {
  const base = {
    id: "f", captainId: "c", code: "FL-9", number: 9, title: "Reopened", request: { turnIndex: 0 }, state: "active" as const,
    progress: { total: 1, done: 1, inProgress: 0, needsYou: 0, todo: 0 }, steps: [], createdAt: hoursAgo(5), updatedAt: hoursAgo(1), lastActivityAt: hoursAgo(1),
  };
  test("shows a quiet ready-to-close word only when awaiting a person's close", () => {
    const waiting = renderToStaticMarkup(<RunHeader flow={{ ...base, complete: true, awaitingClose: true }} finished={false} live={false} ms={0} />);
    expect(waiting).toContain('data-slot="run-awaiting-close"');
    expect(waiting).toContain(">ready to close<");
    const hint = /<span data-slot="run-awaiting-close"[^>]*class="([^"]*)"/.exec(waiting)?.[1] ?? "";
    expect(hint).toContain("text-muted-foreground-3");
    expect(hint).not.toMatch(/red|destructive|danger|badge|bg-/);
    const plain = renderToStaticMarkup(<RunHeader flow={{ ...base, complete: true }} finished={false} live={false} ms={0} />);
    expect(plain).not.toContain("run-awaiting-close");
    const closed = renderToStaticMarkup(<RunHeader flow={{ ...base, state: "done", awaitingClose: true }} finished live={false} ms={0} />);
    expect(closed).not.toContain("run-awaiting-close");
  });
});
