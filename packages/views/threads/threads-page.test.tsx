import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, queryKeys, useCore, type PlatformAdapter, type Thread } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ThreadsListPage } from "./threads-page";
import { threadsQueryParams } from "./threads-page-model";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function makeThread(overrides: Partial<Thread> & { id: string; title: string }): Thread {
  return {
    targetId: "local",
    cwd: "/w",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "default",
    effort: "high",
    status: "idle",
    createdAt: "2026-12-14T08:00:00Z",
    updatedAt: "2026-12-14T08:00:00Z",
    lastActivityAt: "2026-12-14T08:00:00Z",
    ...overrides,
  };
}

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function render(url: string, entries: Array<[readonly unknown[], unknown]> = []): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[url]}>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={entries} />
            <ThreadsListPage />
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const ME = { kind: "user", workspaceId: "ws", userId: "u-me", signedIn: true };

describe("ThreadsListPage", () => {
  test("shows a skeleton (header + rows), never an empty pop-in, while loading", () => {
    const html = render("/threads");
    expect(html).toContain('data-slot="threads-page-loading"');
    expect(html.split('data-slot="threads-page-row-skeleton"').length - 1).toBe(5);
    expect(html).not.toContain("No threads");
  });

  test("My threads is the default view with an implicit Participant · Me chip", () => {
    const html = render("/threads", [
      [queryKeys.auth.me(), ME],
      [queryKeys.threads.list(threadsQueryParams("mine", {})), [makeThread({ id: "a", title: "Mine", createdByUserId: "u-me" })]],
    ]);
    expect(html).toContain('aria-selected="true"');
    expect(html).toContain("My threads");
    expect(html).toContain("Participant");
    expect(html).toContain(">Me<");
    expect(html).toContain("Mine");
  });

  test("My view drops a teammate's thread a realtime patch slipped into the cache", () => {
    const html = render("/threads", [
      [queryKeys.auth.me(), ME],
      [
        queryKeys.threads.list(threadsQueryParams("mine", {})),
        [
          makeThread({ id: "a", title: "Mine", createdByUserId: "u-me" }),
          makeThread({ id: "b", title: "Teammate", createdByUserId: "u-mate" }),
        ],
      ],
    ]);
    expect(html).toContain("Mine");
    expect(html).not.toContain("Teammate");
  });

  test("All threads groups captains, threads and crew; every group starts open", () => {
    const html = render("/threads?view=all", [
      [queryKeys.auth.me(), ME],
      [
        queryKeys.threads.list(threadsQueryParams("all", {})),
        [
          makeThread({ id: "cap", title: "Captain One", isCaptain: true }),
          makeThread({ id: "t1", title: "Teammate work", createdByUserId: "u-mate", code: "TH-7" }),
          makeThread({ id: "c1", title: "Crew task", captainId: "cap", crewOfCaptain: true }),
        ],
      ],
    ]);
    expect(html).toContain("Captains");
    expect(html).toContain("Teammate work");
    expect(html).toContain("TH-7");
    expect(html).toContain("Crew");
    // Crew opens like Captains and Threads (owner, 2026-12-16).
    expect(html).toContain("Crew task");
    // The only chip on All threads is the default "Automations are Hidden" (TON-168).
    expect(html.match(/data-slot="threads-filter-chip"/g)?.length).toBe(1);
    expect(html).toContain('data-flip-key="chip:automations"');
  });

  test("a thread row's icon says where it runs: a device or the cloud", () => {
    const html = render("/threads?view=all", [
      [queryKeys.auth.me(), ME],
      [
        queryKeys.targets.all,
        [
          { id: "local", kind: "local", name: "MacBook Pro" },
          { id: "vm", kind: "ssh", name: "Cloud box", machineId: "m-1" },
        ],
      ],
      [
        queryKeys.threads.list(threadsQueryParams("all", {})),
        [
          makeThread({ id: "t-dev", title: "On my Mac", targetId: "local" }),
          makeThread({ id: "t-cloud", title: "On a cloud machine", targetId: "vm" }),
        ],
      ],
    ]);
    expect(html.split('aria-label="Device"').length - 1).toBe(1);
    expect(html.split('aria-label="Cloud machine"').length - 1).toBe(1);
    expect(html).not.toContain("lucide-message-square");
  });

  test("an empty filtered list says so quietly and offers Clear filters", () => {
    const html = render("/threads?view=all&status=error", [
      [queryKeys.auth.me(), ME],
      [queryKeys.threads.list(threadsQueryParams("all", { status: "error" })), [makeThread({ id: "a", title: "Idle one" })]],
    ]);
    expect(html).toContain("No threads match");
    expect(html).toContain("Clear filters");
  });
});
