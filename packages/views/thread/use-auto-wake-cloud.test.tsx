import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import {
  CLOUD_MANUAL_SLEEP_TTL_MS,
  CoreProvider,
  clearCloudThreadManuallySlept,
  createDefaultQueryClient,
  isCloudThreadManuallySlept,
  markCloudThreadManuallySlept,
  queryKeys,
  resetCloudManualSleepState,
  useKillCloudSandbox,
  usePauseCloudSandbox,
  useResumeCloudSandbox,
  useWakeThreadSandbox,
  type CloudConfig,
  type CloudSandbox,
  type PlatformAdapter,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import {
  isCloudSandboxSleepingOrMissing,
  shouldAutoWakeCloud,
  useAutoWakeCloud,
  type UseAutoWakeCloudOptions,
} from "./use-auto-wake-cloud";

useHeadlessReactRoot();

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const ENABLED_CONFIG: CloudConfig = {
  enabled: true,
  provider: {
    id: "e2b",
    label: "E2B",
    available: true,
    isolation: "microvm",
    pause: true,
    memoryPause: true,
    snapshots: true,
    memorySnapshot: false,
    metrics: true,
    logs: true,
    pty: true,
  },
  sizes: [{ id: "large", label: "Large", vcpu: 4, memoryMb: 8192, diskMb: 40960 }],
  defaultSize: "large",
  limits: {
    maxRunning: 5,
    idleAction: "pause",
    idleAfterSeconds: 300,
    pausedRetentionSeconds: 604_800,
    maxRunSeconds: 86_400,
    snapshotExpireAfterSeconds: 604_800,
  },
  running: 0,
  ratePerHourMicros: 0,
};

function makeSandbox(id: string, patch: Partial<CloudSandbox> = {}): CloudSandbox {
  return {
    id,
    kind: "thread",
    threadId: "th_cloud_1",
    ownerUserId: "u_owner",
    provider: "e2b",
    size: "large",
    vcpu: 4,
    memoryMb: 8192,
    diskMb: 40960,
    requestId: `req_${id}`,
    state: "paused",
    display: "paused",
    requestedAt: "2026-12-20T10:00:00Z",
    runSeconds: 10,
    costMicros: 0,
    runs: 1,
    ...patch,
  };
}

const origFetch = globalThis.fetch;

beforeEach(() => {
  resetCloudManualSleepState();
});

afterEach(() => {
  globalThis.fetch = origFetch;
  resetCloudManualSleepState();
});

describe("shouldAutoWakeCloud (TON-250)", () => {
  const base = {
    threadId: "th_cloud_1",
    isCloudThread: true,
    archived: false,
    canEdit: true,
    accessReady: true,
    cloudConfig: ENABLED_CONFIG,
    sandboxLoaded: true,
    sandbox: null as CloudSandbox | null,
    isStreaming: false,
  };

  test("returns true when an editor opens a Cloud thread/workstream whose sandbox is missing, paused, killed, or failed", () => {
    expect(shouldAutoWakeCloud({ ...base, sandbox: null })).toBe(true);
    expect(shouldAutoWakeCloud({ ...base, sandbox: makeSandbox("sb1", { state: "paused" }) })).toBe(true);
    expect(shouldAutoWakeCloud({ ...base, sandbox: makeSandbox("sb2", { state: "killed" }) })).toBe(true);
    expect(shouldAutoWakeCloud({ ...base, sandbox: makeSandbox("sb3", { state: "failed" }) })).toBe(true);
    expect(isCloudSandboxSleepingOrMissing(null)).toBe(true);
  });

  test("skips viewers, loading auth, disabled/unavailable Cloud, non-cloud, archived, streaming, and active/shutting-down sandboxes", () => {
    expect(shouldAutoWakeCloud({ ...base, canEdit: false })).toBe(false);
    expect(shouldAutoWakeCloud({ ...base, accessReady: false })).toBe(false);
    expect(shouldAutoWakeCloud({ ...base, isCloudThread: false })).toBe(false);
    expect(shouldAutoWakeCloud({ ...base, archived: true })).toBe(false);
    expect(shouldAutoWakeCloud({ ...base, cloudConfig: undefined })).toBe(false);
    expect(shouldAutoWakeCloud({ ...base, cloudConfig: { ...ENABLED_CONFIG, enabled: false } })).toBe(false);
    expect(
      shouldAutoWakeCloud({
        ...base,
        cloudConfig: { ...ENABLED_CONFIG, provider: { ...ENABLED_CONFIG.provider!, available: false } },
      }),
    ).toBe(false);
    expect(shouldAutoWakeCloud({ ...base, sandboxLoaded: false })).toBe(false);
    expect(shouldAutoWakeCloud({ ...base, isStreaming: true })).toBe(false);
    expect(
      shouldAutoWakeCloud({
        ...base,
        sandboxStatus: { stage: "starting", sandboxId: "sb1" },
      }),
    ).toBe(false);

    for (const state of ["running", "requested", "creating", "resuming", "pausing", "killing"] as const) {
      expect(shouldAutoWakeCloud({ ...base, sandbox: makeSandbox("sb", { state }) })).toBe(false);
    }
    expect(
      shouldAutoWakeCloud({
        ...base,
        sandbox: makeSandbox("sb", { state: "paused", unavailable: true }),
      }),
    ).toBe(false);
  });

  test("respects manual sleep suppression and expires after TTL when user returns later", () => {
    markCloudThreadManuallySlept("th_cloud_1");
    expect(isCloudThreadManuallySlept("th_cloud_1")).toBe(true);
    expect(shouldAutoWakeCloud(base)).toBe(false);

    // Explicit clear lifts suppression immediately.
    clearCloudThreadManuallySlept("th_cloud_1");
    expect(isCloudThreadManuallySlept("th_cloud_1")).toBe(false);
    expect(shouldAutoWakeCloud(base)).toBe(true);

    // Returning after TTL clears stale manual-sleep state automatically.
    const t0 = 1_700_000_000_000;
    markCloudThreadManuallySlept("th_cloud_1", t0);
    expect(isCloudThreadManuallySlept("th_cloud_1", t0 + CLOUD_MANUAL_SLEEP_TTL_MS - 1)).toBe(true);
    expect(isCloudThreadManuallySlept("th_cloud_1", t0 + CLOUD_MANUAL_SLEEP_TTL_MS + 1)).toBe(false);
  });
});

function Probe({ opts }: { opts: UseAutoWakeCloudOptions }): null {
  useAutoWakeCloud(opts);
  return null;
}

async function waitMs(ms: number): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("useAutoWakeCloud hook & manual-sleep lifecycle (TON-250)", () => {
  test("auto-wakes once on thread open, debounces rapid switches, and does not loop on idle pause while open", async () => {
    const woken: string[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      const m = url.match(/\/api\/threads\/([^/]+)\/sandbox\/wake$/);
      if (m && init?.method === "POST") {
        const tid = decodeURIComponent(m[1]!);
        woken.push(tid);
        return new Response(JSON.stringify(makeSandbox(`sb_${tid}`, { threadId: tid, state: "running", display: "running" })), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response("not found", { status: 404 });
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    const root = mountHeadless(null);
    const renderOpts = (opts: UseAutoWakeCloudOptions) => {
      flushSync(() => {
        root.render(
          <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
            <Probe opts={opts} />
          </CoreProvider>,
        );
      });
    };

    const common = {
      isCloudThread: true,
      canEdit: true,
      accessReady: true,
      cloudConfig: ENABLED_CONFIG,
      sandboxLoaded: true,
      debounceMs: 25,
    };

    // Rapid switch from th_skip -> th_open within debounce window: only th_open wakes!
    renderOpts({ ...common, threadId: "th_skip", sandbox: null });
    await waitMs(8);
    renderOpts({ ...common, threadId: "th_open", sandbox: makeSandbox("sb_p", { threadId: "th_open", state: "paused" }) });
    await waitMs(60);
    expect(woken).toEqual(["th_open"]);

    // While th_open stays open, if the sandbox later idles to paused, it MUST NOT wake again.
    renderOpts({ ...common, threadId: "th_open", sandbox: makeSandbox("sb_p", { threadId: "th_open", state: "running" }) });
    renderOpts({ ...common, threadId: "th_open", sandbox: makeSandbox("sb_p", { threadId: "th_open", state: "paused" }) });
    await waitMs(50);
    expect(woken).toEqual(["th_open"]);

    // Opening a thread whose sandbox is already running does NOT wake, and a later idle pause while open does NOT wake either.
    renderOpts({ ...common, threadId: "th_running", sandbox: makeSandbox("sb_r", { threadId: "th_running", state: "running" }) });
    await waitMs(40);
    renderOpts({ ...common, threadId: "th_running", sandbox: makeSandbox("sb_r", { threadId: "th_running", state: "paused" }) });
    await waitMs(50);
    expect(woken).toEqual(["th_open"]);

    // Viewer & Cloud-off threads never trigger wake.
    renderOpts({ ...common, threadId: "th_viewer", canEdit: false, sandbox: null });
    await waitMs(40);
    renderOpts({ ...common, threadId: "th_off", cloudConfig: { ...ENABLED_CONFIG, enabled: false }, sandbox: null });
    await waitMs(40);
    expect(woken).toEqual(["th_open"]);
  });

  test("Pause/Kill mutations mark manuallySlept to suppress auto-wake; Wake/Resume clears it", async () => {
    const calls: string[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      calls.push(`${init?.method ?? "GET"} ${new URL(url).pathname}`);
      if (url.endsWith("/pause")) {
        return new Response(
          JSON.stringify(makeSandbox("sb_1", { threadId: "th_sleep", state: "paused", display: "paused" })),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/kill")) {
        return new Response(
          JSON.stringify(makeSandbox("sb_2", { threadId: "th_kill", state: "killed", display: "ended" })),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/resume")) {
        return new Response(
          JSON.stringify(makeSandbox("sb_1", { threadId: "th_sleep", state: "running", display: "running" })),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/sandbox/wake")) {
        return new Response(
          JSON.stringify(makeSandbox("sb_woke", { threadId: "th_kill", state: "running", display: "running" })),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response("not found", { status: 404 });
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.cloud.thread("th_sleep"), makeSandbox("sb_1", { threadId: "th_sleep", state: "running" }));
    qc.setQueryData(queryKeys.cloud.thread("th_kill"), makeSandbox("sb_2", { threadId: "th_kill", state: "running" }));

    let actions!: {
      pause: ReturnType<typeof usePauseCloudSandbox>;
      kill: ReturnType<typeof useKillCloudSandbox>;
      resume: ReturnType<typeof useResumeCloudSandbox>;
      wake: ReturnType<typeof useWakeThreadSandbox>;
    };

    function Harness({ threadId, sandbox }: { threadId: string; sandbox: CloudSandbox | null }): null {
      const pause = usePauseCloudSandbox();
      const kill = useKillCloudSandbox();
      const resume = useResumeCloudSandbox();
      const wake = useWakeThreadSandbox();
      actions = { pause, kill, resume, wake };
      useAutoWakeCloud({
        threadId,
        isCloudThread: true,
        canEdit: true,
        accessReady: true,
        cloudConfig: ENABLED_CONFIG,
        sandboxLoaded: true,
        sandbox,
        debounceMs: 10,
      });
      return null;
    }

    const root = mountHeadless(null);
    const render = (threadId: string, sandbox: CloudSandbox | null) => {
      flushSync(() => {
        root.render(
          <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
            <Harness threadId={threadId} sandbox={sandbox} />
          </CoreProvider>,
        );
      });
    };

    // 1. User clicks Pause on th_sleep -> marks manuallySlept immediately and suppresses auto-wake even if remounted.
    render("th_sleep", makeSandbox("sb_1", { threadId: "th_sleep", state: "running" }));
    await actions.pause.mutateAsync({ id: "sb_1" });
    expect(isCloudThreadManuallySlept("th_sleep")).toBe(true);

    // Switch away and return to th_sleep while paused -> auto-wake MUST NOT fire!
    render("th_other", makeSandbox("sb_o", { threadId: "th_other", state: "running" }));
    render("th_sleep", makeSandbox("sb_1", { threadId: "th_sleep", state: "paused" }));
    await waitMs(40);
    expect(calls.filter((c) => c.includes("/sandbox/wake"))).toEqual([]);

    // 2. User clicks Resume (Wake) on sb_1 -> clears manuallySlept.
    await actions.resume.mutateAsync({ id: "sb_1" });
    expect(isCloudThreadManuallySlept("th_sleep")).toBe(false);

    // 3. User clicks End sandbox (Kill) on th_kill -> marks manuallySlept and suppresses auto-wake.
    await actions.kill.mutateAsync({ id: "sb_2" });
    expect(isCloudThreadManuallySlept("th_kill")).toBe(true);
    render("th_kill", null);
    await waitMs(40);
    expect(calls.filter((c) => c.includes("/sandbox/wake"))).toEqual([]);

    // 4. Explicit manual wake (e.g. opening Shell/Desktop) clears manuallySlept.
    await actions.wake.mutateAsync({ threadId: "th_kill" });
    expect(isCloudThreadManuallySlept("th_kill")).toBe(false);
  });
});
