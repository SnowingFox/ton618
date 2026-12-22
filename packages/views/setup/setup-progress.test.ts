import { describe, expect, test } from "bun:test";
import {
  hasUsableDevice,
  magpieGuideStage,
  needsOwnGitHub,
  resolveSetupProgress,
  subscriptionReady,
} from "./setup-progress";

const LOADED = { github: true, devices: true, subscription: true, threads: true };

describe("Finish setting up", () => {
  test("a fresh account has every step left, GitHub first when the app is configured", () => {
    const p = resolveSetupProgress(
      { github: { appConfigured: true, installations: [] }, devices: [], subscription: {}, myThreads: [] },
      LOADED,
    );
    expect(p.steps.map((s) => s.id)).toEqual(["github", "device", "subscription", "thread"]);
    expect(p.done).toBe(0);
    expect(p.total).toBe(4);
    expect(p.next?.id).toBe("github");
    expect(p.complete).toBe(false);
    expect(p.ready).toBe(true);
  });

  test("no GitHub app on this server: the step is not offered", () => {
    const p = resolveSetupProgress({ github: { appConfigured: false, installations: [] }, devices: [] }, LOADED);
    expect(p.steps.map((s) => s.id)).toEqual(["device", "subscription", "thread"]);
    expect(p.next?.id).toBe("device");
  });

  test("a workspace that used the shared App asks each member once, until they connect", () => {
    const github = { appConfigured: true, workspaceUsedApp: true, needsUserAuth: true };
    expect(needsOwnGitHub(github)).toBe(true);
    expect(needsOwnGitHub({ ...github, needsUserAuth: false })).toBe(false);
    expect(needsOwnGitHub({ ...github, workspaceUsedApp: false })).toBe(false);
    expect(needsOwnGitHub({ ...github, appConfigured: false })).toBe(false);
    expect(needsOwnGitHub(undefined)).toBe(false);
  });

  test("steps follow real state: installation, device, Magpie, a thread", () => {
    const p = resolveSetupProgress(
      {
        github: { appConfigured: true, installations: [{ id: 1 } as never] },
        devices: [{ kind: "device", access: "personal", ownerUserId: "u1" }],
        userId: "u1",
        subscription: { gateway: { magpieReachable: true } },
        myThreads: [{ id: "t1" }],
      },
      LOADED,
    );
    expect(p.done).toBe(4);
    expect(p.complete).toBe(true);
    expect(p.next).toBeNull();
  });

  test("not ready until every query answered (the card never pops in with a wrong count)", () => {
    expect(resolveSetupProgress({}, { ...LOADED, devices: false }).ready).toBe(false);
    expect(resolveSetupProgress({ githubUnavailable: true }, { ...LOADED, github: false }).ready).toBe(true);
  });

  test("revoked devices and pool hosts don't count; shared ones do", () => {
    expect(hasUsableDevice([{ kind: "device", access: "personal", revokedAt: "x" }], "u1")).toBe(false);
    expect(hasUsableDevice([{ kind: "pool", access: "shared" }], "u1")).toBe(false);
    expect(hasUsableDevice([{ kind: "ssh", access: "shared", ownerUserId: "u2" }], "u1")).toBe(true);
    expect(hasUsableDevice([{ kind: "device", access: "personal", ownerUserId: "u2" }], "u1")).toBe(false);
  });

  test("local mode: this computer is already the device", () => {
    const p = resolveSetupProgress({ localMode: true, devices: [] }, LOADED);
    expect(p.steps.find((s) => s.id === "device")?.done).toBe(true);
  });

  test("subscription: Magpie or a connected plan; found-but-not-connected and API keys don't count", () => {
    expect(subscriptionReady({ gateway: { magpieReachable: true } })).toBe(true);
    expect(subscriptionReady({ quotas: [{ source: "magpie", provider: "magpie", authState: "subscription" }] })).toBe(true);
    expect(subscriptionReady({ quotas: [{ source: "cli", provider: "claude", authState: "subscription", connected: false }] })).toBe(false);
    expect(subscriptionReady({ quotas: [{ source: "cli", provider: "claude", authState: "subscription", connected: true }] })).toBe(true);
    expect(subscriptionReady({ quotas: [{ source: "cli", provider: "claude", authState: "api_key", connected: true }] })).toBe(false);
    expect(subscriptionReady({ models: [{ routeKind: "subscription", unavailable: true }] })).toBe(false);
    expect(subscriptionReady({ models: [{ routeKind: "subscription" }] })).toBe(true);
    expect(subscriptionReady({ models: [{ routeKind: "byok" }, { routeKind: "official" }] })).toBe(false);
    expect(subscriptionReady(undefined)).toBe(false);
  });

  test("Magpie guide: device first, then install, then found", () => {
    expect(magpieGuideStage({ hasDevice: false, magpieFound: false })).toBe("device");
    expect(magpieGuideStage({ hasDevice: true, magpieFound: false })).toBe("install");
    expect(magpieGuideStage({ hasDevice: true, magpieFound: true })).toBe("found");
    expect(magpieGuideStage({ hasDevice: false, magpieFound: true })).toBe("found");
  });
});
