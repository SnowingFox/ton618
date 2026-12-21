import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, type PlatformAdapter, type ThreadWaiting } from "@ton618/core";
import { ActivityPanel, ActivityPills, activityDockState, summarizeActivity, type ActivitySummary } from "./activity-tray";
import { ThreadReadOnlyContext } from "./thread-read-only";
import type { ThreadTaskEntry } from "./transcript-model";

const noop = () => undefined;
const platform: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: noop,
};
const now = Date.parse("2026-12-21T10:00:00Z");
const waiting: ThreadWaiting = {
  wakeupId: "alarm", source: "timer", until: "2026-12-21T10:30:00Z", reason: "Reminder you set",
};
const tasks: ThreadTaskEntry[] = (["subagent", "shell"] as const).map((kind, seq) => ({
  turnId: "turn", blockId: kind, seq,
  task: { kind, status: "running", taskId: kind, title: "Check " + kind, startedAt: new Date(now).toISOString() },
}));

function pill(summary: ActivitySummary) {
  return renderToStaticMarkup(<ActivityPills summary={summary} tab={null} onTabChange={noop} />);
}

function drawer(summary: ActivitySummary, readOnly = false) {
  return renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <ThreadReadOnlyContext.Provider value={readOnly}>
        <ActivityPanel threadId="thread" summary={summary} tab="all" onTabChange={noop} />
      </ThreadReadOnlyContext.Provider>
    </CoreProvider>,
  );
}

describe("Thread activity", () => {
  test("a wake-up alone opens the drawer and stopping the last wake-up clears both surfaces", () => {
    const summary = summarizeActivity([], { status: "idle", waiting }, now);
    expect(activityDockState(summary, null)).toEqual({ pill: true, visible: false });
    expect(pill(summary)).toContain("Waiting until");
    expect(activityDockState(summary, "all")).toEqual({ pill: false, visible: true });
    const html = drawer(summary);
    expect(html).toContain("Reminder you set");
    expect(html).toContain('data-slot="waiting-stop"');
    expect(html).not.toContain("No active work");
    expect(drawer(summary, true)).not.toContain('data-slot="waiting-stop"');
    const stopped = summarizeActivity([], { status: "idle" }, now);
    expect(activityDockState(stopped, "all")).toEqual({ pill: false, visible: false });
    expect(pill(stopped)).toBe("");
  });

  test("running shells and subagents share one pill with the reminder and survive Stop", () => {
    const both = summarizeActivity(tasks, { status: "running", waiting }, now);
    expect(pill(both)).toContain("2 running · Waiting until");
    expect(both.waitingCount).toBe(0);
    const html = drawer(both);
    for (const text of ["Subagents", "Shell", "Running", "Reminder you set"]) expect(html).toContain(text);
    const active = summarizeActivity(tasks, { status: "running" }, now);
    expect(activityDockState(active, "all").visible).toBe(true);
    expect(pill(active)).toContain("2 running");
    expect(pill(active)).not.toContain("Waiting until");
    expect(drawer(active)).not.toContain("waiting-line");
  });

  test("a future reminder remains available during a foreground turn until it fires", () => {
    const running = { status: "running", waiting } as const;
    expect(summarizeActivity([], running, now).wakeup).toBe(waiting);
    const justFired = Date.parse(waiting.until) + 1000;
    expect(summarizeActivity(tasks, running, justFired).wakeup).toBeUndefined();
    expect(summarizeActivity([], { status: "idle", waiting }, justFired).wakeup).toBe(waiting);
  });

  test("invalid and expired dates cannot leave an idle pill behind", () => {
    for (const until of ["", "invalid", "2026-12-21T09:58:00Z"]) {
      expect(pill(summarizeActivity([], { status: "idle", waiting: { ...waiting, until } }, now))).toBe("");
    }
  });
});
