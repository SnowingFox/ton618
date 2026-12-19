import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  queryKeys,
  type CloudConfig,
  type CloudSandbox,
  type CloudThreadUsage,
  type PlatformAdapter,
  type Thread,
} from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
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

const NOW = Date.parse("2026-12-19T10:00:00Z");
const iso = (msFromNow: number) => new Date(NOW + msFromNow).toISOString();
const THREAD = { id: "th1", title: "Cloud thread", runOn: "cloud", branch: "ton618/cloud-35hdpo" } as Thread;
const CONFIG: CloudConfig = {
  enabled: true,
  sizes: [{ id: "large", label: "Large", vcpu: 4, memoryMb: 8192, diskMb: 40960 }],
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
    provider: "e2b",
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

function event(sb: CloudSandbox) {
  return { workspaceId: "ws", type: "cloud_sandbox.updated", threadId: sb.threadId, sandbox: sb } as never;
}

/** Render the open popover's summary from the query cache, the way CloudTargetFooter does. */
function renderOpen(qc: ReturnType<typeof createDefaultQueryClient>): string {
  const sb = qc.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread("th1")) ?? null;
  const usage = qc.getQueryData<CloudThreadUsage>(queryKeys.cloud.threadUsage("th1"));
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={NAV}>
        <CloudFooterSummary
          thread={THREAD}
          sandbox={sb}
          state={cloudStateMeta(sb)}
          historyId={sb?.id ?? usage?.latest?.id}
          config={CONFIG}
          branch={THREAD.branch}
          onSwitch={() => undefined}
          onClose={() => undefined}
        />
      </NavigationProvider>
    </CoreProvider>,
  );
}

describe("Cloud footer and popover", () => {
  test("the summary follows the current sandbox without leaking diagnostics", () => {
    const qc = createDefaultQueryClient();
    const first = sandbox("sbx_a");
    qc.setQueryData(queryKeys.cloud.thread("th1"), first);
    const html = renderOpen(qc);
    expect(html).toContain("Idle");
    expect(html).toContain(THREAD.branch!);
    expect(html).toContain("Open in Cloud history");
    expect(html).toContain("Continue on a device…");
    for (const text of ["req_", "Request", "Running for", "This sandbox", "This thread", "E2B", "vCPU", "$0.03", "Ends"]) {
      expect(html).not.toContain(text);
    }
    applyWorkspaceEventToQueryClient(qc, event({ ...first, busy: true }));
    expect(renderOpen(qc)).toContain("Running");
    const killed = sandbox("sbx_a", { state: "killed", display: "ended" });
    applyWorkspaceEventToQueryClient(qc, event(killed));
    expect(renderOpen(qc)).toContain("Sleeping");
    applyWorkspaceEventToQueryClient(qc, event(sandbox("sbx_b", { state: "creating", display: "starting" })));
    applyWorkspaceEventToQueryClient(qc, event(killed));
    expect(renderOpen(qc)).toContain("Waking");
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
