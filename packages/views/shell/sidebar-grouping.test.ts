import { describe, expect, test } from "bun:test";
import type { Project, Thread } from "@ton618/core";
import {
  NO_PROJECT_GROUP_KEY,
  NO_PROJECT_GROUP_LABEL,
  groupSidebarThreads,
} from "./sidebar-grouping";

function makeProject(overrides: Partial<Project> & { id: string; name: string }): Project {
  return {
    targetId: "local",
    cwd: `/Users/dev/${overrides.name}`,
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
    ...overrides,
  };
}

function makeThread(
  overrides: Partial<Thread> & { id: string; title: string; lastActivityAt: string },
): Thread {
  return {
    targetId: "local",
    cwd: "/Users/dev/ton618",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "default",
    effort: "high",
    status: "idle",
    createdAt: overrides.lastActivityAt,
    updatedAt: overrides.lastActivityAt,
    ...overrides,
  };
}

describe("groupSidebarThreads", () => {
  const ton618 = makeProject({ id: "proj-ton", name: "ton618" });
  const arch = makeProject({ id: "proj-arch", name: "arch" });
  const archivedProject = makeProject({
    id: "proj-old",
    name: "legacy",
    archived: true,
  });

  test("groups threads by project ordered by latest activity and keeps No Project last", () => {
    const threads: Thread[] = [
      makeThread({
        id: "t-no-proj-newest",
        title: "Scratchpad",
        lastActivityAt: "2026-12-10T12:30:00Z",
      }),
      makeThread({
        id: "t-arch-1",
        title: "Arch work",
        projectId: arch.id,
        lastActivityAt: "2026-12-10T11:00:00Z",
      }),
      makeThread({
        id: "t-ton-older",
        title: "Older ton618",
        projectId: ton618.id,
        lastActivityAt: "2026-12-10T10:00:00Z",
      }),
      makeThread({
        id: "t-ton-newer",
        title: "Newer ton618",
        projectId: ton618.id,
        lastActivityAt: "2026-12-10T12:00:00Z",
      }),
    ];

    const result = groupSidebarThreads(threads, [arch, ton618]);

    expect(result.pinned).toEqual([]);
    expect(result.totalUnpinned).toBe(4);
    expect(result.groups.map((g) => g.label)).toEqual([
      "ton618",
      "arch",
      NO_PROJECT_GROUP_LABEL,
    ]);
    expect(result.groups[0]?.threads.map((t) => t.id)).toEqual([
      "t-ton-newer",
      "t-ton-older",
    ]);
    expect(result.groups[2]?.key).toBe(NO_PROJECT_GROUP_KEY);
    expect(result.groups[2]?.isNoProject).toBe(true);
    expect(result.groups[2]?.project).toBeNull();
  });

  test("separates pinned threads and excludes archived threads, captains, and captain crew", () => {
    const threads: Thread[] = [
      makeThread({
        id: "cap-1",
        title: "Atlas",
        isCaptain: true,
        lastActivityAt: "2026-12-10T12:00:00Z",
      }),
      makeThread({
        id: "crew-1",
        title: "Atlas crew member",
        captainId: "cap-1",
        projectId: ton618.id,
        lastActivityAt: "2026-12-10T11:50:00Z",
      }),
      makeThread({
        id: "archived-1",
        title: "Old archived",
        projectId: ton618.id,
        archived: true,
        lastActivityAt: "2026-12-10T11:40:00Z",
      }),
      makeThread({
        id: "pinned-old",
        title: "Pinned old",
        projectId: ton618.id,
        pinned: true,
        lastActivityAt: "2026-12-10T09:00:00Z",
      }),
      makeThread({
        id: "pinned-new",
        title: "Pinned new",
        pinned: true,
        lastActivityAt: "2026-12-10T11:00:00Z",
      }),
      makeThread({
        id: "normal-1",
        title: "Normal thread",
        projectId: ton618.id,
        lastActivityAt: "2026-12-10T10:00:00Z",
      }),
    ];

    const result = groupSidebarThreads(threads, [ton618]);

    expect(result.pinned.map((t) => t.id)).toEqual(["pinned-new", "pinned-old"]);
    expect(result.groups).toHaveLength(1);
    expect(result.groups[0]?.threads.map((t) => t.id)).toEqual(["normal-1"]);
  });

  test("routes threads with missing or archived projectId into No Project", () => {
    const threads: Thread[] = [
      makeThread({
        id: "t-deleted-proj",
        title: "Deleted project thread",
        projectId: "proj-does-not-exist",
        lastActivityAt: "2026-12-10T12:00:00Z",
      }),
      makeThread({
        id: "t-archived-proj",
        title: "Archived project thread",
        projectId: archivedProject.id,
        lastActivityAt: "2026-12-10T11:00:00Z",
      }),
    ];

    const result = groupSidebarThreads(threads, [ton618, archivedProject]);

    expect(result.groups).toHaveLength(1);
    expect(result.groups[0]?.isNoProject).toBe(true);
    expect(result.groups[0]?.threads.map((t) => t.id)).toEqual([
      "t-deleted-proj",
      "t-archived-proj",
    ]);
  });

  test("omits projects with zero matching threads and computes group status counts", () => {
    const threads: Thread[] = [
      makeThread({
        id: "t-running",
        title: "Running",
        projectId: ton618.id,
        status: "running",
        lastActivityAt: "2026-12-10T12:00:00Z",
      }),
      makeThread({
        id: "t-approval",
        title: "Approval",
        projectId: ton618.id,
        status: "awaiting_approval",
        lastActivityAt: "2026-12-10T11:50:00Z",
      }),
      makeThread({
        id: "t-question",
        title: "Question",
        projectId: ton618.id,
        status: "awaiting_question",
        lastActivityAt: "2026-12-10T11:40:00Z",
      }),
      makeThread({
        id: "t-error",
        title: "Error",
        projectId: ton618.id,
        status: "error",
        lastActivityAt: "2026-12-10T11:30:00Z",
      }),
    ];

    const result = groupSidebarThreads(threads, [ton618, arch]);

    expect(result.groups).toHaveLength(1);
    expect(result.groups[0]?.key).toBe(ton618.id);
    expect(result.groups[0]?.workingCount).toBe(1);
    expect(result.groups[0]?.needsYouCount).toBe(2);
    expect(result.groups[0]?.errorCount).toBe(1);
  });

  test("breaks equal-activity project ties alphabetically", () => {
    const beta = makeProject({ id: "p-beta", name: "Beta" });
    const alpha = makeProject({ id: "p-alpha", name: "alpha" });
    const sameTime = "2026-12-10T12:00:00Z";

    const result = groupSidebarThreads(
      [
        makeThread({ id: "t1", title: "B", projectId: beta.id, lastActivityAt: sameTime }),
        makeThread({ id: "t2", title: "A", projectId: alpha.id, lastActivityAt: sameTime }),
      ],
      [beta, alpha],
    );

    expect(result.groups.map((g) => g.label)).toEqual(["alpha", "Beta"]);
  });

  test("sorts pinned projects above unpinned projects while keeping No Project last", () => {
    const result = groupSidebarThreads(
      [
        makeThread({ id: "t-ton", title: "Ton", projectId: ton618.id, lastActivityAt: "2026-12-10T12:00:00Z" }),
        makeThread({ id: "t-arch", title: "Arch", projectId: arch.id, lastActivityAt: "2026-12-10T09:00:00Z" }),
        makeThread({ id: "t-none", title: "None", lastActivityAt: "2026-12-10T13:00:00Z" }),
      ],
      [ton618, arch],
      new Set([arch.id]),
    );

    expect(result.groups.map((g) => g.label)).toEqual([
      "arch",
      "ton618",
      NO_PROJECT_GROUP_LABEL,
    ]);
  });
});
