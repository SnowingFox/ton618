import { beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  queryKeys,
  type CloudConfig,
  type CloudSandbox,
  type CloudSandboxMetric,
  type CloudThreadUsage,
  type PlatformAdapter,
  type Thread,
  type WhoAmI,
} from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import {
  clearCloudMetricsBuffer,
  cloudPopoverHardware,
  formatGiBOf,
  mergeCloudMetrics,
} from "../cloud/cloud-metrics-panel";
import { cloudStateMeta } from "../cloud/cloud-model";
import { CloudFooterSummary, CloudTargetFooter } from "./cloud-footer";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const NAV: NavigationAdapter = {
  pathname: "/",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

const GIB = 1024 ** 3;
const NOW = Date.parse("2026-12-19T10:00:00Z");
const iso = (msFromNow: number) => new Date(NOW + msFromNow).toISOString();
const THREAD = { id: "th1", title: "Cloud thread", runOn: "cloud", branch: "ton618/cloud-35hdpo" } as Thread;
const OWNER: WhoAmI = { kind: "user", userId: "u_owner", workspaceId: "ws", role: "owner" };
const CONFIG: CloudConfig = {
  enabled: true,
  provider: {
    id: "e2b",
    label: "E2B",
    available: true,
    isolation: "microvm",
    pause: true,
    memoryPause: true,
    snapshots: true,
    memorySnapshot: true,
    metrics: true,
    logs: true,
  },
  sizes: [
    { id: "large", label: "Large", vcpu: 4, memoryMb: 8192, diskMb: 40960 },
    { id: "xlarge", label: "XL", vcpu: 8, memoryMb: 16384, diskMb: 81920 },
  ],
  defaultSize: "large",
  limits: {
    maxRunning: 5,
    idleAction: "kill",
    idleAfterSeconds: 300,
    pausedRetentionSeconds: 604800,
    maxRunSeconds: 86400,
    snapshotExpireAfterSeconds: 604800,
  },
  running: 1,
  ratePerHourMicros: 0,
};

function sandbox(id: string, patch: Partial<CloudSandbox> = {}): CloudSandbox {
  return {
    id,
    kind: "thread",
    threadId: "th1",
    ownerUserId: "u_owner",
    provider: "e2b",
    size: "large",
    vcpu: 4,
    memoryMb: 8192,
    diskMb: 40960,
    requestId: `req_${id}`,
    state: "running",
    display: "running",
    requestedAt: iso(-400_000),
    startedAt: iso(-394_000),
    lastRunningAt: iso(-394_000),
    meteredAt: iso(-60_000),
    runSeconds: 334,
    costMicros: 30_000,
    runs: 1,
    expiresAt: iso(180_000),
    ...patch,
  };
}

function sample(msFromNow: number, cpuUsedPct: number, memGiB = 0.5, diskGiB = 7.8): CloudSandboxMetric {
  return {
    at: iso(msFromNow),
    cpuCount: 4,
    cpuUsedPct,
    memUsed: memGiB * GIB,
    memTotal: 8 * GIB,
    diskUsed: diskGiB * GIB,
    diskTotal: 40 * GIB,
  };
}

function event(sb: CloudSandbox) {
  return { workspaceId: "ws", type: "cloud_sandbox.updated", threadId: sb.threadId, sandbox: sb } as never;
}

/** Render the open popover's summary from the query cache, the way CloudTargetFooter does. */
function renderOpen(
  qc: ReturnType<typeof createDefaultQueryClient>,
  opts: {
    config?: CloudConfig | undefined;
    activeSandboxId?: string;
    stage?: Parameters<typeof cloudStateMeta>[1];
  } = {},
): string {
  const sb = qc.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread("th1")) ?? null;
  const usage = qc.getQueryData<CloudThreadUsage>(queryKeys.cloud.threadUsage("th1"));
  const cfg = "config" in opts ? opts.config : CONFIG;
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={NAV}>
        <CloudFooterSummary
          thread={THREAD}
          sandbox={sb}
          latestSandbox={usage?.latest}
          activeSandboxId={opts.activeSandboxId}
          state={cloudStateMeta(sb, opts.stage)}
          historyId={opts.activeSandboxId ?? sb?.id ?? usage?.latest?.id}
          config={cfg}
          branch={THREAD.branch}
          onSwitch={() => undefined}
          onClose={() => undefined}
        />
      </NavigationProvider>
    </CoreProvider>,
  );
}

beforeEach(() => {
  clearCloudMetricsBuffer();
});

describe("Cloud footer and popover", () => {
  test("awake popover shows size header, specs, live telemetry, owner menu, and never leaks provider/cost/request diagnostics", () => {
    const qc = createDefaultQueryClient();
    const first = sandbox("sbx_a", { busy: true });
    qc.setQueryData(queryKeys.auth.whoami(), OWNER);
    qc.setQueryData(queryKeys.cloud.thread("th1"), first);
    qc.setQueryData(queryKeys.cloud.metrics("sbx_a", "15m"), [
      sample(-15_000, 12, 0.4, 7.8),
      sample(-10_000, 28, 0.5, 7.8),
      sample(-5_000, 19, 0.5, 7.8),
    ]);

    const html = renderOpen(qc);
    expect(html).toContain("Large");
    expect(html).toContain("4 vCPU · 8 GB · 40 GB disk");
    expect(html).toContain("Running");
    expect(html).toContain(THREAD.branch!);
    expect(html).toContain('data-slot="footer-cloud-menu"');
    expect(html).toContain('data-slot="footer-cloud-metrics"');
    expect(html).toContain("CPU");
    expect(html).toContain("19%");
    expect(html).toContain("Memory");
    expect(html).toContain("0.5 of 8 GB");
    expect(html).toContain("Disk");
    expect(html).toContain("7.8 of 40 GB");
    expect(html).toContain('role="meter"');
    expect(html).toContain("Continue on a device…");
    expect(html).toContain("Open in Cloud history");
    for (const text of ["req_", "Request", "Running for", "This sandbox", "This thread", "E2B", "$0.03", "Ends"]) {
      expect(html).not.toContain(text);
    }

    // Idle still shows metrics when awake; Sleeping and Waking omit metrics completely.
    applyWorkspaceEventToQueryClient(qc, event({ ...first, busy: false }));
    const idleHtml = renderOpen(qc);
    expect(idleHtml).toContain("Idle");
    expect(idleHtml).toContain('data-slot="footer-cloud-metrics"');

    const killed = sandbox("sbx_a", { state: "killed", display: "ended" });
    applyWorkspaceEventToQueryClient(qc, event(killed));
    const sleepHtml = renderOpen(qc);
    expect(sleepHtml).toContain("Sleeping");
    expect(sleepHtml).not.toContain('data-slot="footer-cloud-metrics"');
    expect(sleepHtml).not.toContain('data-slot="footer-cloud-metrics-skeleton"');

    applyWorkspaceEventToQueryClient(qc, event(sandbox("sbx_b", { state: "creating", display: "starting" })));
    applyWorkspaceEventToQueryClient(qc, event(killed));
    const wakeHtml = renderOpen(qc);
    expect(wakeHtml).toContain("Waking");
    expect(wakeHtml).not.toContain('data-slot="footer-cloud-metrics"');
    expect(wakeHtml).not.toContain('data-slot="footer-cloud-metrics-skeleton"');
  });

  test("no disk line until the disk was measured: a sandbox never uses 0 GB (TON-425)", () => {
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.whoami(), OWNER);
    qc.setQueryData(queryKeys.cloud.thread("th1"), sandbox("sbx_new", { busy: true }));
    qc.setQueryData(queryKeys.cloud.metrics("sbx_new", "15m"), [sample(-5_000, 19, 0.5, 0)]);
    const html = renderOpen(qc);
    expect(html).toContain("0.5 of 8 GB");
    expect(html).not.toContain(">Disk<");
    expect(html).not.toContain('role="meter"');
  });

  test("the disk line names the folder where the provider counts only that one (TON-425)", () => {
    for (const [provider, label] of [["agent37", "Disk · /workspace"], ["e2b", "Disk"]] as const) {
      clearCloudMetricsBuffer();
      const qc = createDefaultQueryClient();
      qc.setQueryData(queryKeys.auth.whoami(), OWNER);
      qc.setQueryData(queryKeys.cloud.thread("th1"), sandbox("sbx_disk", { busy: true, provider }));
      qc.setQueryData(queryKeys.cloud.metrics("sbx_disk", "15m"), [sample(-5_000, 19)]);
      expect(renderOpen(qc)).toContain(`>${label}<`);
    }
  });

  test("omits metrics for non-owner viewers, when provider disables them, during sandbox switch, or when empty", () => {
    const qc = createDefaultQueryClient();
    const live = sandbox("sbx_nom", { busy: false });
    qc.setQueryData(queryKeys.cloud.thread("th1"), live);
    qc.setQueryData(queryKeys.cloud.metrics("sbx_nom", "15m"), [sample(-5_000, 1)]);

    // Non-owner member on a shared thread cannot fetch metrics (server returns 404).
    qc.setQueryData(queryKeys.auth.whoami(), { kind: "user", userId: "u_other", workspaceId: "ws", role: "member" } satisfies WhoAmI);
    const viewerHtml = renderOpen(qc);
    expect(viewerHtml).toContain("Idle");
    expect(viewerHtml).not.toContain('data-slot="footer-cloud-metrics"');
    expect(viewerHtml).not.toContain('data-slot="footer-cloud-metrics-skeleton"');

    // Owner sees metrics unless provider disables them, config hasn't loaded, or a newer sandbox superseded live.
    qc.setQueryData(queryKeys.auth.whoami(), OWNER);
    const disabledCfg: CloudConfig = {
      ...CONFIG,
      provider: { ...CONFIG.provider!, metrics: false },
    };
    expect(renderOpen(qc, { config: disabledCfg })).not.toContain('data-slot="footer-cloud-metrics"');
    expect(renderOpen(qc, { config: undefined })).not.toContain('data-slot="footer-cloud-metrics"');
    expect(renderOpen(qc, { activeSandboxId: "sbx_new", stage: "ready" })).not.toContain('data-slot="footer-cloud-metrics"');

    // Empty array after load quietly hides the section with no error text.
    qc.setQueryData(queryKeys.cloud.metrics("sbx_nom", "15m"), []);
    const emptyHtml = renderOpen(qc);
    expect(emptyHtml).not.toContain('data-slot="footer-cloud-metrics"');
    expect(emptyHtml).not.toContain('data-slot="footer-cloud-metrics-skeleton"');
    expect(emptyHtml.toLowerCase()).not.toContain("error");
  });

  test("shows a same-height telemetry skeleton for the owner while the first metrics sample is loading", () => {
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.whoami(), OWNER);
    qc.setQueryData(queryKeys.cloud.thread("th1"), sandbox("sbx_load", { busy: true }));
    const html = renderOpen(qc);
    expect(html).toContain('data-slot="footer-cloud-metrics-skeleton"');
  });

  test("omits disk progress bar when total disk capacity is unknown, and preserves custom sandbox size when sleeping", () => {
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.whoami(), OWNER);
    qc.setQueryData(queryKeys.cloud.thread("th1"), sandbox("sbx_nodisk", { size: "custom", vcpu: 2, memoryMb: 4096, diskMb: 0 }));
    qc.setQueryData(queryKeys.cloud.metrics("sbx_nodisk", "15m"), [
      { at: iso(-5_000), cpuCount: 2, cpuUsedPct: 8, memUsed: 0.5 * GIB, memTotal: 4 * GIB, diskUsed: 7.8 * GIB, diskTotal: 0 },
    ]);
    const html = renderOpen(qc);
    expect(html).toContain("7.8 GB");
    expect(html).not.toContain('role="meter"');

    // Sleeping thread with an XL latest sandbox keeps XL specs rather than falling back to workspace default Large.
    const qcSleep = createDefaultQueryClient();
    const xlEnded = sandbox("sbx_xl", { state: "killed", display: "ended", size: "xlarge", vcpu: 8, memoryMb: 16384, diskMb: 81920 });
    qcSleep.setQueryData(queryKeys.cloud.thread("th1"), null);
    qcSleep.setQueryData<CloudThreadUsage>(queryKeys.cloud.threadUsage("th1"), {
      sandboxes: 1, runs: 1, runSeconds: 60, costMicros: 0, showsCost: true, latest: xlEnded,
    });
    const sleepHtml = renderOpen(qcSleep);
    expect(sleepHtml).toContain("XL");
    expect(sleepHtml).toContain("8 vCPU · 16 GB · 80 GB disk");
  });

  test("falls back to Cloud title when size is unknown", () => {
    expect(cloudPopoverHardware(null, { sizes: [], defaultSize: "" })).toEqual({
      title: "Cloud",
      spec: "",
      memTotalBytes: 0,
      diskTotalBytes: 0,
    });
    expect(cloudPopoverHardware(sandbox("x", { size: "xlarge", vcpu: 8, memoryMb: 16384, diskMb: 81920 }), CONFIG)).toEqual({
      title: "XL",
      spec: "8 vCPU · 16 GB · 80 GB disk",
      memTotalBytes: 16 * GIB,
      diskTotalBytes: 80 * GIB,
    });
  });

  test("accumulates single-sample polls chronologically, prunes >15m stale points, deduplicates per second, and caps at 60", () => {
    let acc: CloudSandboxMetric[] = [];
    acc = mergeCloudMetrics(acc, [sample(-20 * 60_000, 99)]); // older than 15m once newer points arrive
    acc = mergeCloudMetrics(acc, [sample(-20_000, 5)]);
    acc = mergeCloudMetrics(acc, [sample(-15_000, 14)]);
    acc = mergeCloudMetrics(acc, [sample(-15_000, 18)]); // same second updates in place
    acc = mergeCloudMetrics(acc, [sample(-10_000, 9)]);
    expect(acc.map((s) => s.cpuUsedPct)).toEqual([5, 18, 9]);

    const many = Array.from({ length: 75 }, (_, i) => sample(-(75 - i) * 5_000, i));
    const capped = mergeCloudMetrics([], many, 60);
    expect(capped).toHaveLength(60);
    expect(capped[0]!.cpuUsedPct).toBe(15);
    expect(capped[59]!.cpuUsedPct).toBe(74);
  });

  test("formats GiB usage pairs cleanly, including tiny non-zero usage", () => {
    expect(formatGiBOf(0.5 * GIB, 8 * GIB)).toBe("0.5 of 8 GB");
    expect(formatGiBOf(0.5 * GIB, 15.6 * GIB)).toBe("0.5 of 15.6 GB");
    expect(formatGiBOf(7.8 * GIB, 40 * GIB)).toBe("7.8 of 40 GB");
    expect(formatGiBOf(2 * 1024 ** 2, 8 * GIB)).toBe("<0.01 of 8 GB");
  });

  test("the chip shows the state, never the branch, with a dot or loader only for activity", () => {
    for (const [label, sb] of [
      ["Idle", sandbox("a")], ["Running", sandbox("a", { busy: true })],
      ["Sleeping", null], ["Waking", sandbox("a", { display: "starting", state: "creating" })],
    ] as const) {
      const qc = createDefaultQueryClient();
      qc.setQueryData(queryKeys.cloud.thread("th1"), sb);
      const html = renderToStaticMarkup(
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <CloudTargetFooter thread={THREAD} />
        </CoreProvider>,
      );
      expect(html).toContain(`data-cloud-state="${label}"`);
      expect(html).not.toContain(THREAD.branch!);
      expect(html.includes('data-tone="running"')).toBe(label === "Running");
      expect(html.includes('data-slot="dot-grid-loader"')).toBe(label === "Waking");
    }
  });

  test("a new live sandbox replaces a cached one whose end was missed", () => {
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.cloud.thread("th1"), sandbox("sbx_a"));
    // The kill of sbx_a never arrived (reconnect); the next message started sbx_b.
    applyWorkspaceEventToQueryClient(qc, event(sandbox("sbx_b", { requestedAt: iso(-5_000) })));
    expect((qc.getQueryData(queryKeys.cloud.thread("th1")) as CloudSandbox).id).toBe("sbx_b");
  });

  test("shows the ⋯ menu when downloadable cloud changes exist even after the sandbox ended (offline)", () => {
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.cloud.thread("th1"), null);
    qc.setQueryData(queryKeys.cloud.threadChanges("th1"), {
      threadId: "th1",
      mode: "folder",
      hasChanges: true,
      downloadable: true,
    });
    const html = renderOpen(qc);
    expect(html).toContain("Sleeping");
    expect(html).toContain('data-slot="footer-cloud-menu"');
  });

  test("hides the ⋯ menu when sleeping and no cloud changes exist", () => {
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.cloud.thread("th1"), null);
    qc.setQueryData(queryKeys.cloud.threadChanges("th1"), {
      threadId: "th1",
      hasChanges: false,
      downloadable: false,
    });
    const html = renderOpen(qc);
    expect(html).toContain("Sleeping");
    expect(html).not.toContain('data-slot="footer-cloud-menu"');
  });
});
