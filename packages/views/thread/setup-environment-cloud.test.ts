import { describe, expect, test } from "bun:test";
import {
  fixtureCheckoutFromScratch,
  fixtureCheckoutFromSnapshot,
  fixtureCheckoutResumedFsOnly,
  fixtureCheckoutSnapshotUnavailable,
} from "@galaxia/core/fixtures/cloud";
import { sandboxSetupNote, setupEnvironmentView, setupStepPhrase } from "./setup-environment-model";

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
});
