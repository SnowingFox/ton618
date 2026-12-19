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
import { cloudFooterRows } from "../cloud/cloud-model";
import { CloudFooterSummary, CloudTargetFooter, cloudFooterSegments } from "./cloud-footer";

// TON-209 (owner: 「这个我发现重新激活 sandbox 这里并不好更新哎」): the Cloud popover follows the
// thread's current sandbox from cloud_sandbox.updated events, ticks, says when a sandbox ended
// and switches to the next one without a reload.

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
function renderOpen(qc: ReturnType<typeof createDefaultQueryClient>, now: number): string {
  const sb = qc.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread("th1")) ?? null;
  const usage = qc.getQueryData<CloudThreadUsage>(queryKeys.cloud.threadUsage("th1"));
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={NAV}>
        <CloudFooterSummary
          thread={THREAD}
          sandbox={sb}
          usage={usage}
          config={CONFIG}
          branch={THREAD.branch}
          now={now}
          onSwitch={() => undefined}
          onClose={() => undefined}
        />
      </NavigationProvider>
    </CoreProvider>,
  );
}

function rowsOf(html: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const m of html.matchAll(/data-row="([a-z]+)"[^>]*><dt[^>]*>([^<]*)<\/dt><dd[^>]*>([\s\S]*?)<\/dd>/g)) {
    out[m[1]!] = m[3]!.replace(/<[^>]+>/g, "").trim();
  }
  return out;
}

describe("Cloud popover follows the thread's current sandbox (TON-209)", () => {
  test("switches sandboxes under an open popover without a reload", () => {
    const qc = createDefaultQueryClient();
    const first = sandbox("sbx_a");
    qc.setQueryData(queryKeys.cloud.thread("th1"), first);
    qc.setQueryData<CloudThreadUsage>(queryKeys.cloud.threadUsage("th1"), {
      sandboxes: 1, runs: 1, runSeconds: 334, costMicros: 30_000, showsCost: true, latest: first,
    });
    let html = renderOpen(qc, NOW);
    expect(html).toContain('data-sandbox-id="sbx_a"');
    expect(rowsOf(html).ends).toBe("in 3m");

    // The keep-alive moves the deadline: "Ends" follows the event.
    applyWorkspaceEventToQueryClient(qc, event({ ...first, expiresAt: iso(290_000) }));
    expect(rowsOf(renderOpen(qc, NOW)).ends).toBe("in 5m");

    // Idle kill: "Ended · idle timeout", the next message starts a new one.
    const killed = { ...first, state: "killed", display: "ended", endReason: "idle", endedAt: iso(-1_000), expiresAt: undefined } as CloudSandbox;
    applyWorkspaceEventToQueryClient(qc, event(killed));
    expect(qc.getQueryData(queryKeys.cloud.thread("th1"))).toBeNull();
    html = renderOpen(qc, NOW);
    const ended = rowsOf(html);
    expect(ended.ended).toContain("idle timeout");
    expect(ended.next).toBe("starts a new one");
    expect(html).toContain('data-sandbox-id="sbx_a"');

    // The next message starts a new sandbox: the popover switches to it (id, request, 1 run).
    const second = sandbox("sbx_b", { requestedAt: iso(-5_000), startedAt: iso(-4_000), lastRunningAt: iso(-4_000), meteredAt: iso(-4_000), runSeconds: 0, costMicros: 0, expiresAt: iso(300_000) });
    applyWorkspaceEventToQueryClient(qc, event(second));
    html = renderOpen(qc, NOW);
    expect(html).toContain('data-sandbox-id="sbx_b"');
    expect(html).toContain("req_sbx_b".slice(0, 8));
    const rows = rowsOf(html);
    expect(rows.running).toBeDefined();
    expect(rows.ended).toBeUndefined();

    // A late event about the old sandbox never overwrites the new one.
    applyWorkspaceEventToQueryClient(qc, event({ ...killed, costMicros: 31_000 }));
    expect((qc.getQueryData(queryKeys.cloud.thread("th1")) as CloudSandbox).id).toBe("sbx_b");
  });

  test("a new live sandbox replaces a cached one whose end was missed", () => {
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.cloud.thread("th1"), sandbox("sbx_a"));
    // The kill of sbx_a never arrived (reconnect); the next message started sbx_b.
    applyWorkspaceEventToQueryClient(qc, event(sandbox("sbx_b", { requestedAt: iso(-5_000) })));
    expect((qc.getQueryData(queryKeys.cloud.thread("th1")) as CloudSandbox).id).toBe("sbx_b");
  });

  test("Running for ticks and This thread sums every sandbox", () => {
    const live = sandbox("sbx_c");
    const rowsAt = (now: number) =>
      cloudFooterRows({ live, usage: { sandboxes: 3, costMicros: 90_000, showsCost: true }, idleAction: "kill", idleAfterSeconds: 300, now });
    const a = rowsAt(NOW).find((r) => r.key === "running")!.ms!;
    const b = rowsAt(NOW + 5_000).find((r) => r.key === "running")!.ms!;
    expect(b - a).toBe(5_000);
    const thread = rowsAt(NOW).find((r) => r.key === "thread")!;
    expect(thread.text).toBe("3 sandboxes · $0.09");
    // Busy (a turn holds it): the idle clock starts after the turn.
    const busy = cloudFooterRows({ live: { ...live, busy: true }, idleAction: "kill", idleAfterSeconds: 300, now: NOW });
    expect(busy.find((r) => r.key === "ends")!.text).toBe("5m idle after this turn");
    // Viewers: no cost on the thread row.
    const viewer = cloudFooterRows({ live, usage: { sandboxes: 2, costMicros: 0, showsCost: false }, now: NOW });
    expect(viewer.find((r) => r.key === "thread")!.text).toBe("2 sandboxes");
  });

  test("cloudFooterSegments drops empty state or branch segments so adjacent middots never render", () => {
    expect(
      cloudFooterSegments({ state: null, branch: "ton618/ton-219-right-pane" }).map((s) => s.label),
    ).toEqual(["Cloud", "ton618/ton-219-right-pane"]);

    expect(
      cloudFooterSegments({ state: { label: "   ", live: false }, branch: "main" }).map((s) => s.label),
    ).toEqual(["Cloud", "main"]);

    expect(
      cloudFooterSegments({ state: { label: undefined, live: false }, branch: "main" }).map((s) => s.label),
    ).toEqual(["Cloud", "main"]);

    expect(
      cloudFooterSegments({ state: { label: "Running", live: false }, branch: "main" }).map((s) => s.label),
    ).toEqual(["Cloud", "Running", "main"]);

    expect(
      cloudFooterSegments({ state: { label: "Starting…", live: true }, branch: "  " }).map((s) => s.label),
    ).toEqual(["Cloud", "Starting…"]);

    expect(
      cloudFooterSegments({ state: null, failedStage: true, branch: "main" }).map((s) => s.label),
    ).toEqual(["Cloud", "Couldn't start", "main"]);

    // Rendered CloudTargetFooter omits empty state segment even when sandbox lacks `display`.
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.cloud.thread("th1"), {
      id: "sbx_nodisplay",
      threadId: "th1",
      state: "running",
    } as unknown as CloudSandbox);
    const html = renderToStaticMarkup(
      <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
        <NavigationProvider adapter={NAV}>
          <CloudTargetFooter thread={THREAD} branch="ton618/ton-219-right-pane" />
        </NavigationProvider>
      </CoreProvider>,
    );
    const text = html.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ").trim();
    expect(text).toBe("Cloud · ton618/ton-219-right-pane");
    expect(text).not.toContain("· ·");
  });
});
