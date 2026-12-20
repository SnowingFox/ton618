import { describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  useThreadLiveStatus,
  useWorkingThreadCount,
  type PlatformAdapter,
  type Thread,
  type ThreadDetail,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

describe("Filtered QueryCache subscription hooks (TON-307)", () => {
  test("useThreadLiveStatus and useWorkingThreadCount ignore unrelated cache traffic and react to watched thread updates", () => {
    const qc = createDefaultQueryClient();
    const watchedThreads = [
      { id: "thr-1", status: "idle" as const, archived: false },
      { id: "thr-2", status: "idle" as const, archived: false },
    ];

    let statusRenders = 0;
    let countRenders = 0;
    let latestStatus: string | undefined;
    let latestCount = -1;

    function StatusProbe() {
      statusRenders += 1;
      latestStatus = useThreadLiveStatus("thr-1", "idle");
      return null;
    }

    function CountProbe() {
      countRenders += 1;
      latestCount = useWorkingThreadCount(watchedThreads);
      return null;
    }

    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
        <StatusProbe />
        <CountProbe />
      </CoreProvider>,
    );

    const initialStatusRenders = statusRenders;
    const initialCountRenders = countRenders;
    expect(latestStatus).toBe("idle");
    expect(latestCount).toBe(0);

    // Blast unrelated query keys and another thread's detail key: zero re-renders!
    flushSync(() => {
      qc.setQueryData(queryKeys.projects.all, [{ id: "p1" }]);
      qc.setQueryData(queryKeys.issues.list(), [{ id: "iss-1" }]);
      qc.setQueryData(queryKeys.threads.git("thr-1"), { dirty: true });
      qc.setQueryData<ThreadDetail>(queryKeys.threads.detail("thr-unrelated"), {
        thread: { id: "thr-unrelated", status: "running" } as Thread,
        liveActive: true,
      } as ThreadDetail);
    });

    expect(statusRenders).toBe(initialStatusRenders);
    expect(countRenders).toBe(initialCountRenders);

    // Updating the watched thread's detail updates both hooks immediately.
    flushSync(() => {
      qc.setQueryData<ThreadDetail>(queryKeys.threads.detail("thr-1"), {
        thread: { id: "thr-1", status: "running" } as Thread,
        liveActive: true,
      } as ThreadDetail);
    });

    expect(latestStatus).toBe("running");
    expect(latestCount).toBe(1);

    root.unmount();
  });
});
