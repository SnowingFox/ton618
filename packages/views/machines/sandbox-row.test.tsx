import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import type { MachineView } from "@ton618/core";
import { SandboxRow, SandboxRowSkeleton } from "./sandbox-row";

const NOW = Date.parse("2026-12-12T12:00:00Z");

const sandbox: MachineView = {
  id: "m1",
  workspaceId: "default",
  threadId: "t1",
  threadTitle: "Fix the login flow",
  nodeId: "machine-m1",
  name: "Fix the login flow",
  provider: "docker",
  size: "large",
  state: "ready",
  displayStatus: "idle",
  stateVersion: 1,
  generation: 2,
  desiredState: "ready",
  lastActiveAt: "2026-12-12T11:59:00Z",
  activeLeases: [],
  sleepsAtMs: NOW + 90_000,
  checkpoint: {
    id: "cp1",
    machineId: "m1",
    threadId: "t1",
    kind: "portable",
    generation: 2,
    reason: "sleep",
    sizeBytes: 5_138_022,
    fileCount: 12,
    status: "committed",
    createdAt: "2026-12-12T11:57:00Z",
  },
  createdAt: "2026-12-11T10:00:00Z",
  updatedAt: "2026-12-12T11:59:00Z",
};

describe("SandboxRow", () => {
  test("shows the thread, project, size, status, live sleep countdown and checkpoint, with no actions", () => {
    const html = renderToStaticMarkup(
      <SandboxRow
        machine={sandbox}
        size={{ id: "large", label: "Large", vcpu: 4, memoryGb: 16, diskGb: 64, machineMinutesPerMinute: 4, hourlyMicros: 400_000, minPlan: "lite", diskTier: "64" }}
        projectName="ton618"
        now={NOW}
        onOpen={() => {}}
      />,
    );
    expect(html).toContain("Fix the login flow");
    expect(html).toContain("ton618");
    expect(html).toContain("Large");
    expect(html).toContain("Idle");
    expect(html).toContain("Sleeps in");
    expect(html).toContain("Checkpoint 4.9 MB · 3m ago");
    // One clickable row; no Wake / Sleep / menu buttons inside it.
    expect(html.match(/<button/g)?.length).toBe(1);
    expect(html).not.toContain("Wake");
  });

  test("falls back to the sandbox name and says when there is no checkpoint", () => {
    const html = renderToStaticMarkup(
      <SandboxRow
        machine={{ ...sandbox, threadTitle: undefined, name: "Cloud sandbox", checkpoint: undefined }}
        now={NOW}
        onOpen={() => {}}
      />,
    );
    expect(html).toContain("Cloud sandbox");
    expect(html).toContain("No checkpoint");
  });

  test("the skeleton keeps the row's footprint", () => {
    const html = renderToStaticMarkup(<SandboxRowSkeleton />);
    expect(html).toContain('data-slot="sandbox-row-skeleton"');
    expect(html).toContain("px-4 py-3");
    expect(html).toContain("size-8");
  });
});
