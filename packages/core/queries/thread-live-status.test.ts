import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient, type QueryCacheNotifyEvent } from "@tanstack/react-query";
import type { FleetSummary } from "../protocol/fleet";
import type { Thread, ThreadDetail } from "../protocol/targets";
import { queryKeys } from "./keys";
import {
  countWorkingThreads,
  helloDisagreesWithDetail,
  isLiveStatusCacheEvent,
  isLiveStatusQueryKey,
  isThreadStatusWorking,
  readThreadLiveStatus,
  readThreadLiveStatuses,
} from "./thread-live-status";

/* TON-138: thread glyphs read a thread's current status; a socket hello re-syncs a detail
   that missed turn_started (hot reload, dropped socket). */

const thread = (status: Thread["status"]): Thread =>
  ({ id: "thr-1", code: "TH-1", title: "t", status }) as Thread;

describe("helloDisagreesWithDetail", () => {
  it("refetches when a turn is live but the detail shows none (missed turn_started)", () => {
    assert.equal(helloDisagreesWithDetail({ liveActive: false }, "turn-2"), true);
    assert.equal(helloDisagreesWithDetail({}, "turn-2"), true);
  });
  it("refetches when the detail still shows a turn that has ended", () => {
    assert.equal(helloDisagreesWithDetail({ liveActive: true, activeTurnId: "turn-1" }, undefined), true);
    assert.equal(helloDisagreesWithDetail({ liveActive: true, activeTurnId: "turn-1" }, ""), true);
  });
  it("refetches when another turn is live", () => {
    assert.equal(helloDisagreesWithDetail({ liveActive: true, activeTurnId: "turn-1" }, "turn-2"), true);
  });
  it("leaves an agreeing detail alone (no refetch storm on every reconnect)", () => {
    assert.equal(helloDisagreesWithDetail({ liveActive: true, activeTurnId: "turn-1" }, "turn-1"), false);
    assert.equal(helloDisagreesWithDetail({ liveActive: false }, undefined), false);
    assert.equal(helloDisagreesWithDetail(undefined, "turn-1"), false);
  });
});

describe("readThreadLiveStatus", () => {
  it("finds the thread in the detail, fleet, thread lists and captain lists", () => {
    const client = new QueryClient();
    client.setQueryData(queryKeys.captains.all, [{ ...thread("running"), isCaptain: true }]);
    assert.equal(readThreadLiveStatus(client, "thr-1"), "running");

    const client2 = new QueryClient();
    client2.setQueryData<FleetSummary>(queryKeys.fleet.summary(), {
      threads: [{ threadId: "thr-1", status: "awaiting_approval" }],
      captains: [],
    } as unknown as FleetSummary);
    assert.equal(readThreadLiveStatus(client2, "thr-1"), "awaiting_approval");

    const client3 = new QueryClient();
    client3.setQueryData<ThreadDetail>(queryKeys.threads.detail("thr-1"), {
      thread: thread("running"),
      liveActive: true,
    } as unknown as ThreadDetail);
    assert.equal(readThreadLiveStatus(client3, "thr-1"), "running");
    assert.equal(readThreadLiveStatus(client3, "other"), undefined);
  });

  it("a live turn whose saved status says idle still counts as running (hot-reload drain)", () => {
    const client = new QueryClient();
    client.setQueryData<FleetSummary>(queryKeys.fleet.summary(), {
      threads: [{ threadId: "thr-1", status: "idle", liveActive: true }],
      captains: [],
    } as unknown as FleetSummary);
    assert.equal(readThreadLiveStatus(client, "thr-1"), "running");

    const client2 = new QueryClient();
    client2.setQueryData<ThreadDetail>(queryKeys.threads.detail("thr-1"), {
      thread: thread("idle"),
      liveActive: true,
    } as unknown as ThreadDetail);
    assert.equal(readThreadLiveStatus(client2, "thr-1"), "running");
  });

  it("only running animates", () => {
    assert.equal(isThreadStatusWorking("running"), true);
    for (const s of ["idle", "awaiting_approval", "awaiting_plan", "error", "archived", undefined]) {
      assert.equal(isThreadStatusWorking(s), false);
    }
  });
});

describe("countWorkingThreads", () => {
  const row = (id: string, status: Thread["status"], archived = false) =>
    ({ id, status, archived }) as Pick<Thread, "id" | "status" | "archived">;

  it("counts crew working by live status, skipping archived threads", () => {
    const client = new QueryClient();
    client.setQueryData<FleetSummary>(queryKeys.fleet.summary(), {
      threads: [{ threadId: "b", status: "idle", liveActive: true }],
      captains: [],
    } as unknown as FleetSummary);
    const crew = [row("a", "running"), row("b", "idle"), row("c", "idle"), row("d", "running", true)];
    assert.equal(countWorkingThreads(client, crew), 2);
    assert.equal(countWorkingThreads(undefined, crew), 1);
    assert.equal(countWorkingThreads(client, []), 0);
  });
});

describe("readThreadLiveStatuses (TON-151: a flow's crew threads at once)", () => {
  it("returns the known statuses by id and leaves unknown threads out", () => {
    const client = new QueryClient();
    client.setQueryData<FleetSummary>(queryKeys.fleet.summary(), {
      threads: [
        { threadId: "a", status: "running" },
        { threadId: "b", status: "idle", liveActive: true },
        { threadId: "c", status: "idle" },
      ],
      captains: [],
    } as unknown as FleetSummary);
    const live = readThreadLiveStatuses(client, ["a", "b", "c", "unknown", "a", ""]);
    assert.deepEqual([...live.entries()].sort(), [
      ["a", "running"],
      ["b", "running"],
      ["c", "idle"],
    ]);
    assert.equal(readThreadLiveStatuses(undefined, ["a"]).size, 0);
  });
});

describe("QueryCache.subscribe filtering (TON-307)", () => {
  it("matches only live-status query keys and scopes thread detail keys to watched ids", () => {
    assert.equal(isLiveStatusQueryKey(queryKeys.threads.list(), "thr-1"), true);
    assert.equal(isLiveStatusQueryKey(queryKeys.threads.sideThreads("thr-p"), "thr-1"), true);
    assert.equal(isLiveStatusQueryKey(queryKeys.threads.detail("thr-1"), "thr-1"), true);
    assert.equal(isLiveStatusQueryKey(queryKeys.threads.detail("thr-2"), "thr-1"), false);
    assert.equal(
      isLiveStatusQueryKey(queryKeys.threads.detail("thr-2"), new Set(["thr-1", "thr-2"])),
      true,
    );
    assert.equal(isLiveStatusQueryKey(queryKeys.fleet.summary(), "thr-1"), true);
    assert.equal(isLiveStatusQueryKey(queryKeys.captains.all, "thr-1"), true);
    assert.equal(isLiveStatusQueryKey(queryKeys.captains.crew("cap-1"), "thr-1"), true);

    // Unrelated query keys (including non-status sub-keys under threads/captains) are ignored.
    assert.equal(isLiveStatusQueryKey(queryKeys.threads.git("thr-1"), "thr-1"), false);
    assert.equal(isLiveStatusQueryKey(queryKeys.threads.context("thr-1"), "thr-1"), false);
    assert.equal(isLiveStatusQueryKey(queryKeys.threads.prs("thr-1"), "thr-1"), false);
    assert.equal(isLiveStatusQueryKey(queryKeys.captains.crewUsage("cap-1"), "thr-1"), false);
    assert.equal(isLiveStatusQueryKey(queryKeys.projects.all, "thr-1"), false);
    assert.equal(isLiveStatusQueryKey(queryKeys.issues.list(), "thr-1"), false);
    assert.equal(isLiveStatusQueryKey(queryKeys.drive.summary("cap-1"), "thr-1"), false);
  });

  it("ignores observer lifecycle events, empty added queries, and non-data actions", () => {
    const client = new QueryClient();
    const events: QueryCacheNotifyEvent[] = [];
    const unsub = client.getQueryCache().subscribe((ev) => {
      events.push(ev);
    });

    // Unrelated query update.
    client.setQueryData(queryKeys.projects.all, [{ id: "p1" }]);
    // Another thread's detail update.
    client.setQueryData<ThreadDetail>(queryKeys.threads.detail("thr-other"), {
      thread: { ...thread("running"), id: "thr-other" },
    } as unknown as ThreadDetail);
    // Invalidate & observer-style events should not trigger live-status changes.
    void client.invalidateQueries({ queryKey: queryKeys.threads.detail("thr-1") });

    assert.equal(
      events.some((ev) => isLiveStatusCacheEvent(ev, "thr-1")),
      false,
    );

    // Synthetic observerAdded / empty added events (which fire during render) are ignored.
    const detailQuery = client.getQueryCache().build(client, {
      queryKey: queryKeys.threads.detail("thr-1"),
    });
    assert.equal(
      isLiveStatusCacheEvent(
        { type: "observerAdded", query: detailQuery, observer: {} as never },
        "thr-1",
      ),
      false,
    );
    assert.equal(
      isLiveStatusCacheEvent({ type: "added", query: detailQuery }, "thr-1"),
      false,
    );

    // Updating the watched thread's detail DOES match.
    events.length = 0;
    client.setQueryData<ThreadDetail>(queryKeys.threads.detail("thr-1"), {
      thread: thread("running"),
      liveActive: true,
    } as unknown as ThreadDetail);
    assert.equal(
      events.some((ev) => isLiveStatusCacheEvent(ev, "thr-1")),
      true,
    );

    // Removing the watched query DOES match.
    events.length = 0;
    client.removeQueries({ queryKey: queryKeys.threads.detail("thr-1") });
    assert.equal(
      events.some((ev) => isLiveStatusCacheEvent(ev, "thr-1")),
      true,
    );
    unsub();
  });
});
