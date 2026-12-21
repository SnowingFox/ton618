import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  fixtureCheckoutFromScratch,
  fixtureCheckoutFromSnapshot,
  fixtureCheckoutResumedFsOnly,
  fixtureCheckoutSnapshotUnavailable,
} from "@ton618/core/fixtures/cloud";
import { SetupEnvironmentLine } from "./setup-environment-block";
import {
  liveRunningSteps,
  sandboxSetupNote,
  setupEnvironmentView,
  setupStepPhrase,
  stripEmbeddedRequestId,
} from "./setup-environment-model";

const NOW = Date.parse("2026-12-18T14:20:00Z");

describe("cloud setup steps (TON-204)", () => {
  test("from the project snapshot: settled line says so, steps in past tense", () => {
    const view = setupEnvironmentView(fixtureCheckoutFromSnapshot, { isCloud: true, now: NOW });
    expect(view?.phase).toBe("ready");
    expect(view?.sandboxNote).toBe("started from snapshot · main @ a1b2c3d");
    expect(view?.requestId).toBe(fixtureCheckoutFromSnapshot.sandbox?.requestId);
    // Injection after every start, in order (owner: the sandbox is stateless).
    expect(view!.steps.map((s) => s.id)).toEqual([
      "sandbox_request",
      "sandbox_start",
      "agent_bootstrap",
      "git_fetch",
      "git_checkout",
      "env_inject",
      "harness_config",
      "refresh",
      "startup:dev",
    ]);
    const phrases = view!.steps.map((s) => setupStepPhrase(s));
    expect(phrases.slice(0, 7)).toEqual([
      { action: "Requested", object: "sandbox" },
      { action: "Started", object: "sandbox" },
      { action: "Bootstrapped", object: "agent" },
      { action: "Fetched", object: "acme/web" },
      { action: "Switched", object: "to ton/fix-login" },
      { action: "Wrote", object: "project secrets" },
      { action: "Configured", object: "harness" },
    ]);
  });

  test("from scratch while cloning: live header is the clone, note mentions the snapshot build", () => {
    const view = setupEnvironmentView(fixtureCheckoutFromScratch, {
      isCloud: true,
      now: Date.parse(fixtureCheckoutFromScratch.updatedAt!) + 1000,
    });
    expect(view?.phase).toBe("running");
    expect(view?.activeLabel).toBe("Cloning acme/web");
    expect(view?.sandboxNote).toBe("setting up from scratch · project snapshot building");
  });

  test("a running sandbox step leads the live header", () => {
    const status = {
      ...fixtureCheckoutFromScratch,
      steps: [
        { id: "sandbox_request", label: "Request sandbox", status: "completed" as const, durationMs: 200 },
        { id: "sandbox_start", label: "Start sandbox", status: "running" as const, detail: "E2B · default · Large" },
        { id: "clone", label: "Clone acme/web", status: "pending" as const },
      ],
    };
    const view = setupEnvironmentView(status, { isCloud: true, now: Date.parse(status.updatedAt!) + 1000 });
    expect(view?.activeLabel).toBe("Starting sandbox");
  });

  test("resume and snapshot-unavailable notes", () => {
    expect(sandboxSetupNote(fixtureCheckoutResumedFsOnly.sandbox)).toBe("resumed sandbox");
    expect(sandboxSetupNote(fixtureCheckoutSnapshotUnavailable.sandbox)).toBe(
      "Project snapshot unavailable · setting up from scratch",
    );
    expect(sandboxSetupNote(undefined)).toBeUndefined();
    const resumed = setupEnvironmentView(fixtureCheckoutResumedFsOnly, { isCloud: true, now: NOW });
    expect(resumed!.steps.map((s) => setupStepPhrase(s).action)).toEqual(["Resumed", "Restarted", "Updated"]);
  });

  test("a device thread has no sandbox note", () => {
    const { sandbox: _sandbox, ...device } = fixtureCheckoutFromSnapshot;
    expect(setupEnvironmentView(device, { now: NOW })?.sandboxNote).toBeUndefined();
  });

  test("TON-323: git_fetch error strips internal slug, deduplicates Request ID, and keeps Request ID + Retry non-overlapping", () => {
    const view = setupEnvironmentView(
      {
        phase: "error",
        repo: "acme/story",
        error: "git_fetch: Couldn't clone acme/story: network error · Request ID req_tnu3btbkd123zxn",
        fix: "retry",
        sandbox: {
          sandboxId: "sbx_123",
          requestId: "req_tnu3btbkd123zxn",
          startedFrom: "template",
        },
        steps: [{ id: "git_fetch", label: "Fetch acme/story", status: "error", detail: "network error" }],
      },
      { isCloud: true, now: NOW },
    );
    expect(view?.phase).toBe("error");
    expect(view?.title).toBe("Couldn't clone acme/story");
    expect(view?.errorReason).toBe("network error");
    expect(view?.requestId).toBe("req_tnu3btbkd123zxn");
    expect(stripEmbeddedRequestId("failed · Request ID req_abc123")).toEqual({
      message: "failed",
      embeddedRequestId: "req_abc123",
    });

    const html = renderToStaticMarkup(React.createElement(SetupEnvironmentLine, { view: view!, onFix: () => undefined }));
    expect(html.match(/>Request ID</g)?.length).toBe(1);
    expect(html).not.toContain("network error · Request ID");
    expect(html).not.toContain("git_fetch");
    expect(html).toContain(">Retry<");
    expect(html).toContain("flex-wrap");
    expect(html).toContain("shrink-0");
  });

  test("TON-323: reused sandbox while running always surfaces a live active step and progress bar", () => {
    const reused = setupEnvironmentView(
      {
        phase: "preparing",
        repo: "acme/web",
        step: "Checking workspace",
        startedAt: new Date(NOW - 5_000).toISOString(),
        updatedAt: new Date(NOW - 500).toISOString(),
        sandbox: { sandboxId: "sbx_aqyzk6im", requestId: "req_123", startedFrom: "template" },
        steps: [
          { id: "sandbox_reuse", label: "Use running sandbox", status: "completed", detail: "sbx_aqyzk6im" },
        ],
      },
      { isCloud: true, now: NOW },
    );
    expect(reused?.phase).toBe("running");
    const steps = liveRunningSteps(reused!);
    expect(steps).toHaveLength(2);
    expect(steps[1]).toMatchObject({ label: "Checking workspace", status: "running" });

    const html = renderToStaticMarkup(React.createElement(SetupEnvironmentLine, { view: reused!, defaultOpen: true }));
    expect(html).toContain("Used");
    expect(html).toContain("sbx_aqyzk6im");
    expect(html).toContain("Checking");
    expect(html).toContain("workspace");

    // Determinate percentage renders the hairline progress bar on running steps.
    const cloning = setupEnvironmentView(
      {
        phase: "cloning",
        repo: "acme/web",
        step: "Receiving objects",
        percent: 64,
        updatedAt: new Date(NOW - 500).toISOString(),
      },
      { isCloud: true, now: NOW },
    );
    const cloningHtml = renderToStaticMarkup(React.createElement(SetupEnvironmentLine, { view: cloning!, defaultOpen: true }));
    expect(cloningHtml).toContain('data-slot="setup-step-progress-bar"');
    expect(cloningHtml).toContain("width:64%");
  });
});
