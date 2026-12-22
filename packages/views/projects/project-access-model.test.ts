import { describe, expect, test } from "bun:test";
import type { ProjectFolderCheck } from "@ton618/core";
import { folderAccessView, isDeviceOnlyProject, newThreadVisibility } from "./project-access-model";

const view = (check?: ProjectFolderCheck, more: { failed?: boolean; cloudEnabled?: boolean } = {}) =>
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
  });

  test("no access: only you, only this device, the reason and one action", () => {
    const check = refused("no_access", "Ada has to connect GitHub to use acme/story: Settings → Account → Integrations → GitHub");
    check.check.fix = "connect_github";
    expect(view(check)).toEqual({
      access: "Only you",
      runsOn: "Only this device",
      reason: "Ada has to connect GitHub to use acme/story.",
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

  test("a failed check doesn't block: the server decides again", () => {
    expect(view(undefined, { failed: true })).toMatchObject({ canCreate: true, canRecheck: true, onlyYou: false });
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
