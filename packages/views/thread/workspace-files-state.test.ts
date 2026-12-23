import { describe, expect, test } from "bun:test";
import {
  isMachineAsleepError,
  isMissingPathError,
  isNodeUnavailableError,
  resolveFilesCwd,
  resolveWorkspaceFilesState,
} from "./workspace-files-state";

const apiError = (status: number, code: string, message: string) =>
  Object.assign(new Error(message), { status, code });

const asleep409 = apiError(
  409,
  "machine_asleep",
  "this cloud machine is asleep; wake it (or send a message) to use it",
);
const nodeOffline = apiError(503, "node_unavailable", "host node is offline");
const missingCwd = apiError(
  500,
  "git_status_failed",
  'git rev-parse: working directory "/workspace/x" does not exist: stat /workspace/x: no such file or directory',
);

describe("workspace files error classification", () => {
  test("recognizes machine_asleep, node_unavailable and missing-path errors", () => {
    expect(isMachineAsleepError(apiError(409, "sandbox_not_running", "sandbox stopped"))).toBe(true);
    expect(isMachineAsleepError(asleep409)).toBe(true);
    expect(isMachineAsleepError(nodeOffline)).toBe(false);
    expect(isNodeUnavailableError(nodeOffline)).toBe(true);
    expect(isNodeUnavailableError(new Error("remote daemon disconnected"))).toBe(true);
    expect(isMissingPathError(missingCwd)).toBe(true);
    expect(isMissingPathError(apiError(404, "not_found", "file not found"))).toBe(true);
    expect(isMissingPathError(new Error("boom"))).toBe(false);
    expect(isMissingPathError(undefined)).toBe(false);
  });
});

describe("resolveWorkspaceFilesState", () => {
  test("nothing wrong → null", () => {
    expect(resolveWorkspaceFilesState({ isCloud: false })).toBeNull();
    expect(resolveWorkspaceFilesState({ isCloud: true, machineStatus: "idle" })).toBeNull();
  });

  test("a sleeping cloud machine is asleep before any request fails", () => {
    for (const machineStatus of ["sleeping", "hibernated", "reclaimed"] as const) {
      expect(resolveWorkspaceFilesState({ isCloud: true, machineStatus })).toEqual({
        kind: "asleep",
      });
    }
  });

  test("starting / waking machines and a pending wake read as waking", () => {
    expect(resolveWorkspaceFilesState({ isCloud: true, machineStatus: "waking" })).toEqual({
      kind: "waking",
    });
    expect(resolveWorkspaceFilesState({ isCloud: true, machineStatus: "starting" })).toEqual({
      kind: "waking",
    });
    expect(
      resolveWorkspaceFilesState({ isCloud: true, machineStatus: "sleeping", wakePending: true }),
    ).toEqual({ kind: "waking" });
  });

  test("server errors map to asleep / offline / missing / error", () => {
    expect(resolveWorkspaceFilesState({ isCloud: true, error: asleep409 })).toEqual({
      kind: "asleep",
    });
    expect(
      resolveWorkspaceFilesState({ isCloud: true, machineStatus: "sleeping", error: nodeOffline }),
    ).toEqual({ kind: "asleep" });
    // Awake machine whose daemon has not connected yet: still coming up.
    expect(
      resolveWorkspaceFilesState({ isCloud: true, machineStatus: "idle", error: nodeOffline }),
    ).toEqual({ kind: "waking" });
    expect(resolveWorkspaceFilesState({ isCloud: false, error: nodeOffline })).toEqual({
      kind: "offline",
    });
    expect(resolveWorkspaceFilesState({ isCloud: false, error: missingCwd })).toEqual({
      kind: "missing",
    });
    expect(
      resolveWorkspaceFilesState({ isCloud: false, error: new Error("  list files: boom ") }),
    ).toEqual({ kind: "error", message: "list files: boom" });
  });
});

describe("resolveFilesCwd", () => {
  const cloudTarget = { id: "t-cloud", machineId: "m1", defaultCwd: "/workspace" };
  const localProject = {
    name: "skills",
    cwd: "/Users/me/dev/skills",
    targetId: "local-target",
    machineCheckoutPath: "/workspace/skills",
  };

  test("the thread's own worktree / cwd wins", () => {
    expect(
      resolveFilesCwd({
        thread: { worktreePath: "/wt/a", cwd: "/workspace/skills", targetId: "t-cloud" },
        project: localProject,
        target: cloudTarget,
      }),
    ).toBe("/wt/a");
    expect(
      resolveFilesCwd({
        thread: { cwd: "/workspace/skills", targetId: "t-cloud" },
        target: cloudTarget,
      }),
    ).toBe("/workspace/skills");
  });

  test("a project on the same target uses its folder", () => {
    expect(
      resolveFilesCwd({
        thread: { cwd: "", targetId: "local-target" },
        project: localProject,
        target: { id: "local-target" },
      }),
    ).toBe("/Users/me/dev/skills");
  });

  test("a captain on a cloud machine browses the server's checkout path, not the bare root", () => {
    expect(
      resolveFilesCwd({
        thread: { cwd: "", targetId: "t-cloud" },
        project: localProject,
        target: cloudTarget,
      }),
    ).toBe("/workspace/skills");
    expect(
      resolveFilesCwd({
        thread: { targetId: "t-cloud" },
        project: { name: "My App", cwd: "", targetId: "local-target", machineCheckoutPath: "/workspace/my-app" },
        target: { ...cloudTarget, defaultCwd: "/workspace/" },
      }),
    ).toBe("/workspace/my-app");
    // Without a server checkout path the target's default folder is used.
    expect(
      resolveFilesCwd({
        thread: { targetId: "t-cloud" },
        project: { name: "web", cwd: "", targetId: "local-target" },
        target: cloudTarget,
      }),
    ).toBe("/workspace");
  });

  test("no project → the target's default folder; nothing → undefined", () => {
    expect(resolveFilesCwd({ thread: { targetId: "t-cloud" }, target: cloudTarget })).toBe(
      "/workspace",
    );
    expect(resolveFilesCwd({ thread: { targetId: "x" } })).toBeUndefined();
  });
});
