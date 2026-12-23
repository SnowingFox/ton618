import { describe, expect, test } from "bun:test";
import type { ExecutionTarget, Project, ProjectFolderCheck } from "@ton618/core";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { folderAccessView, newThreadVisibility, pickedProject, startPlace } from "./project-access-model";

type Input = Parameters<typeof folderAccessView>[0];
const view = (check?: ProjectFolderCheck, more: Partial<Input> = {}) =>
  folderAccessView({ scope: "personal", check, cloudEnabled: true, ...more });
const ok: ProjectFolderCheck = { onlyYou: false, check: { ok: true, status: "ok", message: "" } };
const refused = (status: ProjectFolderCheck["check"]["status"], message: string, rest: Partial<ProjectFolderCheck> = {}): ProjectFolderCheck => ({
  detected: "https://github.com/acme/story.git",
  onlyYou: true,
  check: { ok: false, status, message },
  ...rest,
});

describe("folderAccessView (TON-369, TON-408)", () => {
  test("waits for the check before anything is created", () => {
    expect(view()).toEqual({ canRecheck: false, canCreate: false });
  });

  test("a repository the account reaches runs everywhere, for both scopes", () => {
    for (const scope of ["personal", "workspace"] as const) {
      expect(view(ok, { scope })).toEqual({ runsOn: "Devices and the cloud", canCreate: true, canRecheck: false });
    }
    expect(view(ok, { cloudEnabled: false }).runsOn).toBe("Devices");
    expect(view(ok, { cloudEnabled: undefined }).runsOn).toBeUndefined(); // not claimed before it is known
  });

  test("no access: only this device, the reason, one action, and no workspace project", () => {
    const check = refused("no_access", "Connect GitHub to use acme/story: Settings → Account → Integrations → GitHub");
    check.check.fix = "connect_github";
    expect(view(check)).toEqual({
      runsOn: "Only this device",
      reason: "Connect GitHub to use acme/story.",
      fix: "connect_github",
      canRecheck: true,
      canCreate: true,
      workspaceOff: "This folder can only be a personal project for now",
    });
    // Somebody who picked Workspace reads why the switch went back.
    expect(view(check, { scope: "workspace" }).reason).toBe("Connect GitHub to use acme/story. It can only be personal for now.");
    expect(view(check, { fellBack: true }).reason).toBe("Connect GitHub to use acme/story. It can only be personal for now.");
  });

  test("on a computer the workspace shares, such a folder may be a workspace project", () => {
    const check = refused("no_remote", "The folder has no Git remote", { onlyYou: false });
    expect(view(check, { scope: "workspace" })).toMatchObject({ runsOn: "This shared device", reason: "The folder has no Git remote.", canCreate: true });
    expect(view(check, { scope: "workspace" }).workspaceOff).toBeUndefined();
    expect(view(check).runsOn).toBe("Only this device");
  });

  test("a silent host doesn't sound like missing access", () => {
    const silent = view(refused("no_answer", "github.com didn't answer. Try again"));
    expect(silent.reason).toBe("Couldn't reach github.com.");
    expect(silent.canCreate && silent.canRecheck).toBe(true);
  });

  test("a workspace without private threads refuses it, with the reason", () => {
    const no = view(refused("no_remote", "The folder has no Git remote", { refused: "This workspace doesn't allow private threads" }));
    expect(no.canCreate).toBe(false);
    expect(no.reason).toBe("This workspace doesn't allow private threads.");
  });

  test("a failed check is never shared", () => {
    expect(view(undefined, { failed: true, scope: "workspace" })).toMatchObject({
      runsOn: "Only this device", notChecked: true, canCreate: true, canRecheck: true, workspaceOff: expect.any(String),
      reason: "The folder's Git remote couldn't be checked, so it can only be personal for now.",
    });
    expect(view(undefined, { failed: true, fellBack: true }).reason).toContain("it can only be personal");
  });

  test("one of several folders is the reason, and can be left out", () => {
    const check = refused("no_remote", "notes: The folder has no Git remote", { folder: "/w/notes" });
    expect(view(check)).toMatchObject({ leaveOut: "/w/notes", reason: "notes: The folder has no Git remote." });
    expect(view(refused("no_answer", "story: x", { folder: "/w/story" })).reason).toBe("story: Couldn't reach github.com.");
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

describe("startPlace", () => {
  const mac = { id: "mac", isDefault: true } as ExecutionTarget, linux = { id: "linux" } as ExecutionTarget;
  const why = "Notes runs only on its device";
  const project = (runsOn: Project["runsOn"], targetId = "mac") => ({ id: "p", targetId, onlyUserId: "ada", runsOn }) as Project;
  const onMac = project({ anyDevice: false, devices: ["mac"], cloud: false, machines: false, why });
  const start = (more: Partial<Parameters<typeof startPlace>[0]>) =>
    startPlace({ project: null, choice: null, devices: [linux, mac], cloudEnabled: true, ...more });

  test("a default fits the project", () => {
    expect(start({})).toEqual({ onCloud: true, chosen: false, problem: undefined });
    expect(start({ project: onMac })).toMatchObject({ onCloud: false, target: mac, chosen: false, problem: undefined });
    expect(start({ cloudEnabled: false }).target).toBe(mac);
    expect(start({ cloudEnabled: false, project: { id: "p", targetId: "linux" } as Project }).target).toBe(linux);
    expect(start({ projectKnown: false }).onCloud).toBe(false); // it may be one that stays on its device
  });

  test("a choice that doesn't fit is kept and says why", () => {
    expect(start({ project: onMac, choice: "linux" })).toEqual({ onCloud: false, target: linux, chosen: true, problem: why });
    expect(start({ project: onMac, choice: CLOUD_AUTO_TARGET_ID })).toEqual({ onCloud: true, chosen: false, problem: why });
    expect(start({ project: onMac, choice: "mac" }).problem).toBeUndefined();
    expect(start({ choice: "linux" }).problem).toBeUndefined();
  });

  test("what isn't known yet is waited for, and only when it matters", () => {
    const loading = { loading: true, onCloud: false, chosen: false };
    expect(start({ devices: undefined, choice: "linux" })).toEqual(loading); // not the cloud instead
    expect(start({ devices: undefined, project: onMac })).toEqual(loading);
    expect(start({ devices: undefined }).onCloud).toBe(true);
    expect(start({ cloudEnabled: undefined })).toEqual(loading);
    expect(start({ cloudEnabled: undefined, project: onMac, choice: CLOUD_AUTO_TARGET_ID })).toEqual(loading);
    expect(start({ cloudEnabled: undefined, project: onMac, choice: "linux" })).toMatchObject({ target: linux, problem: why });
    expect(start({ cloudEnabled: undefined, project: onMac })).toMatchObject({ target: mac, problem: undefined });
  });

  test("a device that is gone counts as no choice", () => {
    expect(start({ project: onMac, choice: "sold" })).toMatchObject({ target: mac, problem: undefined });
  });

  test("a project whose device was removed runs nowhere, and says so", () => {
    const orphan = project({ anyDevice: false, cloud: false, machines: false, why: "Its device was removed" }, "");
    for (const choice of [null, "mac", CLOUD_AUTO_TARGET_ID]) expect(start({ project: orphan, choice }).problem).toBe("Its device was removed");
    expect(start({ project: orphan, devices: [] }).problem).toBe("Its device was removed");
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
