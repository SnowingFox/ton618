import { describe, expect, test } from "bun:test";
import type { Project, Thread } from "@ton618/core";
import {
  NO_PROJECT_GROUP_KEY,
  NO_PROJECT_GROUP_LABEL,
  computeProjectMove,
  filterUserThreads,
  groupSidebarThreads,
  groupThreadsByBranch,
  isBotOwnedThread,
  isLinkedWorktree,
  isSidebarGroupCollapsed,
  SIDEBAR_BRANCH_LIMIT,
  SIDEBAR_IDLE_COLLAPSE_MS,
  SIDEBAR_STALE_BRANCH_MS,
  sortProjectsStable,
  visibleSidebarBranches,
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

  test("groups threads by project in stable project order (not activity) and keeps No Project last", () => {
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

    const result = groupSidebarThreads(threads, [
      { ...arch, sortOrder: 1 },
      { ...ton618, sortOrder: 2 },
    ]);

    expect(result.pinned).toEqual([]);
    expect(result.totalUnpinned).toBe(4);
    // ton618 has the most recent thread, but arch is first by sortOrder.
    expect(result.groups.map((g) => g.label)).toEqual([
      "arch",
      "ton618",
      NO_PROJECT_GROUP_LABEL,
    ]);
    expect(result.groups[1]?.threads.map((t) => t.id)).toEqual([
      "t-ton-newer",
      "t-ton-older",
    ]);
    expect(result.groups[2]?.key).toBe(NO_PROJECT_GROUP_KEY);
    expect(result.groups[2]?.label).toBe("Conversations");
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
        crewOfCaptain: true,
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

  test("excludes crew of archived, deleted or unloaded captains (bot sessions stay with the bot)", () => {
    const threads: Thread[] = [
      // Captain is archived: neither it nor its crew show in the user's groups.
      makeThread({
        id: "cap-archived",
        title: "Old bot",
        isCaptain: true,
        archived: true,
        lastActivityAt: "2026-12-10T12:00:00Z",
      }),
      makeThread({
        id: "crew-of-archived",
        title: "Review: auth",
        captainId: "cap-archived",
        crewOfCaptain: true,
        projectId: ton618.id,
        branch: "main",
        lastActivityAt: "2026-12-10T11:55:00Z",
      }),
      // Captain was deleted / is not in the loaded page.
      makeThread({
        id: "crew-of-missing",
        title: "Fix: logo",
        captainId: "cap-gone",
        crewOfCaptain: true,
        projectId: ton618.id,
        branch: "main",
        lastActivityAt: "2026-12-10T11:50:00Z",
      }),
      // A pinned crew thread is still the bot's, not the user's.
      makeThread({
        id: "crew-pinned",
        title: "Pinned crew",
        captainId: "cap-gone",
        crewOfCaptain: true,
        pinned: true,
        lastActivityAt: "2026-12-10T11:45:00Z",
      }),
      makeThread({
        id: "mine",
        title: "My own thread",
        projectId: ton618.id,
        branch: "main",
        lastActivityAt: "2026-12-10T10:00:00Z",
      }),
    ];

    const result = groupSidebarThreads(threads, [ton618]);

    expect(result.pinned).toEqual([]);
    expect(result.totalUnpinned).toBe(1);
    expect(result.groups).toHaveLength(1);
    expect(result.groups[0]?.threads.map((t) => t.id)).toEqual(["mine"]);
    expect(result.groups[0]?.branches.flatMap((b) => b.threads.map((t) => t.id))).toEqual([
      "mine",
    ]);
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

  test("orders unsorted projects by creation time, then name, regardless of activity", () => {
    const beta = makeProject({ id: "p-beta", name: "Beta" });
    const alpha = makeProject({ id: "p-alpha", name: "alpha" });
    const older = makeProject({
      id: "p-older",
      name: "zeta",
      createdAt: "2026-11-01T00:00:00Z",
    });

    const result = groupSidebarThreads(
      [
        makeThread({ id: "t1", title: "B", projectId: beta.id, lastActivityAt: "2026-12-10T12:00:00Z" }),
        makeThread({ id: "t2", title: "A", projectId: alpha.id, lastActivityAt: "2026-12-10T09:00:00Z" }),
        makeThread({ id: "t3", title: "Z", projectId: older.id, lastActivityAt: "2026-12-01T00:00:00Z" }),
      ],
      [beta, alpha, older],
    );

    expect(result.groups.map((g) => g.label)).toEqual(["zeta", "alpha", "Beta"]);
  });

  test("project order does not change when a thread becomes active", () => {
    const a = makeProject({ id: "p-a", name: "A", sortOrder: 1 });
    const b = makeProject({ id: "p-b", name: "B", sortOrder: 2 });
    const before = groupSidebarThreads(
      [
        makeThread({ id: "ta", title: "a", projectId: a.id, lastActivityAt: "2026-12-10T12:00:00Z" }),
        makeThread({ id: "tb", title: "b", projectId: b.id, lastActivityAt: "2026-12-10T11:00:00Z" }),
      ],
      [a, b],
    );
    const after = groupSidebarThreads(
      [
        makeThread({ id: "ta", title: "a", projectId: a.id, lastActivityAt: "2026-12-10T12:00:00Z" }),
        makeThread({ id: "tb", title: "b", projectId: b.id, lastActivityAt: "2026-12-10T13:00:00Z", status: "running" }),
      ],
      [a, b],
    );
    expect(before.groups.map((g) => g.label)).toEqual(["A", "B"]);
    expect(after.groups.map((g) => g.label)).toEqual(["A", "B"]);
  });

  test("sortOrder ranks before unsorted projects; sortProjectsStable does not mutate", () => {
    const input = [
      makeProject({ id: "u", name: "unsorted", createdAt: "2026-01-01T00:00:00Z" }),
      makeProject({ id: "s2", name: "second", sortOrder: 2 }),
      makeProject({ id: "s1", name: "first", sortOrder: 1 }),
    ];
    expect(sortProjectsStable(input).map((p) => p.id)).toEqual(["s1", "s2", "u"]);
    expect(input.map((p) => p.id)).toEqual(["u", "s2", "s1"]);
  });

  test("splits a project into branch groups; branchless threads first, worktree flagged", () => {
    const result = groupSidebarThreads(
      [
        makeThread({ id: "m1", title: "main old", projectId: ton618.id, branch: "main", lastActivityAt: "2026-12-10T08:00:00Z" }),
        makeThread({ id: "f1", title: "feat", projectId: ton618.id, branch: "feat/x", worktreePath: "/wt/ton618/feat-x", lastActivityAt: "2026-12-10T12:00:00Z" }),
        makeThread({ id: "m2", title: "main new", projectId: ton618.id, branch: "main", lastActivityAt: "2026-12-10T10:00:00Z" }),
        makeThread({ id: "n1", title: "folder", projectId: ton618.id, lastActivityAt: "2026-12-10T09:00:00Z" }),
      ],
      [ton618],
    );
    const branches = result.groups[0]!.branches;
    // main is the default branch: it stays first even though feat/x is more recent.
    expect(branches.map((b) => b.branch)).toEqual([null, "main", "feat/x"]);
    expect(branches[2]!.inWorktree).toBe(true);
    expect(branches[1]!.inWorktree).toBe(false);
    expect(branches[1]!.threads.map((t) => t.id)).toEqual(["m2", "m1"]);
  });

  test("branch groups keep a stable order when a thread becomes active", () => {
    const mk = (id: string, branch: string, created: string, activity: string) =>
      makeThread({ id, title: id, projectId: ton618.id, branch, createdAt: created, lastActivityAt: activity });
    const before = [
      mk("a", "feat/a", "2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z"),
      mk("b", "feat/b", "2026-12-03T00:00:00Z", "2026-12-03T00:00:00Z"),
      mk("m", "main", "2026-12-05T00:00:00Z", "2026-12-05T00:00:00Z"),
      mk("z", "zzz", "2026-12-03T00:00:00Z", "2026-12-03T00:00:00Z"),
    ];
    const order = (threads: Thread[]) =>
      groupSidebarThreads(threads, [ton618]).groups[0]!.branches.map((b) => b.branch);
    // default first, then by first-thread creation, ties by name.
    expect(order(before)).toEqual(["main", "feat/a", "feat/b", "zzz"]);
    // feat/b becomes active (latest activity by far): order is unchanged.
    const after = before.map((t) =>
      t.id === "b" ? { ...t, status: "running" as const, lastActivityAt: "2026-12-10T12:00:00Z" } : t,
    );
    expect(order(after)).toEqual(["main", "feat/a", "feat/b", "zzz"]);
  });

  test("the project's defaultBranch ranks first; without one, main then master", () => {
    const mk = (id: string, branch: string, created: string) =>
      makeThread({ id, title: id, branch, createdAt: created, lastActivityAt: created });
    const threads = [
      mk("1", "feat/x", "2026-12-01T00:00:00Z"),
      mk("2", "master", "2026-12-02T00:00:00Z"),
      mk("3", "develop", "2026-12-03T00:00:00Z"),
      mk("4", "main", "2026-12-04T00:00:00Z"),
    ];
    expect(groupThreadsByBranch(threads).map((b) => b.branch)).toEqual(["main", "master", "feat/x", "develop"]);
    expect(groupThreadsByBranch(threads, "develop").map((b) => b.branch)).toEqual(["develop", "feat/x", "master", "main"]);
  });

  test("groupThreadsByBranch treats blank branch as no branch", () => {
    const groups = groupThreadsByBranch([
      makeThread({ id: "x", title: "x", branch: "  ", lastActivityAt: "2026-12-10T08:00:00Z" }),
    ]);
    expect(groups).toHaveLength(1);
    expect(groups[0]!.branch).toBeNull();
    expect(groups[0]!.key).toBe("folder");
  });

  test("computeProjectMove returns the neighbouring 1-based position or null at the edges", () => {
    const ps = [
      makeProject({ id: "a", name: "a", sortOrder: 1 }),
      makeProject({ id: "b", name: "b", sortOrder: 2 }),
      makeProject({ id: "c", name: "c", sortOrder: 3 }),
      makeProject({ id: "z", name: "z", sortOrder: 4, archived: true }),
    ];
    expect(computeProjectMove(ps, "b", -1)).toBe(1);
    expect(computeProjectMove(ps, "b", 1)).toBe(3);
    expect(computeProjectMove(ps, "a", -1)).toBeNull();
    expect(computeProjectMove(ps, "c", 1)).toBeNull();
    expect(computeProjectMove(ps, "missing", 1)).toBeNull();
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

describe("stale branches and Show more", () => {
  const now = Date.parse("2026-12-28T12:00:00Z");
  const at = (msAgo: number) => new Date(now - msAgo).toISOString();
  const stale = SIDEBAR_STALE_BRANCH_MS + 60_000;
  const on = (branch: string, idleMs: number, createdAt: string, extra: Partial<Thread> = {}) =>
    makeThread({ id: `t-${branch}`, title: branch, branch, createdAt, lastActivityAt: at(idleMs), ...extra });
  const names = (list: { branch: string | null }[]) => list.map((b) => b.branch);

  test("branches idle for over 3 days go behind the others, each part in its usual order", () => {
    const threads = [
      on("main", stale, "2026-12-01T00:00:00Z"),
      on("old-a", stale, "2026-12-02T00:00:00Z"),
      on("fresh-b", 60_000, "2026-12-03T00:00:00Z"),
      on("old-c", stale * 3, "2026-12-04T00:00:00Z"),
      on("fresh-d", SIDEBAR_STALE_BRANCH_MS, "2026-12-05T00:00:00Z"),
    ];
    expect(names(groupThreadsByBranch(threads, "main", null, now))).toEqual(["fresh-b", "fresh-d", "main", "old-a", "old-c"]);
    expect(names(groupThreadsByBranch(threads, "main"))).toEqual(["main", "old-a", "fresh-b", "old-c", "fresh-d"]);
  });

  test("branchless threads stay on top, also when they are old", () => {
    const threads = [
      on("fresh", 60_000, "2026-12-03T00:00:00Z"),
      makeThread({ id: "plain", title: "plain", lastActivityAt: at(stale) }),
    ];
    expect(names(groupThreadsByBranch(threads, null, null, now))).toEqual([null, "fresh"]);
  });

  const many = (n: number, extra: Record<number, Partial<Thread>> = {}) =>
    groupThreadsByBranch(
      Array.from({ length: n }, (_, i) => on(`b${i}`, 60_000, `2026-12-0${i + 1}T00:00:00Z`, extra[i])),
      null,
      null,
      now,
    );

  test("shows at most five and says how many are hidden", () => {
    expect(visibleSidebarBranches(many(SIDEBAR_BRANCH_LIMIT)).hiddenCount).toBe(0);
    const out = visibleSidebarBranches(many(8));
    expect(names(out.visible)).toEqual(["b0", "b1", "b2", "b3", "b4"]);
    expect(out.hiddenCount).toBe(3);
  });

  test("the open thread and live work take a place without changing the order", () => {
    const out = visibleSidebarBranches(many(8, { 6: { status: "running" } }), "t-b7");
    expect(names(out.visible)).toEqual(["b0", "b1", "b2", "b6", "b7"]);
    expect(out.hiddenCount).toBe(3);
  });

  test("branchless threads don't take one of the five places", () => {
    const plain = groupThreadsByBranch([makeThread({ id: "plain", title: "plain", lastActivityAt: at(0) })]);
    const out = visibleSidebarBranches([...plain, ...many(6)]);
    expect(names(out.visible)).toEqual([null, "b0", "b1", "b2", "b3", "b4"]);
    expect(out.hiddenCount).toBe(1);
  });
});

describe("No Project group", () => {
  test("is a flat list without branch sections", () => {
    const threads = [
      makeThread({ id: "a", title: "a", projectId: undefined, branch: "main", lastActivityAt: "2026-12-10T10:00:00Z" }),
      makeThread({ id: "b", title: "b", projectId: undefined, branch: "feat/x", lastActivityAt: "2026-12-10T11:00:00Z" }),
    ];
    const group = groupSidebarThreads(threads, []).groups[0]!;
    expect(group.isNoProject).toBe(true);
    expect(group.branches).toHaveLength(1);
    expect(group.branches[0]!.branch).toBeNull();
    expect(group.branches[0]!.threads.map((t) => t.id)).toEqual(["b", "a"]);
  });
});

describe("isLinkedWorktree", () => {
  test("treats a worktreePath equal to the project checkout as the main checkout", () => {
    expect(isLinkedWorktree({ worktreePath: "/repo" }, "/repo/")).toBe(false);
    expect(isLinkedWorktree({ worktreePath: "" }, "/repo")).toBe(false);
    expect(isLinkedWorktree({ worktreePath: "/wt/feat-a" }, "/repo")).toBe(true);
    expect(isLinkedWorktree({ worktreePath: "/wt/feat-a" }, undefined)).toBe(true);
  });
});

describe("isSidebarGroupCollapsed", () => {
  const now = 10 * SIDEBAR_IDLE_COLLAPSE_MS;
  const idle = now - SIDEBAR_IDLE_COLLAPSE_MS - 1;
  const fresh = now - 60_000;
  const t = (id: string, status: Thread["status"] = "idle") => ({ id, status });

  test("collapses groups idle for over 48h and keeps recent ones open", () => {
    expect(isSidebarGroupCollapsed({ explicit: undefined, latestActivityMs: idle, threads: [t("a")], now })).toBe(true);
    expect(isSidebarGroupCollapsed({ explicit: undefined, latestActivityMs: fresh, threads: [t("a")], now })).toBe(false);
    expect(isSidebarGroupCollapsed({ explicit: undefined, latestActivityMs: 0, threads: [t("a")], now })).toBe(false);
  });

  test("never auto-collapses a group with live work or the open thread", () => {
    expect(isSidebarGroupCollapsed({ explicit: undefined, latestActivityMs: idle, threads: [t("a", "running")], now })).toBe(false);
    expect(isSidebarGroupCollapsed({ explicit: undefined, latestActivityMs: idle, threads: [t("a"), t("b")], activeThreadId: "b", now })).toBe(false);
  });

  test("the user's explicit choice wins over the idle rule", () => {
    expect(isSidebarGroupCollapsed({ explicit: false, latestActivityMs: idle, threads: [t("a")], now })).toBe(false);
    expect(isSidebarGroupCollapsed({ explicit: true, latestActivityMs: fresh, threads: [t("a", "running")], now })).toBe(true);
  });
});

describe("isBotOwnedThread / filterUserThreads", () => {
  test("captains and captain crew belong to a bot; helper threads of ordinary threads don't", () => {
    expect(isBotOwnedThread({ isCaptain: true })).toBe(true);
    expect(isBotOwnedThread({ captainId: "cap-1", crewOfCaptain: true })).toBe(true);
    expect(isBotOwnedThread({ captainId: "parent-thread" })).toBe(false);
    expect(isBotOwnedThread({ captainId: "  ", crewOfCaptain: true })).toBe(false);
    expect(isBotOwnedThread({ captainId: "" })).toBe(false);
    expect(isBotOwnedThread({})).toBe(false);
  });

  test("keeps only the user's own threads, in order", () => {
    const list = [
      { id: "a" },
      { id: "cap", isCaptain: true },
      { id: "b" },
      { id: "crew", captainId: "cap", crewOfCaptain: true },
      { id: "archived-cap-crew", captainId: "archived-cap", crewOfCaptain: true },
      { id: "helper", captainId: "a" },
      { id: "c" },
    ];
    expect(filterUserThreads(list).map((t) => t.id)).toEqual(["a", "b", "helper", "c"]);
  });
});

describe("integration threads (TON-75)", () => {
  test("are bot-owned and stay out of the user's thread lists and project groups", () => {
    expect(isBotOwnedThread({ integrationBotId: "cap-1" })).toBe(true);
    expect(isBotOwnedThread({ integrationBotId: "  " })).toBe(false);
    const list = [
      { id: "a" },
      { id: "lark-dm", integrationBotId: "cap-1" },
      { id: "lark-group", integrationBotId: "cap-1" },
      { id: "b" },
    ];
    expect(filterUserThreads(list).map((t) => t.id)).toEqual(["a", "b"]);

    const grouped = groupSidebarThreads(
      [
        makeThread({ id: "mine", title: "Mine", lastActivityAt: "2026-12-14T10:00:00Z" }),
        makeThread({ id: "lark", title: "Lark DM", lastActivityAt: "2026-12-14T11:00:00Z", integrationBotId: "cap-1" }),
      ],
      [],
    );
    const ids = [...grouped.pinned, ...grouped.groups.flatMap((g) => g.threads)].map((t) => t.id);
    expect(ids).toEqual(["mine"]);
  });
});
