import { describe, expect, test } from "bun:test";
import type { ProjectFolderCheck } from "@ton618/core";
import { folderAccessView, isDeviceOnlyProject, newThreadVisibility, pickedProject, projectRunsOn } from "./project-access-model";

const view = (check?: ProjectFolderCheck, more: { failed?: boolean; cloudEnabled?: boolean | undefined } = {}) =>
  folderAccessView({ check, workspaceName: "Acme", cloudEnabled: true, ...more });
const refused = (status: ProjectFolderCheck["check"]["status"], message: string, rest: Partial<ProjectFolderCheck> = {}): ProjectFolderCheck => ({
  detected: "https://github.com/acme/story.git",
  onlyYou: true,
  check: { ok: false, status, message },
  ...rest,
});

describe("folderAccessView (TON-369)", () => {
  test("waits for the check before anything is created", () => {
    expect(view()).toEqual({ canRecheck: false, onlyYou: false, canCreate: false });
  });

  test("a repository the account reaches is everybody's", () => {
    const ok: ProjectFolderCheck = { onlyYou: false, check: { ok: true, status: "ok", message: "" } };
    expect(view(ok)).toMatchObject({ access: "Everyone at Acme", runsOn: "Devices and the cloud", canCreate: true, canRecheck: false });
    expect(view(ok).reason).toBeUndefined();
    expect(view(ok, { cloudEnabled: false }).runsOn).toBe("Devices");
    expect(view(ok, { cloudEnabled: undefined }).runsOn).toBeUndefined(); // not claimed before it is known
  });

  test("no access: only you, only this device, the reason and one action", () => {
    const check = refused("no_access", "Connect GitHub to use acme/story: Settings → Account → Integrations → GitHub");
    check.check.fix = "connect_github";
    expect(view(check)).toEqual({
      access: "Only you",
      runsOn: "Only this device",
      reason: "Connect GitHub to use acme/story.",
      fix: "connect_github",
      canRecheck: true,
      onlyYou: true,
      canCreate: true,
    });
  });

  test("a silent host doesn't sound like missing access", () => {
    const silent = view(refused("no_answer", "github.com didn't answer. Try again"));
    expect(silent.reason).toBe("Couldn't reach github.com, so only you can see it for now.");
    expect(silent.onlyYou && silent.canCreate && silent.canRecheck).toBe(true);
    expect(silent.reason).not.toMatch(/access|connect/i);
  });

  test("a workspace without private threads refuses it, with the reason", () => {
    const no = view(refused("no_remote", "The folder has no Git remote", { refused: "This workspace doesn't allow private threads" }));
    expect(no.canCreate).toBe(false);
    expect(no.reason).toBe("This workspace doesn't allow private threads.");
  });

  test("a failed check is never shared: it says only you, and that it wasn't checked", () => {
    expect(view(undefined, { failed: true })).toMatchObject({
      access: "Only you", runsOn: "Only this device", onlyYou: true, notChecked: true, canCreate: true, canRecheck: true,
      reason: "The folder's Git remote couldn't be checked, so only you can see it for now.",
    });
  });

  test("one of several folders is the reason, and can be left out", () => {
    const check = refused("no_remote", "notes: The folder has no Git remote", { folder: "/w/notes" });
    expect(view(check)).toMatchObject({ onlyYou: true, leaveOut: "/w/notes", reason: "notes: The folder has no Git remote." });
    expect(view(refused("no_answer", "story: x", { folder: "/w/story" })).reason).toBe("story: Couldn't reach github.com, so only you can see it for now.");
  });
});

test("threads in one person's project are private whatever is chosen", () => {
  const team = { allowPrivateThreads: true, defaultThreadVisibility: "workspace" };
  expect(newThreadVisibility({ onlyUserId: "ada" }, team, "workspace")).toBe("private");
  expect(newThreadVisibility({}, team, null)).toBe("workspace");
  expect(newThreadVisibility({}, team, "private")).toBe("private");
  expect(newThreadVisibility(null, { ...team, defaultThreadVisibility: "private" }, null)).toBe("private");
  expect(newThreadVisibility(null, { ...team, allowPrivateThreads: false }, "private")).toBe("workspace");
});

test("only one person's project without an address stays on its device", () => {
  expect(isDeviceOnlyProject({ onlyUserId: "ada" })).toBe(true);
  expect(isDeviceOnlyProject({ onlyUserId: "ada", repoUrl: "https://github.com/acme/web.git" })).toBe(false);
  expect(isDeviceOnlyProject({ repoUrl: "" })).toBe(false);
  expect(isDeviceOnlyProject(null)).toBe(false);
});

describe("projectRunsOn", () => {
  const mac = { id: "mac" }, other = { id: "linux" }, machine = { id: "vm", machineId: "m" };
  const places = (p: Parameters<typeof projectRunsOn>[0]) => [mac, other, machine, "cloud" as const].map((x) => projectRunsOn(p, x));
  test("without an address only its own device", () => {
    expect(places({ onlyUserId: "ada", targetId: "mac" })).toEqual([true, false, false, false]);
  });
  test("with one everything but the machines everybody sees", () => {
    expect(places({ onlyUserId: "ada", targetId: "mac", repoUrl: "https://github.com/acme/web.git" })).toEqual([true, true, false, true]);
  });
  test("a shared project, and none, run everywhere", () => {
    expect(places({ targetId: "mac" })).toEqual([true, true, true, true]);
    expect(places(null)).toEqual([true, true, true, true]);
  });
});

test("a picked project that isn't known is not \"No project\"", () => {
  const web = { id: "p", name: "web" } as never;
  expect(pickedProject(null, { data: undefined, isFetching: true }).state).toBe("none");
  expect(pickedProject("p", { data: undefined, isFetching: true })).toEqual({ project: null, state: "loading" });
  expect(pickedProject("p", { data: [], isFetching: true }).state).toBe("loading"); // just created, the list comes again
  expect(pickedProject("p", { data: [web], isFetching: true })).toEqual({ project: web, state: "ready" });
  expect(pickedProject("p", { data: [], isFetching: false }).state).toBe("gone");
  expect(pickedProject("p", { data: undefined, isFetching: false }).state).toBe("gone"); // it couldn't be loaded
});
